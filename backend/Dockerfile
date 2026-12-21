# syntax=docker/dockerfile:1

FROM golang:1.27-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/payguard-server ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates wget \
    && adduser -D -u 10001 payguard

WORKDIR /app
COPY --from=builder /out/payguard-server /app/payguard-server

USER payguard

ENV APP_ENV=development \
    APP_HOST=0.0.0.0 \
    APP_PORT=18080 \
    LOG_LEVEL=info

EXPOSE 18080

HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=5 \
    CMD wget -qO- http://127.0.0.1:18080/ready >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/app/payguard-server"]
