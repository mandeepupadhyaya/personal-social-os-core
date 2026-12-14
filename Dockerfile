# syntax=docker/dockerfile:1

FROM golang:1.27.4-bookworm AS builder
WORKDIR /src

COPY apps/server/go.mod apps/server/go.sum ./
RUN go mod download

COPY apps/server/ ./
COPY pages-demo/ ./cmd/openpost/public/
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/server ./cmd/openpost

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata && rm -rf /var/lib/apt/lists/*
WORKDIR /app

COPY --from=builder /app/server /app/server

EXPOSE 8080
ENTRYPOINT ["/app/server"]
