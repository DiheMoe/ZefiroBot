FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY protocol protocol
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG COMMIT=""
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/DiheMoe/ZefiroBot/internal/bootstrap.version=$VERSION -X github.com/DiheMoe/ZefiroBot/internal/bootstrap.commit=$COMMIT" \
    -o /out/usr/local/bin/zefiro ./cmd/zefiro

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out /
USER 65532:65532
EXPOSE 8080 9090
HEALTHCHECK --start-period=30s --start-interval=1s --interval=10s --timeout=3s --retries=3 \
    CMD ["/usr/local/bin/zefiro", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/zefiro"]
CMD ["serve"]
