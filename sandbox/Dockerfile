FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build-runner
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY protocol protocol
ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" \
    -o /out/usr/local/bin/zefiro-runner ./cmd/zefiro-runner

FROM golang:1.27.4-trixie AS sandbox

ARG NODE_VERSION=26.14.0
ARG NODE_SHA256=9d71dc178e15eb59247e7acfc863b1ad501d0c8feffbec81ff775d43cfb0e8f1
ARG CLAUDE_CODE_VERSION=2.1.332
ARG PLAYWRIGHT_VERSION=1.66.1

RUN apt-get update \
 && apt-get install -y --no-install-recommends bubblewrap gh jq less procps ripgrep socat xz-utils zip \
 && rm -rf /var/lib/apt/lists/*

RUN curl -fsSLo /tmp/node.tar.xz "https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-x64.tar.xz" \
 && echo "${NODE_SHA256}  /tmp/node.tar.xz" | sha256sum -c - \
 && tar -xJf /tmp/node.tar.xz -C /usr/local --strip-components=1 --no-same-owner \
 && rm /tmp/node.tar.xz

RUN npm install -g "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
 && npm cache clean --force

ENV PLAYWRIGHT_BROWSERS_PATH=/usr/local/share/playwright \
    NODE_PATH=/usr/local/lib/node_modules

RUN npm install -g "playwright@${PLAYWRIGHT_VERSION}" \
 && npm cache clean --force \
 && apt-get update \
 && apt-get install -y --no-install-recommends fonts-noto-cjk \
 && playwright install --with-deps --only-shell chromium \
 && rm -rf /var/lib/apt/lists/*

RUN useradd --create-home --uid 1000 --shell /bin/bash dev \
 && mkdir -p /etc/zefiro /workspace /out /home/dev/go/pkg/mod /home/dev/.cache/go-build /home/dev/.npm \
 && install -d -o dev -g dev /var/cache/zefiro/gomod /var/cache/zefiro/gocache /var/cache/zefiro/npm \
 && chown -R dev:dev /workspace /out /home/dev

ENV GOPATH=/home/dev/go \
    GOCACHE=/home/dev/.cache/go-build \
    PATH=/home/dev/go/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    DISABLE_AUTOUPDATER=1 \
    DISABLE_TELEMETRY=1 \
    DISABLE_ERROR_REPORTING=1 \
    ZEFIRO_NO_DOCKER=1

COPY --chmod=0444 sandbox/rules.md sandbox/shared-data.js /etc/zefiro/
COPY --chmod=0555 sandbox/task.sh /etc/zefiro/task.sh

USER dev
WORKDIR /workspace
CMD ["bash"]

FROM sandbox AS runner
COPY --from=build-runner /out /
ENTRYPOINT ["/usr/local/bin/zefiro-runner"]
CMD ["run"]
