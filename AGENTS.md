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

## 2. 目录结构

```
cmd/
  freellm/                    # 独立服务端入口：解析 -config，调用 internal/app.Run
  magpie-freellm-sidecar/     # magpie 插件后端：一个控制进程，按 (渠道,订阅) 起多个网关实例
internal/
  config/                     # 配置加载/归一化（含 channels 渠道限制）
  model/                      # 领域模型：Dialer 接口、Strategy、NodeInfo、状态分类
  proxypool/                  # 订阅解析 + 节点拨号 + 池化（健康检查/冷却/刷新/选路）
  opencode/                   # opencode 渠道：transport + 内置模型表（models.go）
  kilo/                       # kilo 渠道：上游请求/整形/SSE + 内置模型表（models.go，见第 5 节）
  catalog/                    # 仅模型形状转换（不含模型表）
  app/                        # 组装：pool + 渠道 handler + HTTP 服务
    app.go                    # RunConfig：按渠道集合构建 handler
    multiplex.go              # 多渠道合并 handler（多 /v1/models、按模型路由 chat）
    http.go                   # /healthz、/freellm/health、chi 鉴权中间件
    auth.go / stats.go
magpie-freellm/               # magpie 插件（Node ESM）：一个包，两个 provider
  index.mjs                   # 导出 FreellmOpencodePlugin / FreellmKiloPlugin
  sidecar.mjs                 # SidecarManager：控制进程与实例生命周期
  models.mjs                  # 只 fetch 实例的 /magpie/models（模型数据在 Go）
thirdparty/opencode2api/      # git submodule，opencode 渠道专用
```

## 3. 运行模型（服务端 vs sidecar）

- **服务端**（`cmd/freellm`）：`config.Channels` 为空 ⇒ 挂**所有渠道**（opencode + kilo），用
  `mergedHandler` 合并。适用单实例对外提供全部免费模型。
- **sidecar**（`cmd/magpie-freellm-sidecar`）：为每个 `(channel, subscription)` 起一个实例，给该实例
  设 `cfg.Channels = []string{channel}` ⇒ 只挂单个渠道。magpie 里 `freellm-opencode` / `freellm-kilo`
  两张卡各自单渠道，互不干扰，模型在 magpie 侧合并。

`channels` 配置项可限制服务端挂载的渠道（空/省略 = 全部）；magpie sidecar 仍用同一字段把实例限定到单渠道。

**健康检查按渠道选目标**（`proxypool`）：节点探测只探**已启用渠道**的上游——opencode → `opencode.ai:443`、
kilo → `ai-gateway.kilo.ai:443`（各自上游地址的 host，仍先做 `1.1.1.1:443` 验隧道）。所以只开 kilo 只探
kilo 上游、不会再去探 `opencode.ai`；两个渠道都开就是两个都探（任一不可达即判该节点不健康）。目标由
`app.channelProbeTargets` 依据 `channels` 生成，经 `pool.SetProbeTargets` 注入。

## 4. opencode 渠道

- `internal/opencode/roundtripper.go`：`NewClients(pool, timeout)` 返回 regular / bun 两个
  `*http.Client`，其 transport 对每次尝试从池子取节点拨号，并在 403/429/5xx 时换节点重试。
- `internal/app/app.go` 通过 `opencode2api` 的 `api.SetProxyTransportFactory` 把这两个 client 注入
  `opencode2api` 网关（`api.New`），`gw.Handler()` 即该渠道的 HTTP handler。
- 因为 `SetProxyTransportFactory` 是**进程级**的，`gatewayBuildMu` 串行化 setter + 构造，保证同进程多个
  实例各自绑定自己的池子。

## 5. kilo 渠道（`internal/kilo`）

按 `kilo2api` 的方式请求上游匿名免费层：

- **鉴权与头**：`Authorization: Bearer anonymous`；`user-agent: opencode-kilo-provider/7.0.0`、
  `http-referer: https://kilo.ai/`、`x-title: Kilo Code`、`x-kilocode-editorname`、
  `x-kilocode-machineid`（进程内稳定）、`x-kilocode-taskid` / `x-kilocode-projectid`（每请求随机）。
- **请求整形**（`sse.go: buildPayload/cleanMessages`）：`messages[].reasoning_content → reasoning`、
  补 `stream_options.include_usage`、删 `api_key/apiKey/metadata`、工具调用 `arguments` 对象转字符串。
- **响应**：流式逐帧把 `reasoning` 镜像成 `reasoning_content`（`sseMirror`）；非流式把上游 SSE 聚合成
  一个 `chat.completion`（`sseCollector`）或给 JSON 补 `reasoning_content`（`decorateJSON`）。
- **错误**：上游非 2xx 翻成 OpenAI 风格错误体（`upstreamErrorBody`）。
- **模型目录来源（内置结构化数据，不实时拉取）**：kilo 的免费模型表写死在 `internal/kilo/models.go`
  的 `var builtinModels = []ModelInfo{...}`（真实上游 id、上下文、模态、参数等结构化字段）。运行期不请求
  上游，`Gateway.modelList` 直接返回它；`GET /models` 只保留 `free=true` 的条目。
- **模型 id 原样使用**：上游 id 含 `/`（如 `kilo-auto/free`、`meta/muse-ember-1.1:free`）就**原样暴露、原样转发**，
  不替换斜杠、不加/去前缀。
- **如何更新**：上游目录变化时，重新拉取一次上游 `/models`，把新的免费模型按同样字段补进 `models.go` 的
  `builtinModels` 即可（见第 12 节），再 `make build`。
- **路由判据**：合并服务端按**模型归属**路由（见第 6 节）——该 id 在 kilo 目录里→kilo，否则→opencode；不加前缀。

## 6. 多渠道合并 + 模型目录（`internal/app/multiplex.go`、`internal/catalog`）

`internal/catalog` **只做形状转换，不含任何模型数据**（`models.go` 移到各渠道包了）：
- `catalog.TableRows(rows)`：把 `/v1/models` 行转成 magpie 模型表 `{ id: entry }`，跳过空 id 与重复 id。
- `catalog.EntryFromRaw(row)`：单行转 magpie 形状（context/limit/capabilities/variants 等）。

**两个渠道各自持有自己的模型表**：
- kilo → `internal/kilo/models.go` 的 `builtinModels`，经 `kilo.Gateway.Models()` 输出。
- opencode → `internal/opencode/models.go` 的 `builtinModels`，经 `opencode.BuiltinModelRows()` 输出
  （opencode 的真实可用集很小，上游 `/v1/models` 实际只暴露约 10 个；api.json 里虽有很多 free 项但大多不可
  匿名路由，所以只内置真实可用的那批）。

opencode / kilo 两路的 `/v1/models` 都直接返回内置数据（opencode：`withBuiltinOpencodeModels` 包裹、调
`opencode.BuiltinModelRows()`；kilo：`Gateway.modelList` 返回 `builtinModels`），**不再经节点池请求上游**。
`modelCache` 仍是每实例一份的进程内存缓存。

合并服务端（`mergedHandler`）：
- `GET /v1/models`：用 `cache.rows` 取 opencode、kilo 两路**内置目录**（opencode：`internal/opencode/models.go`；
  kilo：`internal/kilo/models.go`）。合并时**不加任何渠道前缀**；同一个 id 若两个渠道都有，只保留一条并归 opencode
  （避免合并列表里同一模型出现两次）。
- `POST /v1/chat/completions`：按模型归属路由（`chatChannel`）——先看是否在 opencode 目录（在 → opencode），
  否则看是否在 kilo 目录（在 → kilo），都不在 → opencode；与列表去重一致（撞 id 归 opencode）。模型 id
  **原样转发**，不改写、不加/去前缀。
- 其它路径（`/v1/responses`、`/v1/messages` 等）转发给 opencode handler。
- `/healthz` 返回 `{status, channels:[opencode,kilo]}`。

单渠道实例（sidecar / magpie）：`withPluginModels` 给该实例加 `GET /magpie/models`，用 `fetchRows` 取该渠道
内置 `/v1/models`（各渠道自己的 `models.go`）再 `catalog.TableRows` 转 magpie 形状。模型 id 原样不加前缀、不改斜杠。

## 7. 配置字段（`internal/config/config.go`）

| 字段 | 说明 |
| --- | --- |
| `listen` | 监听地址 |
| `server_keys` | 客户端 Key（多个） |
| `subscriptions` | Clash 订阅地址/本地路径（可多个） |
| `strategy` | `fill-first` / `round-robin` |
| `retry` | 单请求最多尝试节点数 |
| `health_interval_sec` / `refresh_interval_sec` | 健康检查 / 订阅刷新间隔，0 关闭 |
| `connect_timeout_ms` | 建连超时 |
| `upstream_anonymous` | 可选，覆盖 opencode 匿名上游（默认 `https://opencode.ai/inference`，测试/镜像用） |
| `upstream_kilo` | 可选，覆盖 kilo 上游（默认 `https://ai-gateway.kilo.ai/api/v1`） |
| `log_level` | `info` / `debug` |
| `channels` | 可选，限制服务端挂载的渠道（`["opencode"]` / `["kilo"]` / 两者）；空或省略 = 全部。sidecar 也用它设单渠道 |

`upstream_*` 不是环境变量，只是可选的上游覆盖，平时不用写（默认值内置）。`Load` 用
`DisallowUnknownFields`，写错字段会报错。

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

约定：Go 代码 `gofmt`；错误对外统一 OpenAI 风格；日志用 slog（服务端）/ log（sidecar）。

## 11. 上游参考

- `https://github.com/zhuweiyou/kilo2api`（kilo 上游请求/整形/SSE 的原始实现）
- `thirdparty/opencode2api`（opencode 网关）
- magpie 多 provider 约定：一个包多个以 `Plugin` 结尾的具名导出 = 多个供应商。

## 12. 模型目录（内置数据 / 如何更新）

opencode 与 kilo 的模型目录都是**写死的结构化 Go 数据**，运行期完全不请求上游（修掉了“实时拉不到就空列表 /
magpie 报 couldn’t get its vendor’s list”的问题）。没有 JSON、没有 fetch 程序、没有 `//go:embed`。

| 文件 | 渠道 | 内置数据 | 输出 |
| --- | --- | --- | --- |
| `internal/kilo/models.go` | kilo | `var builtinModels = []ModelInfo{...}`（真实上游 id、ContextLength、模态、参数、`free: true`） | `kilo.Gateway.Models()` → `/v1/models` 行 |
| `internal/opencode/models.go` | opencode | `var builtinModels = []builtinModel{...}` | `opencode.BuiltinModelRows()` → `/v1/models` 行 |

**如何更新（上游目录变化时）**：

1. 取数据：
   - kilo：经节点池 `GET {upstream_kilo}/models`（匿名头 `Authorization: Bearer anonymous` + `x-kilocode-*`），
     得到原始 JSON，挑出免费模型。
   - opencode：真实**可用**集看上游 `/v1/models`（约 10 个）；每个模型的上下文/多模态等元数据看
     `https://models.opencode.ai/api.json`（对应模型的 `limit.context` / `limit.input` / `limit.output` /
     `modalities` / `reasoning` 等）。注意 api.json 里免费项很多（opencode provider 约 57 个），但多数不可
     匿名路由，**只收上游 `/v1/models` 实际返回的那批**，否则会 410。
2. 把新的免费模型按 `ModelInfo`（kilo）/ `builtinModel`（opencode）的字段逐个补进对应 slice；
   id **原样保留**（含 `/`，如 `kilo-auto/free`、`meta/muse-ember-1.1:free`），不替换斜杠、不加前缀。
3. `make build` 重新编译（数据在源码里，编译即生效）。


