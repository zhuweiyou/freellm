# ocproxy

`ocproxy` 是一个独立的 OpenCode 兼容网关：它把多个 Clash 订阅里的节点合并成一个节点池，做健康检查和 `fill-first` / `round-robin` 选路，然后把 OpenAI / Anthropic 请求交给 `opencode2api` 的网关实现处理。

## 架构

```text
客户端（OpenAI / Anthropic 协议）
        │
        ▼
ocproxy :8090
  ├─ 多订阅加载（Clash YAML / 纯文本 / base64 / sing-box）
  ├─ mihomo 节点拨号（ss / vmess / vless / trojan / hysteria2 / http / socks5）
  ├─ 健康检查 + 定时刷新
  ├─ 节点策略：fill-first（默认）/ round-robin
  └─ opencode2api 网关（协议转换、请求整形、SSE）
        │
        ▼
  选中的订阅节点 → opencode.ai
```

`opencode2api` 通过 `thirdparty/opencode2api` 引入。`ocproxy` 是主仓库，`opencode2api` 是依赖；上游更新只发生在依赖仓库，不影响本仓库的 CI / README。

## 配置

```bash
cp config.example.json config.json
```

```json
{
  "listen": "127.0.0.1:8090",
  "server_keys": ["change-this-ocproxy-key"],
  "subscriptions": [
    "https://example.com/subscription-a.yaml",
    "https://example.com/subscription-b.yaml"
  ],
  "strategy": "fill-first",
  "retry": 3,
  "health_interval_sec": 600,
  "refresh_interval_sec": 1800,
  "connect_timeout_ms": 60000,
  "upstream_anonymous": "https://opencode.ai/inference",
  "log_level": "info"
}
```

- `subscriptions`：多个订阅地址，支持 `https://`、`http://`、`file://` 以及相对/绝对本地路径
- `strategy`：`fill-first`（默认，固定一个健康节点直到失败）或 `round-robin`（每次请求换节点）
- `retry`：单次请求最多尝试的节点数
- `health_interval_sec`：健康检查间隔，0 关闭
- `refresh_interval_sec`：订阅刷新间隔，0 关闭

## 运行

```bash
make build
./bin/ocproxy -config config.json
```

API：

- `GET /healthz`
- `GET /v1/models`
- `POST /v1/chat/completions`
- `POST /v1/responses`
- `POST /v1/messages`
- `GET /ocproxy/health`：节点池状态

客户端 Base URL 填 `http://127.0.0.1:8090/v1`，Key 用 `server_keys` 里的值。`/healthz` 和 `/ocproxy/health` 公开，其余 `/v1/*` 请求先经过 chi 鉴权中间件。

## 开发

```bash
make test
make vet
make build
```

依赖初始化：

```bash
git submodule update --init --recursive
```

## 依赖更新

`thirdparty/opencode2api` 是 git submodule，指向 `zhuweiyou/opencode2api` 的 `ocproxy-dep` 分支。上游更新流程：

```bash
cd thirdparty/opencode2api
git remote add upstream git@github.com:jasonxu114514/opencode2api.git  # 首次执行
git fetch upstream
git merge upstream/main
git push origin ocproxy-dep
```

然后在本仓库提交新的 submodule 指针。`ocproxy` 本身不 merge 上游。

## magpie 插件

`magpie-ocproxy/` 是 magpie 的供应商插件：一个 Clash 订阅地址就是一个 magpie 账号。

安装：

```bash
go install ./cmd/magpie-ocproxy-sidecar
magpie plugin add ./magpie-ocproxy
magpie plugin login ocproxy
```

详见 [`magpie-ocproxy/README.md`](magpie-ocproxy/README.md)。
