# AGENTS.md

本文件规定人类贡献者与 AI 编程代理（含沙箱内的编码代理）在本仓库中的工程规范与工作约束。

## 基本原则

- **优先级**：正确性与真实性 > 安全性与可恢复性 > 可靠性 > 可维护性与架构一致性 > 性能与资源效率 > 交付完整性 > 实现速度与改动规模。
- **事实与证据**：以代码、测试、日志和运行结果为依据，区分事实、推断与未验证项；不以局部验证代替整体通过。涉及 QQ 平台行为的结论须注明来自官方文档还是实测。
- **范围控制**：解释、分析、评审、诊断类请求默认不改代码。改代码时保持最小 diff，不顺手重构、升级依赖、格式化无关文件或修复范围外问题（范围外问题单独报告）。撤销某项改动时同步清理其代码、测试、注释和文档痕迹。
- **简单性与根因修复**：追查并修复根因，不为假设的未来需求引入抽象或配置，不新增纯转发层。只在不可信边界（HTTP、平台事件、存储读取、第三方响应）校验输入，内部不变量不重复兜底。
- **兼容性**：最多兼容上一个版本，不保留更早版本的兼容分支或双写双读。

## 架构与目录

项目采用六边形架构：主程序、各业务插件、Runner、脚本服务各自保持清晰的内外分层。

| 目录 | 职责 |
| --- | --- |
| `cmd/zefiro/` | 主程序入口，仅调用 `bootstrap` |
| `cmd/zefiro-runner/` | Runner 入口，读取配置并组装 `internal/runner` |
| `cmd/zefiro-script/` | 脚本服务入口（带 `nanocell` 构建标签） |
| `internal/domain/` | 平台领域模型与纯规则（无 I/O、无锁、无 goroutine、不读系统时钟） |
| `internal/app/` | 平台用例；出站端口定义在 `internal/app/port/` |
| `internal/adapter/in/` | 入站适配器（QQ 回调、Runner API、Web API、运维端口） |
| `internal/adapter/out/` | 出站适配器（PostgreSQL、对象存储、大模型、QQ 推送等） |
| `internal/adapter/qqmessage/` | QQ 入站/出站共用的消息分片、渲染判定与按钮格式 |
| `internal/plugin/` | 契约包（仅标准库、无 I/O）；子目录 `internal/plugin/<名字>/` 为各业务插件 |
| `internal/lib/` | 与业务无关的纯库及基础 I/O 工具 |
| `internal/bootstrap/` | 组装根，读取配置、构造并装配适配器、插件与指标 |
| `internal/runner/` | Runner 核心与适配器（`claude/`、`bwrap/`、`mainapi/`） |
| `internal/script/` | 脚本服务与 cgo 封装（`nanocell/` 带 `nanocell` 构建标签） |
| `protocol/` | 手写 DTO（`runner/`、`script/`、`web/`）；前端类型由 `tygo` 从 `protocol/web/` 生成 |
| `web/` | Web 前端（React + TypeScript + Vite） |
| `deploy/` | Docker Compose、Helm Chart、Runner 部署配置与文档（各 Dockerfile 位于对应程序旁） |

### 依赖检查与硬约束

- Go 的依赖方向、包导入别名（`importas`）与禁止调用（`forbidigo`）由 `.golangci.yml` 强制检查；前端模块分层（`app` → `features` → `core` → `shared` 及 `featureOrder`）由 `web/eslint.config.mjs` 检查。**不得使用 `nolint` 或 lint 抑制绕过这些规则。**
- 适配器测试写在同包内，避免外部测试包触发“仅 `bootstrap` 可导入适配器”的限制。
- **插件调用入口**：所有插件命令、对话、按钮与整条消息匹配必须经由 `internal/app/plugincall` 执行（检查开关与权限），不得绕过。开关与使用权限由用例检查，用户身份与封禁状态由 `internal/app/member` 回答。
- **端口与 DTO**：入站直接调用用例具体类型，不为用例另立接口；出站端口按需定义在 `internal/app/port/`。核心类型不加 JSON/db 标签，DTO 转换在适配器完成。`protocol/web` 供前端展示的限额常量须在 `internal/adapter/in/web/constants.go` 与 `limits_test.go` 中与主程序对齐。
- **插件边界**：插件仅通过 `internal/plugin` 接触平台，互不导入，自带组装函数且在 `internal/bootstrap/plugins.go` 中仅占一项；带存储的插件表与迁移放在同名 schema 及 `postgres/` 子目录中；每个插件维护 `help.md`。声明给 Agent 的只读脚本工具须填写 `Returns`、返回结构化 `Data`，且工具名和参数名不能是 Python 关键字。插件回复之外自行发送 QQ 消息的代码不得原样拼接用户输入（群管身份下可能触发 `@全体成员`）。
- **Agent 会话与命令**：会话日志只追加、不改写或删除已有条目；修改大模型适配器的系统提示、工具列表或历史格式时，必须递增该适配器的 `wireVersion`（避免旧思考内容与新前文拼接触发 400 或缓存失效）。平台命令名统一定义在 `internal/domain/command`，改名须同步更新帮助文本并留意会令已有会话缓存失效。
- **QQ 被动回复序号**：`msg_seq` 只能由 ZerinoBot 计数分配或经 `Bot.ReserveSeqs` 预留（见 `internal/adapter/out/qq/replyplan.go`），禁止自行编号，否则多副本下会撞号导致回复静默丢失。

## 编码约定

- **依赖选型**：不引入 ORM、Web 框架和 viper；数据库访问用 `sqlc`，对象存储用 AWS SDK v2。开发工具版本固定在 `tools/go.mod`，通过 `go tool -modfile=tools/go.mod <工具>` 调用。
- **配置与外部调用**：配置仅从环境变量读取，空值等同未设置，缺失或非法时启动即报错并指明变量名。默认值直接写在 `deploy/docker/.env.example`、`deploy/runner/.env.example` 与 `deploy/helm/zefiro/values.yaml` 中，代码与模板不另写兜底默认值（留空表示关闭功能的变量除外）。所有外部调用必须传入 `context.Context` 并设置超时，不使用 `http.DefaultClient`。
- **错误**：错误信息用中文、结尾不加标点；包装用 `%w` 并以全角冒号连接操作与原因（`fmt.Errorf("操作：%w", err)`）。需要入口区分并直接展示给用户的错误用 `refusal.New`（权限不足用 `*plugin.Denied`），不得把内网地址等内部细节透传给用户。仅编程错误才 `panic`。
- **日志**：长期运行进程仅向 stdout 输出单行 JSON（`log/slog`），`msg` 用中文短句，错误字段名为 `error`，持有 `ctx` 时优先用 `*Context` 方法。能返回给调用方的错误不重复记日志。含 `token`、`password`、`secret`、`authorization` 的字段统一脱敏（`tokens` 除外）；用户消息正文仅出现在 `Debug` 级别；安全敏感操作用 `Info` 留痕并记录 `actor_openid` / `openid`。
- **指标**：运维端口 `/metrics` 暴露 `zefiro_` 前缀的 Prometheus 指标，统一在 `internal/bootstrap/metrics.go` 包装端口测量；标签禁用高基数或用户数据（openid、群号、消息内容）。修改指标名、标签或取值时同步更新 `deploy/docker/alerts.yaml`（Helm Chart 通过符号链接复用同一份）。

## 数据库迁移

- 已合入 `master` 的迁移文件不再原地修改或删除（仅允许改注释、基线压缩或删除整个插件），变更一律新增迁移；默认编写 Down。
- 推送版本标签（预发布版本除外）会在发版完成后自动滚动更新生产环境，已发布的标签不再移动，每次发版使用新的版本号。
- 滚动更新的迁移必须保证上一个版本可继续运行且读得懂新数据（改名、删列、收紧约束拆多版本完成，单事务仅锁一张表）。
- 正式上线前允许不兼容迁移，须在 Up 部分写明 `-- 停机更新：<原因>`；若删列或收紧约束但兼容上一版，写明 `-- 兼容上一个版本：<原因>`。

## 测试与验证

- **测试原则**：不追求覆盖率，只针对会造成真实故障（回复错/丢/重复、数据丢失、死锁/泄漏、越权）且不能一目了然的行为写测试。测试名用英文短句说明守卫的行为。
- **测试方式**：`domain` 写纯单测；`app` 的内存桩只放测试代码，不为测试在生产代码开钩子；`adapter` 用 `testcontainers-go` 跑真实 PostgreSQL 和对象存储集成测试（设置 `ZEFIRO_NO_DOCKER=1` 跳过容器测试）；时间相关测试用 `testing/synctest`；不连真实 QQ 平台（实测用例加 `//go:build live`）。
- **验证命令**：
  - Go 代码、sqlc 与 tygo 生成物：依次运行 `gofmt -l .`、`go vet ./...`、`go tool -modfile=tools/go.mod golangci-lint run ./...`、在各 `sqlc.yaml` 目录运行 `go tool -modfile=<仓库根>/tools/go.mod sqlc diff`、运行 `go tool -modfile=tools/go.mod tygo generate` 并确认 `web/src/core/api/types.gen.ts` 无变更，以及 `go test -race ./...`。
  - 改动 `web/`：在 `web/` 下依次运行 `npm ci`、`npm run lint`、`npm run type-check`、`npm test`、`npm run build`。
  - 改动 `cmd/zefiro-script/`、`internal/script/` 或 `protocol/script/`：运行 `docker build --file cmd/zefiro-script/Dockerfile --target test .`。
  - 改动 Dockerfile：构建对应镜像；改动 Compose 文件：运行 `docker compose config --quiet`；改动告警规则：运行 `promtool check rules`；改动 Helm Chart：运行 `helm lint --strict deploy/helm/zefiro --set domain=bot.example.com,render.enabled=true,script.enabled=true,monitoring.enabled=true`。
- **本地联调**：`deploy/docker/.env` 从 `.env.example` 复制后，可用 `docker compose -f deploy/docker/compose.yaml -f deploy/docker/compose.local.yaml up --build --detach --wait` 构建并启动本地服务；无需连真实 QQ 平台时通过自定义 `compose.override.yaml` 指向本机 HTTPS 替身。

## 注释、文档与提交

- **语言**：标识符与日志键用英文；注释、文档、日志 `msg`、错误字符串与用户回复用中文；中文与英文、数字之间加一个空格。
- **注释**：优先靠命名与结构自解释，默认不写注释；仅在做法不寻常且看代码看不出原因时写 `why`。Dockerfile、Compose、脚本等基础设施文件除不写就看不出用途的条目外不写注释（非 alpine 镜像原因、depguard 白名单理由、`.env.example`/`values.yaml` 变量说明和迁移标记除外）。
- **文档同步**：行为变化时同步更新对应文档（`README.md`、`AGENTS.md`、`deploy/` 与 `sandbox/` 下的文档，以及 `internal/app/agent/help.md` 和各插件 `help.md`）。
- **提交信息**：采用 Conventional Commits，只记录最终行为与维护约束，不写对话过程或被否决的尝试。
