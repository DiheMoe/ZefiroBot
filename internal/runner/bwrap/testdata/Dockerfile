FROM debian:trixie-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends bubblewrap git jq socat zip \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --uid 1000 dev \
 && install -d -o dev -g dev /data /var/cache/zefiro/demo \
 && echo shared >/var/cache/zefiro/demo/shared.txt \
 && chown dev:dev /var/cache/zefiro/demo/shared.txt \
 && mkdir /etc/zefiro

COPY --chmod=0444 rules.md /etc/zefiro/rules.md
COPY --chmod=0555 task.sh /etc/zefiro/task.sh
COPY --chmod=0555 claude /usr/local/bin/claude

VOLUME /data
USER dev
