FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
# go.mod 里 replace opencode2api => ./thirdparty/opencode2api，
# go mod download 解析模块图前必须先有这个子模块的 go.mod / go.sum。
COPY thirdparty/opencode2api/go.mod thirdparty/opencode2api/go.sum ./thirdparty/opencode2api/
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/ocproxy ./cmd/ocproxy

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && addgroup -S ocproxy && adduser -S -G ocproxy ocproxy
WORKDIR /app
COPY --from=builder /out/ocproxy /usr/local/bin/ocproxy
USER ocproxy
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/ocproxy"]
CMD ["-config", "/app/config.json"]
