# syntax=docker/dockerfile:1

# Stage 1: build the UI. web/embed.go embeds web/dist into the Go binary.
FROM oven/bun:1.4 AS web
WORKDIR /web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN bun run build

# Stage 2: build the static binary.
FROM golang:1.27 AS build
ARG VERSION=dev
# Build tags, e.g. "noexec" for an agent that cannot run commands in containers.
ARG TAGS=""
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
RUN CGO_ENABLED=0 go build -tags "${TAGS}" -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/didban ./cmd/didban
# An empty /data to copy into the final image, so a named volume mounted
# there inherits ownership by the nonroot user.
RUN mkdir /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/didban /didban
COPY --from=build --chown=65532:65532 /out/data /data
ENTRYPOINT ["/didban"]
CMD ["hub", "-config", "/etc/didban/hub.json"]
