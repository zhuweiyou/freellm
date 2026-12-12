# freellm

把 **Clash 订阅**变成一个 OpenAI / Anthropic 兼容的免费模型 API。一个进程同时提供两个渠道：

- **opencode**（opencode.ai 免费通道）
- **kilo**（Kilo AI Gateway 匿名免费通道）

两个渠道的模型合并在一起，用同一个端口、同一个 Key 提供；请求按模型名自动路由到对应渠道。

<p align="center">
  <img src="assets/magpie-opencode.png" alt="FreeLLM OpenCode · magpie 供应商卡片（10 个免费模型）" width="48%" />
  <img src="assets/magpie-kilo.png" alt="FreeLLM Kilo · magpie 供应商卡片（13 个免费模型）" width="48%" />
</p>

有两种用法：**magpie 插件**（图形化管理，推荐），或**服务端部署**（本地 / Docker）。

---

## 一、magpie 插件

适合：用 [magpie](https://usemagpie.ai) 统一管理账号、路由和故障切换。

### 1. 安装

```bash
make build
magpie plugin add ./magpie-freellm
```

### 2. 添加账号

装好后在 magpie 里打开 **供应商 → 添加供应商 → 来自插件**，能看到 **FreeLLM OpenCode** 和 **FreeLLM Kilo** 两个供应商；选择其中一个添加账号（填订阅）即可。

- 在哪个供应商下添加账号，就用哪个渠道
- 账号凭据填 **Clash 订阅地址**（支持 `http(s)://` 或本地 yml 路径）
- 下一步选网关策略：填充优先（默认）或轮询
- 每个订阅 = 一个独立账号，账号之间由 magpie 负责路由和切换
- 同一个订阅可以同时加到两个渠道，互不影响

两个渠道的模型在 magpie 里合并展示，选择模型时无需关心它来自哪个渠道。

---

## 二、服务端部署（本地 / Docker）

适合：自己起一个 API 网关给各类客户端（OpenAI SDK、Cherry Studio、NextChat、OpenCode 等）用。

### 1. 准备配置

```bash
cp config.example.toml config.toml
```

编辑 `config.toml`：

```toml
listen = "127.0.0.1:8090"
server_keys = ["换成你自己的key"]
subscriptions = ["你的 Clash 订阅地址或本地 yml 路径"]
channels = ["opencode", "kilo"]
strategy = "fill-first"
retry = 3
health_check_interval = "10m"
subscription_refresh_interval = "30m"
connect_timeout = "60s"
log_level = "info"
```

- `listen`：监听地址，默认 `127.0.0.1:8090`
- `server_keys`：客户端访问用的 Key，可填多个；必填
- `subscriptions`：Clash 订阅地址，支持 `https://`、`http://`、`file://` 或本地路径，可填多个；必填
- `channels`：要挂载的渠道，取值 `opencode` / `kilo`（可只填一个来只开单渠道）；不填或留空数组 = 两个渠道全开
- `strategy`：`fill-first`（默认，固定节点直到失败）或 `round-robin`（每次换节点）
- `retry`：单请求最多尝试节点数，`1-20`，默认 `3`
- `health_check_interval`：健康检查间隔，Go duration 格式，如 `"30s"`、`"10m"`；`"0s"` 表示关闭，默认 `"10m"`
- `subscription_refresh_interval`：订阅刷新间隔，Go duration 格式；`"0s"` 表示关闭，默认 `"30m"`
- `connect_timeout`：建连超时，Go duration 格式，如 `"60s"`，默认 `"60s"`
- `upstream_opencode`：可选，覆盖 opencode 匿名上游，默认 `https://opencode.ai/inference`
- `upstream_kilo`：可选，覆盖 kilo 上游，默认 `https://ai-gateway.kilo.ai/api/v1`
- `log_level`：日志级别，`info` / `debug`，默认 `info`

### 2. 本地运行

需要 Go 1.27+：

```bash
make build
./bin/freellm -config config.toml
```

### 3. Docker 运行

**方式一：直接拉取已构建镜像（推荐）**

```bash
docker pull ghcr.io/zhuweiyou/freellm:latest
docker run -d --name freellm -p 8090:8090 \
  -v "$PWD/config.toml:/app/config.toml:ro" \
  ghcr.io/zhuweiyou/freellm:latest
```

**方式二：从源码自行构建**

```bash
docker build -t freellm .
docker run -d --name freellm -p 8090:8090 \
  -v "$PWD/config.toml:/app/config.toml:ro" freellm
```

### 4. 客户端接入

- **Base URL**：`http://127.0.0.1:8090/v1`
- **API Key**：`server_keys` 里的值
- **模型**：请求 `GET /v1/models` 获取。opencode 与 kilo 两个渠道的免费模型合并在这一份列表里（同名按 id 去重，不加前缀）；直接用列表里的模型名请求即可，网关会自动路由到对应渠道。

健康检查：`GET /healthz`、`GET /freellm/health`（节点池状态）。

---

## 说明

- 只暴露**免费模型**：opencode 的免费通道、kilo 的匿名免费层。
- 服务端是**合并列表**：opencode 与 kilo 的免费模型合并在一个列表里（同名按 id 去重）；直接用列表里的模型名请求即可，网关自动路由到对应渠道。
- magpie 插件里是**两张独立供应商卡**，模型按卡区分。
- kilo 渠道的模型名**原样保留上游 id**（含 `/`，如 `kilo-auto/free`），选择时照常用即可。
- 健康检查按**启用的渠道**选探测目标：只开 kilo 就只探 `ai-gateway.kilo.ai`，只开 opencode 就只探 `opencode.ai`（见下方 `channels`）。
- 模型目录是**内置**的（不实时拉上游）；上游更新时按 `AGENTS.md` 第 12 节重新写入各渠道的 `models.go` 再重编译。
- 代码结构按业务模块拆分，业务包之间不互相 import；依赖由 `cmd/*/main.go` 组装，路由与鉴权统一使用 go-chi，开发细节见 [`AGENTS.md`](AGENTS.md)。
