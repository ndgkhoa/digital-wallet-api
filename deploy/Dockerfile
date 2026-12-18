FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/wallet ./cmd/wallet

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/wallet /usr/local/bin/wallet
ENV WALLET_HTTP_ADDR=:8080 \
    WALLET_ADMIN_ADDR=:8081
EXPOSE 8080 8081
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=5s --timeout=4s --start-period=10s CMD ["/usr/local/bin/wallet", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/wallet"]
CMD ["serve"]
