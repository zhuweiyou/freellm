# AGENTS.md — freellm 代码结构与实现说明

> 本文件面向开发者/智能体，说明**代码怎么写**。用户怎么用见 `README.md`。

## 1. 这是什么

`freellm` 是一个多渠道路由网关：把一个或多个 **Clash 订阅**解析成节点池，做健康检查与选路
（`fill-first` / `round-robin`），再把 OpenAI / Anthropic 请求交给所选**渠道（channel）**的上游实现。

渠道（channel）：

| channel | 上游 | 实现 |
| --- | --- | --- |
| `opencode` | opencode.ai（`/inference`、`/zen`、`/zen/go`） | 复用 `opencode2api` 网关（子模块） |
| `kilo` | `https://ai-gateway.kilo.ai/api/v1`（匿名免费层） | 内置轻量 OpenAI 兼容代理，参考 `zhuweiyou/kilo2api` |

**关键设计：服务端一个进程同时挂所有渠道**，同一端口、同一 Key，`/v1/models` 合并两个渠道的免费模型，
`/v1/chat/completions` 按模型名路由到对应渠道。默认同时挂所有渠道；可用 `channels` 配置限制（见第 7 节）。

## 2. 目录结构与模块边界

```
cmd/
  freellm/                    # 服务端 composition root：config → pool → channels → gateway → http.Server
  magpie-freellm-sidecar/     # sidecar composition root：control API + gateway factory
internal/
  config/                     # 配置加载/归一化、ChannelOpencode/ChannelKilo 常量
  model/                      # 纯 DTO/接口：Dialer、NodeInfo、ProbeTarget、ModelInfo、Strategy 常量
  httpx/                      # 纯 HTTP 小工具：WriteJSON/WriteError/BearerToken
  catalog/                    # 纯转换：ModelInfo → OpenAI /v1/models 行 / magpie 模型表
  transport/                  # 节点池 HTTP transport：NodePool 窄接口 + 换节点重试
  proxypool/                  # 订阅解析 + 节点拨号 + 池化（健康检查/冷却/刷新/选路/统计）
  opencode/                   # opencode 渠道：opencode2api 封装 + 内置模型表（models.go）
  kilo/                       # kilo 渠道：请求整形/SSE + 内置模型表（models.go）
  gateway/                    # 对外 HTTP：chi 路由、中间件、鉴权、模型合并、/magpie/models、health
  sidecar/                    # magpie 控制 API（chi）+ 实例管理，GatewayFactory 由 main 注入
  randid/                     # 随机 hex / UUID（UUID 使用 google/uuid）
  archcheck/                  # 模块依赖守卫测试
```

**依赖规则**：业务包只能依赖 `config`、`model`、`httpx`、`catalog`、`transport`、`randid` 这些共享/纯工具包；
业务包之间禁止互相 import。`cmd/*/main.go` 是唯一组装依赖注入的地方。

**模块协作方式**：接口由消费方在本包定义，不集中放共享 interface 包。例如 `gateway.Channel` 由 `gateway` 定义，
`opencode.Gateway` / `kilo.Gateway` 结构化实现；`transport.NodePool` 由 `transport` 定义，`proxypool.Pool`
结构化实现；`sidecar.Factory` 由 `sidecar` 定义，`cmd/magpie-freellm-sidecar` 实现。具体实现通过 main 注入。

## 3. 运行模型（服务端 vs sidecar）

- **服务端**（`cmd/freellm`）：`config.Channels` 为空 ⇒ 挂**所有渠道**（opencode + kilo）。`main` 自己创建
  `proxypool.Pool`、`opencode.Gateway`、`kilo.Gateway`、`gateway.Gateway` 和 `http.Server`。
- **sidecar**（`cmd/magpie-freellm-sidecar`）：`main` 实现 `sidecar.Factory`，每个 `(channel, subscription)`
  创建一个独立网关实例（自己的 pool、渠道、gateway 和 http.Server）；`internal/sidecar` 只负责控制 API 和
  实例生命周期，不知道具体渠道类型。

`channels` 配置项可限制服务端挂载的渠道（空/省略 = 全部）；magpie sidecar 仍用同一字段把实例限定到单渠道。

**健康检查按渠道选目标**（`cmd/*/main.go` 组装）：节点探测只探**已启用渠道**的上游——opencode 使用
`cfg.UpstreamOpencode` 的 host，kilo 使用 `cfg.UpstreamKilo` 的 host（仍先做 `1.1.1.1:443` 验隧道），
通过 `pool.SetProbeTargets` 注入 `[]model.ProbeTarget`。

## 4. opencode 渠道

- `internal/opencode/gateway.go`：`New(cfg, pool, connectTimeout, logger)` 打造 `opencode2api` 网关；
  `pool` 是包内定义的 `transport.NodePool` 窄接口，opencode 不 import `proxypool`。
- `internal/opencode/roundtripper.go`：`NewClients` 返回 regular / bun 两个 `*http.Client`；通用重试逻辑在
  `internal/transport`，Bun TLS 指纹传输留在 opencode 包内。
- 因为 `api.SetProxyTransportFactory` 是**进程级**的，`gatewayBuildMu` 串行化 setter + 构造，保证同进程多个
  实例各自绑定自己的池子。
- `Gateway.Handler()` 返回 chi router；`GET /v1/models` 直接输出内置目录，其余路径交给 `opencode2api` handler。

## 5. kilo 渠道（`internal/kilo`）

按 `kilo2api` 的方式请求上游匿名免费层：

- **构造**：`kilo.New(baseURL, *http.Client, logger)`；HTTP client 由 main 从 `transport.NewHTTPClient(pool, ...)`
  构造后注入，kilo 不 import `proxypool`/`opencode`。
- **鉴权与头**：`Authorization: Bearer anonymous`；`user-agent: opencode-kilo-provider/7.0.0`、
  `http-referer: https://kilo.ai/`、`x-title: Kilo Code`、`x-kilocode-editorname`、
  `x-kilocode-machineid`（进程内稳定）、`x-kilocode-taskid` / `x-kilocode-projectid`（每请求随机）。
- **请求整形**（`sse.go: buildPayload/cleanMessages`）：`messages[].reasoning_content → reasoning`、
  补 `stream_options.include_usage`、删 `api_key/apiKey/metadata`、工具调用 `arguments` 对象转字符串。
- **响应**：流式逐帧把 `reasoning` 镜像成 `reasoning_content`（`sseMirror`）；非流式把上游 SSE 聚合成
  一个 `chat.completion`（`sseCollector`）或给 JSON 补 `reasoning_content`（`decorateJSON`）。
- **错误**：上游非 2xx 翻成 OpenAI 风格错误体（`upstreamErrorBody`）。
- **模型目录来源（内置结构化数据，不实时拉取）**：kilo 的免费模型表写死在 `internal/kilo/models.go`
  的 `var builtinModels = []model.ModelInfo{...}`（真实上游 id、上下文、模态、参数等结构化字段）。运行期不请求
  上游，`Gateway.Models()` 直接返回它；`GET /v1/models` 只输出 `free=true` 的条目。
- **模型 id 原样使用**：上游 id 含 `/`（如 `kilo-auto/free`、`meta/muse-ember-1.1:free`）就**原样暴露、原样转发**，
  不替换斜杠、不加/去前缀。
- **路由判据**：合并服务端按**模型归属**路由（见第 6 节）——该 id 在 kilo 目录里→kilo，否则→opencode；不加前缀。

## 6. 网关路由 + 模型目录（`internal/gateway`、`internal/catalog`）

`internal/catalog` **只做形状转换，不含任何模型数据**：
- `catalog.OpenAIRows([]model.ModelInfo)`：把渠道模型 DTO 转成 `/v1/models` 行。
- `catalog.MagpieRows([]model.ModelInfo)`：转成 magpie 模型表 `{ id: entry }`，跳过空 id 与重复 id。

**两个渠道各自持有自己的模型表**：
- kilo → `internal/kilo/models.go` 的 `builtinModels []model.ModelInfo`，经 `kilo.Gateway.Models()` 输出。
- opencode → `internal/opencode/models.go` 的 `builtinModels []model.ModelInfo`，经 `opencode.Gateway.Models()` 输出
  （opencode 的真实可用集很小，上游 `/v1/models` 实际只暴露约 10 个；api.json 里虽有很多 free 项但大多不可
  匿名路由，所以只内置真实可用的那批）。

`internal/gateway` 使用 **go-chi**：
- `chi.NewRouter()` 注册 `GET /healthz`、`GET /freellm/health`，以及带 `authMiddleware` 的受保护路由组；
- `GET /v1/models`：按渠道顺序合并 `channel.Models()`，**不加渠道前缀**，同 id 保留一条（opencode 优先）；
- `POST /v1/chat/completions`：按模型归属路由到对应 channel 的 `Handler()`；未知 → 第一个渠道（opencode）；
- `GET /magpie/models`：输出单渠道（sidecar）或合并后的 magpie 模型表；
- 其它路径（`/v1/responses`、`/v1/messages` 等）由 chi 的 `/*` fallback 转给第一个渠道。
- **业务 handler 内部不判断路径/HTTP method/权限**；这些由 chi 路由和中间件负责。

## 7. 配置字段（`internal/config/config.go`，TOML 格式）

配置文件使用 TOML（示例见 `config.example.toml`），字段名与下表一致；`Load` 会拒绝未知字段。

| 字段 | 说明 |
| --- | --- |
| `listen` | 监听地址 |
| `server_keys` | 客户端 Key（多个） |
| `subscriptions` | Clash 订阅地址/本地路径（可多个） |
| `strategy` | `fill-first` / `round-robin` |
| `retry` | 单请求最多尝试节点数 |
| `health_check_interval` / `subscription_refresh_interval` | 健康检查 / 订阅刷新间隔，Go duration 字符串（如 `"10m"` / `"30m"`），`"0s"` 关闭 |
| `connect_timeout` | 建连超时，Go duration 字符串（如 `"60s"`） |
| `upstream_opencode` | 可选，覆盖 opencode 匿名上游（默认 `https://opencode.ai/inference`，测试/镜像用） |
| `upstream_kilo` | 可选，覆盖 kilo 上游（默认 `https://ai-gateway.kilo.ai/api/v1`） |
| `log_level` | `info` / `debug` |
| `channels` | 可选，限制服务端挂载的渠道（`["opencode"]` / `["kilo"]` / 两者）；空或省略 = 全部。sidecar 也用它设单渠道 |

`upstream_*` 不是环境变量，只是可选的上游覆盖，平时不用写（默认值内置）。`Load` 使用
TOML 解码并拒绝未识别字段，写错字段会报错。

## 8. 子模块 opencode2api

`thirdparty/opencode2api` 是 git submodule，指向 `zhuweiyou/opencode2api` 的 `ocproxy-dep` 分支，只有
`opencode` 渠道用。`go.mod` 用 `replace opencode2api => ./thirdparty/opencode2api`。构建前：
`git submodule update --init --recursive`。上游更新只在子模块里做（见历史 README），本仓库只 bump 指针。
`opencode2api/pkg/ocproxy` 是依赖仓库的包名，本仓库重命名时**保留**不改。

## 9. magpie 插件（`magpie-freellm`）

- magpie 把插件包里**每个以 `Plugin` 结尾的具名导出**当作独立 provider。因此 `index.mjs` 导出
  `FreellmOpencodePlugin` 和 `FreellmKiloPlugin`，对应 provider id `freellm-opencode` / `freellm-kilo`。
- `CHANNELS` 表：每个渠道的 `id` / `name` / `sidecar`（传给 Go 的 channel 值）/ `icon`。**不含任何模型数据**。
- 共享一个 `SidecarManager`（按 directory 缓存），一个控制进程承载所有实例。
- `sidecar.mjs`：`ensure(channel, subscription, strategy)` 以 `channel::subscription` 为键，POST
  `/instances {channel, subscription, strategy}` 拿到某个 loopback 端口的网关实例；`health/restart/stop`
  同理带 channel。控制进程可被新插件 host 通过 `control.json` 认领。
- `models.mjs`：只有 `read(instance)`，`fetch` 实例的 `/magpie/models` 并原样返回 Go 生成的 magpie
  模型表。**没有任何模型名/上下文/形状逻辑**（数据在各渠道 `models.go`，形状转换在 `internal/catalog`）。
- 账号 = 一个 Clash 订阅；`auth.methods[0]` 是 keyless 的订阅输入 + 策略选择，无 channel 选择。

## 10. 构建 / 测试

```bash
make build   # bin/freellm、bin/magpie-freellm-sidecar
make vet
make test    # go test ./...
cd magpie-freellm && node --test test/plugin.test.mjs
```

发版只在 GitHub Actions 的 **Release tag** workflow 手动触发，选择 `patch` / `minor` / `major`，不再由 `main` push 自动触发。
workflow 会在打 tag 前自动把 `magpie-freellm/package.json` 和 `magpie-freellm/package-lock.json` 的版本号改成同一个版本，并提交到 `main`。

约定：Go 代码 `gofmt`；错误对外统一 OpenAI 风格；日志用 slog（服务端）/ log（sidecar）。
HTTP 路由统一使用 **go-chi**，鉴权使用 chi middleware；不要在业务 handler 内判断路径、HTTP method 或权限。

## 11. 上游参考

- `https://github.com/zhuweiyou/kilo2api`（kilo 上游请求/整形/SSE 的原始实现）
- `thirdparty/opencode2api`（opencode 网关）
- magpie 多 provider 约定：一个包多个以 `Plugin` 结尾的具名导出 = 多个供应商。

## 12. 模型目录（内置数据 / 如何更新）

opencode 与 kilo 的模型目录都是**写死的结构化 Go 数据**，运行期完全不请求上游（修掉了“实时拉不到就空列表 /
magpie 报 couldn’t get its vendor’s list”的问题）。没有 JSON、没有 fetch 程序、没有 `//go:embed`。

| 文件 | 渠道 | 内置数据 | 输出 |
| --- | --- | --- | --- |
| `internal/kilo/models.go` | kilo | `var builtinModels = []model.ModelInfo{...}`（真实上游 id、ContextWindow、模态、参数、`Free: true`） | `kilo.Gateway.Models()` → `/v1/models` 行 |
| `internal/opencode/models.go` | opencode | `var builtinModels = []model.ModelInfo{...}` | `opencode.Gateway.Models()` → `/v1/models` 行 |

**如何更新（上游目录变化时）**：

1. 取数据：
   - kilo：经节点池 `GET {upstream_kilo}/models`（匿名头 `Authorization: Bearer anonymous` + `x-kilocode-*`），
     得到原始 JSON，挑出免费模型。
   - opencode：真实**可用**集看上游 `/v1/models`（约 10 个）；每个模型的上下文/多模态等元数据看
     `https://models.opencode.ai/api.json`（对应模型的 `limit.context` / `limit.input` / `limit.output` /
     `modalities` / `reasoning` 等）。注意 api.json 里免费项很多（opencode provider 约 57 个），但多数不可
     匿名路由，**只收上游 `/v1/models` 实际返回的那批**，否则会 410。
2. 把新的免费模型按 `model.ModelInfo` 的字段逐个补进对应 slice；
   id **原样保留**（含 `/`，如 `kilo-auto/free`、`meta/muse-ember-1.1:free`），不替换斜杠、不加前缀。
3. `make build` 重新编译（数据在源码里，编译即生效）。
