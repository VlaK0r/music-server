# syntax=docker/dockerfile:1

FROM golang:1.27.5-alpine AS build
WORKDIR /src

RUN apk add --no-cache ca-certificates
COPY go.mod ./
RUN go mod download
COPY . .

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/music-server ./cmd/music-server \
    && mkdir -p /out/data && chmod 0750 /out/data

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/VlaK0r/music-server" \
      org.opencontainers.image.description="Self-hosted music library and streaming server" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build --chown=65532:65532 /out/music-server /music-server
COPY --from=build --chown=65532:65532 /out/data /data
ENV MUSIC_DB_PATH=/data/music.db \
    MUSIC_ARTWORK_PATH=/data/artwork
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/music-server"]
