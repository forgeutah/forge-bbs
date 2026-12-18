# syntax=docker/dockerfile:1.7

# Build natively and cross-compile: modernc.org/sqlite is pure Go, so CGO
# stays off and the result is one static binary. Keep the Go version in step
# with go.mod.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ENV CGO_ENABLED=0
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/forge-bbs ./cmd/forge-bbs

# distroless/static: no shell, no package manager, CA certificates included
# (forge-bbs calls forge-proxy over HTTPS).
#
# This runs as root on purpose. A Fly volume is mounted owned by root, and
# with no shell in the image there is nothing to chown it before dropping
# privileges. The container is the only thing in its Fly microVM, and the
# binary never runs a member's commands: every session gets the TUI.
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/forge-bbs /usr/local/bin/forge-bbs

ENV FORGE_BBS_ADDR=0.0.0.0:23234 \
    FORGE_BBS_DATA_DIR=/data
EXPOSE 23234
VOLUME /data

ENTRYPOINT ["/usr/local/bin/forge-bbs"]
