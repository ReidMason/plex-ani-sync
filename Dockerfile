FROM node:24-alpine AS web
WORKDIR /web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN --mount=type=cache,target=/pnpm/store \
    --mount=type=cache,target=/root/.cache/node/corepack \
    pnpm install --frozen-lockfile --store-dir=/pnpm/store
COPY web/ ./
ARG VERSION=dev
# CI type-checks before an image is tagged, so skip tsc here
RUN VERSION=${VERSION} node_modules/.bin/vite build

FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY internal/ internal/
COPY cmd/ cmd/
# Compiles everything but the embedded web app while the web stage runs
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath ./cmd/plex-ani-sync/server
COPY web/embed.go web/
COPY --from=web /web/dist web/dist
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /plex-ani-sync ./cmd/plex-ani-sync

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /plex-ani-sync /plex-ani-sync
EXPOSE 8080
ENTRYPOINT ["/plex-ani-sync"]
