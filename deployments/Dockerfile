FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/commissary ./cmd/commissary

FROM alpine:3.20
RUN apk add --no-cache ffmpeg ca-certificates \
    && addgroup -g 10001 commissary \
    && adduser -D -u 10001 -G commissary commissary \
    && mkdir -p /data/blobs /data/tmp \
    && chown -R commissary:commissary /data
COPY --from=builder /out/commissary /usr/local/bin/commissary
USER 10001:10001
WORKDIR /home/commissary
EXPOSE 8080 9090
ENTRYPOINT ["commissary"]
