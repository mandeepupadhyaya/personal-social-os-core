# syntax=docker/dockerfile:1

FROM golang:1.27.4-bookworm AS builder
WORKDIR /src

COPY apps/server/go.mod apps/server/go.sum ./
RUN go mod download

COPY apps/server/ ./
COPY pages-demo/ ./cmd/openpost/public/
RUN printf '%s\n' '{"schema_version":1,"routes":["/","/settings"]}' > ./cmd/openpost/public/app-routes.json
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/server ./cmd/openpost

FROM postgres:17-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata ffmpeg && rm -rf /var/lib/apt/lists/*
WORKDIR /app

COPY --from=builder /app/server /app/server

RUN mkdir -p /data/media && chown -R postgres:postgres /data /app

ENV OPENPOST_MEDIA_PATH=/data/media

USER postgres

EXPOSE 8080
ENTRYPOINT ["/app/server"]
