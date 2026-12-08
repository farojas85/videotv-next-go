FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/videotv-api ./cmd/api

FROM alpine:3.21
RUN apk add --no-cache ca-certificates ffmpeg
COPY --from=builder /out/videotv-api /usr/local/bin/videotv-api
EXPOSE 8080
CMD ["videotv-api"]
