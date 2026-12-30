#!/usr/bin/env bash
set -uo pipefail

fail() {
	echo "task.sh: $1" >&2
	exit 3
}

branch="task/${TASK_ID}"
pid=
interrupted=false
trap 'if [ -n "${pid}" ]; then kill -INT "${pid}" 2>/dev/null; else interrupted=true; fi' INT

# socat 默认的监听队列只有 5，npm 同时建很多连接时会卡住。
# socat 默认在一边关掉 0.5 秒以后断开，慢的回答会丢。
socat -t 60 TCP-LISTEN:3128,bind=127.0.0.1,reuseaddr,fork,backlog=1024 UNIX-CONNECT:/run/zefiro/proxy.sock >&2 &
for _ in $(seq 100); do
	(: <>/dev/tcp/127.0.0.1/3128) 2>/dev/null && break
	sleep 0.05
done

# go 发现缓存超过一天没有清理过，就会删掉 5 天没用过的条目，也就是几乎整个共用缓存，所以告诉它刚刚清理过。
[ -z "${GOCACHE:-}" ] || date +%s >"${GOCACHE}/trim.txt"

git config --global --add safe.directory '*'
git config --global user.name "${TASK_AUTHOR_NAME}"
git config --global user.email "${TASK_AUTHOR_EMAIL}"

default_branch() {
	if git -C "$1" rev-parse --verify --quiet origin/master >/dev/null; then
		echo origin/master
	else
		echo origin/main
	fi
}

for src in /references/*/; do
	[ -d "${src}" ] || continue
	reference="/workspace/references/$(basename "${src}")"
	git clone --quiet --no-checkout "${src}" "${reference}" >&2 &&
		git -C "${reference}" checkout --quiet --detach "$(default_branch "${reference}")" >&2 ||
		fail "克隆 ${src} 失败"
done

mkdir -p /workspace/site /workspace/files || fail "新建交付目录失败"

base=
if [ -d /src ]; then
	git clone --quiet /src /workspace/repo >&2 || fail "克隆 /src 失败"
	cd /workspace/repo || fail "进入 /workspace/repo 失败"
	if [ -n "${TASK_BASE:-}" ]; then
		base="origin/${TASK_BASE}"
	else
		# 从 /src 上次从远端取到的提交开始，本地还没推送的提交不能混进任务的 PR。
		base=$(git -C /src rev-parse --verify --quiet "$(default_branch /src)") || base=$(default_branch .)
	fi
elif [ -n "${TASK_TARGET:-}" ]; then
	git -c protocol.allow=never -c protocol.https.allow=always clone --quiet -- "${TASK_TARGET}" /workspace/repo >&2 || fail "克隆 ${TASK_TARGET} 失败"
	cd /workspace/repo || fail "进入 /workspace/repo 失败"
	base=HEAD
else
	git init --quiet --initial-branch "${branch}" /workspace/repo >&2 || fail "新建仓库失败"
	cd /workspace/repo || fail "进入 /workspace/repo 失败"
fi
if [ -n "${base}" ]; then
	start=$(git rev-parse --verify --quiet "${base}^{commit}") || fail "仓库里没有 ${base}"
	git checkout --quiet -b "${branch}" "${start}" >&2 || fail "从 ${base} 新建分支失败"
	base=${start}
fi

# 非交互 shell 会让后台进程忽略 SIGINT，还会把它的标准输入换成 /dev/null。
# 开启作业控制、再把标准输入显式接过去，编码代理才收得到信号和 Runner 写来的话。
set -m
"$@" <&0 &
pid=$!
[ "${interrupted}" = true ] && kill -INT "${pid}" 2>/dev/null
wait "${pid}"
code=$?
while kill -0 "${pid}" 2>/dev/null; do
	wait "${pid}"
	code=$?
done
[ "${code}" -eq 0 ] || code=1

# 编码代理能改 .git/config，所以 Runner 不能在这个工作目录里运行 git，提交和未提交的改动都要在沙箱里打包或存成补丁。
# 下面生成补丁和统计时用底层命令，写提交标题时显式指定格式选项，避免受 .git/config 里的 diff 和 log 设置影响。
ref="refs/heads/${branch}"
g() { git -c core.warnAmbiguousRefs=false "$@"; }
outfail=false
write() {
	local out=$1
	shift
	"$@" >"${out}.part" && mv -T "${out}.part" "${out}"
}
failout() {
	echo "task.sh: $1" >&2
	rm -f "$2"
	outfail=true
}

empty=$(git hash-object -t tree /dev/null)
head=$(git rev-parse --verify --quiet HEAD) || head=${empty}
git add -A >&2 && write /out/uncommitted.patch git diff-index --cached -p --binary --no-color "${head}" ||
	failout "保存没提交的改动失败" /out/uncommitted.patch.part

if [ -n "${base}" ]; then
	range="${base}..${ref}"
else
	range=${ref}
	base=${empty}
fi
if ! commits=$(g rev-list --count "${range}" 2>/dev/null); then
	commits=0
	[ "${base}" = "${empty}" ] && [ "${head}" = "${empty}" ] || failout "读不出 ${branch} 上的提交" /out/result.bundle
fi
if [ "${commits}" -gt 0 ]; then
	g bundle create --quiet /out/result.bundle "${ref}" >&2 || failout "打包提交失败" /out/result.bundle
	write /out/commits.txt g log --reverse --max-count=50 --no-color --no-show-signature --format=%s "${range}" ||
		failout "写提交标题失败" /out/commits.txt.part
	write /out/diffstat.txt g diff-tree -r --numstat "${base}" "${ref}" ||
		failout "写改动统计失败" /out/diffstat.txt.part
fi
if [ -n "$(ls -A /workspace/site 2>/dev/null)" ]; then
	(cd /workspace/site && zip -qr /out/site.zip .) >&2 || failout "打包网页失败" /out/site.zip
	if g rev-parse --verify --quiet "${ref}" >/dev/null; then
		g archive --format=zip --output=/out/source.zip "${ref}" >&2 || failout "打包源代码失败" /out/source.zip
	fi
fi
[ "${outfail}" = false ] || exit 4
exit "${code}"
