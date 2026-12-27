# nanocell 的 C 库要用 glibc，所以镜像不用 alpine。
FROM rust:1.100.1-trixie AS nanocell
ARG NANOCELL_COMMIT=ae7fb05f1b7551c0cf1b3b7ea657b3d00dbd985cbef289a8fc1206f826a7b26c
RUN git clone --quiet https://github.com/nanocell-labs/nanocell /src \
 && git -C /src checkout --quiet "$NANOCELL_COMMIT"
WORKDIR /src
# 上游在这个提交里没有更新 Cargo.lock 里它自己的一个包，不先更新的话 --locked 会失败。
RUN cargo update --quiet --workspace \
 && CARGO_PROFILE_RELEASE_LTO=thin CARGO_PROFILE_RELEASE_CODEGEN_UNITS=16 \
    cargo build --quiet --locked --release -p nanocell-ffi \
 && strip --strip-unneeded target/release/libnanocell_ffi.so \
 && install -D -t /out target/release/libnanocell_ffi.so crates/nanocell-ffi/include/nanocell_ffi.h \
 && rm -rf target "$CARGO_HOME/registry"

FROM golang:1.27.4-trixie AS source
COPY --from=nanocell /out/libnanocell_ffi.so /usr/local/lib/
COPY --from=nanocell /out/nanocell_ffi.h /usr/local/include/
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/zefiro-script cmd/zefiro-script
COPY internal/lib internal/lib
COPY internal/script internal/script
COPY protocol/script protocol/script

FROM source AS test
RUN go vet -tags nanocell ./cmd/zefiro-script ./internal/script/... \
 && go test -race -tags nanocell ./internal/script/... \
 && go test -tags nanocell ./internal/script/...

FROM source AS build
ARG VERSION=dev
ARG COMMIT=""
RUN go build -tags nanocell -trimpath \
    -ldflags "-s -w -X main.version=$VERSION -X main.commit=$COMMIT" \
    -o /out/usr/local/bin/zefiro-script ./cmd/zefiro-script

FROM gcr.io/distroless/cc-debian13:nonroot
COPY --from=nanocell /out/libnanocell_ffi.so /usr/local/lib/
COPY --from=build /out /
USER 65532:65532
EXPOSE 8090 9090
HEALTHCHECK --start-period=30s --start-interval=1s --interval=10s --timeout=3s --retries=3 \
    CMD ["/usr/local/bin/zefiro-script", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/zefiro-script"]
CMD ["serve"]
