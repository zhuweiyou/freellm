# freellm

把**订阅**（Clash YAML、Surge、Quantumult X、sing-box JSON、ssd://、base64 或明文 URI 列表、纯文本节点）变成一个 OpenAI / Anthropic 兼容的免费模型 API。一个进程同时提供两个渠道：

- **opencode**（opencode.ai 免费通道）
- **kilo**（Kilo AI Gateway 匿名免费通道）

两个渠道的模型合并在一起，用同一个端口、同一个 Key 提供；模型 id 带渠道前缀（`opencode/...`、`kilo/...`），请求按前缀路由到对应渠道。

<p align="center">
  <img src="assets/magpie-opencode.png" alt="FreeLLM OpenCode · magpie 供应商卡片（10 个免费模型）" width="48%" />
  <img src="assets/magpie-kilo.png" alt="FreeLLM Kilo · magpie 供应商卡片（13 个免费模型）" width="48%" />
</p>

有两种用法：**magpie 插件**（图形化管理，推荐），或**服务端部署**（本地 / Docker）。

---

## 一、magpie 插件

适合：用 [magpie](https://usemagpie.ai) 统一管理账号、路由和故障切换。

<p>
  <a href="https://usemagpie.ai/p/magpie-freellm">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://usemagpie.ai/img/add-to-magpie-light.svg">
      <img src="https://usemagpie.ai/img/add-to-magpie.svg" alt="Add to magpie" width="176" height="40">
    </picture>
  </a>
</p>

点击上面的按钮会打开 magpie 的插件页并弹出 `magpie-freellm` 的详情，确认后点「安装」即可（链接本身不会自动安装）。

### 1. 安装

```bash
magpie plugin add magpie-freellm
```

直接安装 npm 包即可：主包通过 `optionalDependencies` 按当前平台自动拉取对应的
`@zhuweiyou/freellm-{win32,linux,darwin}-{x64,arm64}` 二进制包，不需要 Go 工具链，也不需要本地编译。

本地开发调试时：

```bash
make build   # 或 pnpm build:current
magpie plugin add ./packages/magpie-freellm
```

### 2. 添加账号

装好后在 magpie 里打开 **供应商 → 添加供应商 → 来自插件**，能看到 **FreeLLM OpenCode** 和 **FreeLLM Kilo** 两个供应商；选择其中一个添加账号（填订阅）即可。

- 在哪个供应商下添加账号，就用哪个渠道
- 账号凭据填 **订阅地址**（Clash YAML、Surge、Quantumult X、sing-box JSON、ssd://、base64 或明文 URI 列表（如 vless、vmess、trojan、ss、hysteria2 等）或纯文本 `IP:PORT`；支持 `http(s)://`、`file://` 或本地路径）
- 下一步选网关策略：填充优先（默认）或轮询
- 再选主动探测间隔：10 分钟 / 30 分钟（建议）/ 1 小时 / 关闭（仅 TLS 探测）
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
subscriptions = ["你的订阅地址或本地路径"]
channels = ["opencode", "kilo"]
strategy = "fill-first"
retry = 3
health_check_interval = "30m"
active_probe_interval = "30m"
subscription_refresh_interval = "30m"
connect_timeout = "60s"
log_level = "info"
```

- `listen`：监听地址，默认 `127.0.0.1:8090`
- `server_keys`：客户端访问用的 Key，可填多个；必填
- `subscriptions`：订阅地址，支持 Clash YAML、Surge、Quantumult X 配置、sing-box JSON、`ssd://`、base64 或明文 URI 列表（如 vless、vmess、trojan、ss、hysteria2 等）或纯文本 `IP:PORT`，`https://`、`http://`、`file://` 或本地路径均可，可填多个；必填
- `channels`：要挂载的渠道，取值 `opencode` / `kilo`（可只填一个来只开单渠道）；不填或留空数组 = 两个渠道全开
- `strategy`：`fill-first`（默认，固定节点直到失败）或 `round-robin`（每次换节点）
- `retry`：单请求最多尝试节点数，`1-20`，默认 `3`
- `health_check_interval`：健康检查间隔，Go duration 格式，如 `"30s"`、`"30m"`；`"0s"` 表示关闭定时健康检查，默认 `"30m"`
- `active_probe_interval`：主动探测间隔（经节点向真实上游发最小请求，只有 2xx 才算健康；会消耗免费额度），Go duration 格式，如 `"30m"`、`"1h"`；`"0s"` 表示关闭主动探测，只做 TLS 探测，默认 `"30m"`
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
- **模型**：请求 `GET /v1/models` 获取。服务端模型 id **始终**带渠道前缀：`opencode/<模型id>`、`kilo/<模型id>`（只挂一个渠道也一样），请求时直接使用带前缀的 id，网关会拆掉前缀并按渠道路由。magpie 插件里仍使用不带前缀的模型名（每个 provider 独立展示）。

健康检查：`GET /healthz`、`GET /freellm/health`（节点池状态：`nodes` 为聚合统计，`channels` 为各渠道各自的统计）。

---

## 说明

- 只暴露**免费模型**：opencode 的免费通道、kilo 的匿名免费层。
- 服务端是**合并列表**：opencode 与 kilo 的免费模型合并在一个列表里；模型 id 始终带 `opencode/`、`kilo/` 前缀，网关按前缀路由并去掉前缀后转发上游。
- magpie 插件里是**两张独立供应商卡**，模型按卡区分。
- kilo 渠道的模型名**原样保留上游 id**（含 `/`，如 `kilo-auto/free`），选择时照常用即可。
- 健康检查按**启用的渠道**选探测目标：只开 kilo 就只探 `ai-gateway.kilo.ai`，只开 opencode 就只探 `opencode.ai`（见下方 `channels`）。节点在 TLS 探测之外还会按 `active_probe_interval` 做**主动探测**：opencode 经该节点向匿名上游发一个最小 `big-pickle` 请求（请求由子模块的 `AnonymousProbeRequest` 构造），kilo 发一个最小 `kilo-auto/free` 请求；只有上游 2xx 才记为健康，429/5xx 会把节点标成不健康并冷却。`active_probe_interval = "0s"` 时关闭主动探测，只保留 TLS 探测；主动探测按节点×渠道记录上次探测完成时间，间隔到了才会再次发请求（默认 `30m`）；不健康节点在启用主动探测的渠道上也会按该间隔重试，期间不会每轮空转 TLS。**健康/冷却状态按渠道隔离**，一个渠道探测失败不会影响另一个渠道使用该节点。订阅刷新只探测新增节点，同一节点（按节点配置的稳定 Key 匹配）会保留原有健康状态和探测计时。
- 模型目录是**内置**的（不实时拉上游）；上游更新时按 `AGENTS.md` 第 12 节重新写入各渠道的 `models.go` 再重编译。
- 代码结构按业务模块拆分，业务包之间不互相 import；依赖由 `cmd/freellm` 组装，路由与鉴权统一使用 go-chi，开发细节见 [`AGENTS.md`](AGENTS.md)。

---

## License

[MIT](LICENSE)
