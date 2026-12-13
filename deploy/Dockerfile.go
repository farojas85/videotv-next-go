FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/videotv-api ./cmd/api

FROM alpine:3.21
RUN apk add --no-cache ca-certificates ffmpeg \
    && adduser -D -H -u 10001 appuser \
    && mkdir -p /var/cache/videotv/hls /var/cache/videotv/optimize \
    && chown -R appuser:appuser /var/cache/videotv
COPY --from=builder /out/videotv-api /usr/local/bin/videotv-api
USER appuser
EXPOSE 8080
CMD ["videotv-api"]
