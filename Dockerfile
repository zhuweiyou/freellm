FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
# go.mod 里 replace opencode2api => ./thirdparty/opencode2api，
# go mod download 解析模块图前必须先有这个子模块的 go.mod / go.sum。
COPY thirdparty/opencode2api/go.mod thirdparty/opencode2api/go.sum ./thirdparty/opencode2api/
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/freellm ./cmd/freellm

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && addgroup -S freellm && adduser -S -G freellm freellm
WORKDIR /app
COPY --from=builder /out/freellm /usr/local/bin/freellm
USER freellm
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/freellm"]
CMD ["-config", "/app/config.toml"]
