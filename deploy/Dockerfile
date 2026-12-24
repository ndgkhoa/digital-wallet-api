FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/wallet ./cmd/wallet

# banksim is the simulated bank for local runs and CI; the release image never contains it.
FROM build AS banksim-build
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /out/banksim ./cmd/banksim

FROM gcr.io/distroless/static-debian13:nonroot AS banksim
COPY --from=banksim-build /out/banksim /usr/local/bin/banksim
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/banksim"]

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/wallet /usr/local/bin/wallet
# The public API, health and metrics, and the merchants' gRPC API; the addresses are the config defaults.
EXPOSE 8080 8081 9090
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=5s --timeout=4s --start-period=10s CMD ["/usr/local/bin/wallet", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/wallet"]
CMD ["serve"]
