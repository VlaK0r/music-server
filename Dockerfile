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
    go build -trimpath -ldflags="-s -w" -o /out/music-server ./cmd/music-server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/music-server /music-server
ENV MUSIC_DB_PATH=/data/music.db
VOLUME ["/data"]
USER nonroot:nonroot
ENTRYPOINT ["/music-server"]
