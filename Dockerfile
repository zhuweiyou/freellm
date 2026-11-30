FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/ocproxy ./cmd/ocproxy

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && adduser -S -G ocproxy ocproxy
WORKDIR /app
COPY --from=builder /out/ocproxy /usr/local/bin/ocproxy
USER ocproxy
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/ocproxy"]
CMD ["-config", "/app/config.json"]
