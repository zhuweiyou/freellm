# AGENTS.md — freellm 代码结构与实现说明

> 本文件面向开发者/智能体，说明**代码怎么写**。用户怎么用见 `README.md`。

## 1. 这是什么

`freellm` 是一个多渠道路由网关：把一个或多个**订阅**（Clash YAML、Surge、Quantumult X、sing-box JSON、ssd://、base64 或明文 URI 列表、纯文本）解析成节点池，做健康检查与选路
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
  freellm/                    # 唯一 composition root：main.go 做 flag 分发 + 共享日志 + 共用组装；server.go / magpiesidecar.go 各管一种模式
internal/
  config/                     # 配置加载/归一化（Channel 常量是 model 的别名）
  model/                      # 纯 DTO/接口：Dialer、NodeInfo、ProbeTarget、ModelInfo、Strategy/Channel 常量
  httpx/                      # 纯 HTTP 小工具：WriteJSON/WriteError/BearerToken
  catalog/                    # 纯转换：ModelInfo → OpenAI /v1/models 行 / magpie 模型表
  transport/                  # 节点池 HTTP transport：NodePool 窄接口 + 换节点重试
  proxyparse/                 # 订阅正文 → model.Dialer：按格式分子包，外层 registry 调度
    clash/ uri/ surge/ quanx/ singbox/ ssd/  #  各格式解析器（统一 Parse(text) 签名）
    entry/                    #   轻协议出口（http/https/socks5/socks5h）与拨号
    clashnode/                #   Clash.Meta map → mihomoNode（mihomo 内核拨号）
    plain/                    #   纯文本 IP:PORT、轻协议 URI、base64 兜底
    parseutil/                #   共享小工具（CSV/端口/base64/hash 等）
  proxypool/                  # 节点池：装载订阅、健康检查/冷却/刷新/选路/统计
  opencode/                   # opencode 渠道：opencode2api 封装 + 内置模型表（models.go）
  kilo/                       # kilo 渠道：请求整形/SSE + 内置模型表（models.go）
  gateway/                    # 对外 HTTP：chi 路由、中间件、鉴权、模型合并、health
  sidecar/                    # magpie 控制 API（chi）+ 实例管理，GatewayFactory 由 main 注入
  randid/                     # 随机 hex / UUID（UUID 使用 google/uuid）
  archcheck/                  # 模块依赖守卫测试
```

**依赖规则**：业务包只能依赖 `config`、`model`、`httpx`、`catalog`、`transport`、`randid`、`proxyparse` 这些共享/纯工具包；
业务包之间禁止互相 import（业务包内部的子包算同域，可在域内互相 import）。
`cmd/freellm/main.go` 负责 flag 分发、共享日志与两种模式共用的组装（pool + 渠道 + gateway），`server.go` / `magpiesidecar.go` 各管一个 HTTP server 生命周期。

**模块协作方式**：接口由消费方在本包定义，不集中放共享 interface 包。例如 `gateway.Channel` 由 `gateway` 定义，
`opencode.Gateway` / `kilo.Gateway` 结构化实现；`transport.NodePool` 由 `transport` 定义，`proxypool.Pool`
结构化实现；`sidecar.Factory` 由 `sidecar` 定义，`cmd/freellm` 实现。具体实现通过 main 注入。

### 订阅解析（`internal/proxyparse`）

共享纯工具包（只依赖 `model` 与自身子包），把订阅正文转成 `model.Dialer`。外层 `subscription.go`
先处理整段 base64，再按 `subscriptionParsers` 固定顺序尝试（结构化文档在前、分享链接在后、纯文本兜底）：

| 子包 | 格式 | 说明 |
| --- | --- | --- |
| `clash` | Clash YAML `proxies:` | 交 mihomo `ParseProxy`；`dialer-proxy` 节点跳过 |
| `ssd` | `ssd://base64(json)` | ss 节点；支持 obfs、v2ray-plugin |
| `surge` | Surge `[Proxy]`（.conf 或裸行） | 只取 `[Proxy]` 段；忽略其它 section |
| `quanx` | Quantumult X `[server_local]`/`[server_remote]`/`[server]` | 只解析内联节点行 |
| `singbox` | sing-box JSON `outbounds`（对象或数组） | `selector`/`urltest`/`direct` 等内部类型静默跳过 |
| `uri` | base64 或明文 URI 列表 | http/https/socks5/socks5h 走 `entry`；其余交 mihomo `ConvertsV2Ray`；ss legacy 带 padding/含 `/` 先归一 |
| `plain` | 纯文本 `IP:PORT[:USER:PASS]`、轻协议 URI、base64 | 输出 `entry.Entry` |

- `entry`：轻协议出口（http/https/socks5/socks5h）与拨号；`clashnode`：Clash.Meta map → `mihomoNode`
  （统一补 vmess `alterId`/`cipher`，失败即 skipped）；`parseutil`：共享小工具。
- 每个格式子包统一 `Parse(text string) (nodes []model.Dialer, skipped int, ok bool)`，单测放在各自子包；
  外层只保留 registry 调度测试。
- 支持的协议：`entry` 覆盖 http/https/socks5/socks5h；mihomo 路径覆盖 ss、ssr、vmess、vless、trojan、
  hysteria、hysteria2（含 `hy2`、`+realm`）、tuic、snell、anytls、mieru；Surge 的 ssh、ss+shadow-tls 插件、
  sing-box 的 http+TLS（映射成 `https` Entry）也已支持；Surge/QuanX/sing-box 的 http/socks5 也支持。
- 明确跳过：Surge 的 `wireguard`/`masque`/`trust-tunnel`，以及带 `underlying-proxy`（链式中转）的节点；
  QuanX `server_remote` 远程引用不递归拉取；sing-box `endpoints`（wireguard/masque）与未知 transport；
  Clash `proxy-providers`；Loon/Surfboard/Shadowrocket 配置不识别。
- 本地订阅：`file://` 或本地路径由 `proxypool/load.go` 读取后交给 `ParseSubscription`。

## 3. 运行模型（服务端 vs sidecar）

- **服务端**（`cmd/freellm`，默认模式）：`config.Channels` 为空 ⇒ 挂**所有渠道**（opencode + kilo）。`server.go` 调
  `main.go` 的 `assemble(ctx, cfg, true)` 拿到 `proxypool.Pool`、渠道、`gateway.Gateway`，再套 `http.Server`。
- **sidecar 模式**（`cmd/freellm -magpie-sidecar`）：`magpiesidecar.go` 实现 `sidecar.Factory`，每个 `(channel, subscription)`
  创建一个独立网关实例（自己的 pool、渠道、gateway 和 http.Server）；`internal/sidecar` 只负责控制 API 和
  实例生命周期，不知道具体渠道类型。

`channels` 配置项可限制服务端挂载的渠道（空/省略 = 全部）；magpie sidecar 仍用同一字段把实例限定到单渠道。

**健康检查按渠道选目标**（`cmd/freellm/main.go` 的 `probeTargets` 组装）：节点探测只探**已启用渠道**的上游——opencode 使用
`cfg.UpstreamOpencode` 的 host，kilo 使用 `cfg.UpstreamKilo` 的 host（仍先做 `1.1.1.1:443` 验隧道），
通过 `pool.SetProbeTargets` 注入 `[]model.ProbeTarget`，并通过 `pool.SetActiveProbeInterval(cfg.ActiveProbeInterval)`
设置主动探测间隔。`active_probe_interval` 默认 `30m`；`"0s"` 时 `probeTargets` 不挂 `Active`，只做 TLS 探测。
opencode 目标还带**主动探测**（`ProbeTarget.Active`，见
`internal/opencode/probe.go`）：TLS 通过后经该节点向匿名上游发一次最小 chat completion（模型固定 `big-pickle`，
请求由子模块导出的 `ocproxy.AnonymousProbeRequest` 构造，与真实匿名流量同形；传输用同款 Bun 指纹传输
`ocproxy.NewBunRoundTripper`，经 `ProbeTarget.Transport` 注入——普通 `http.Transport` 会被匿名免费层按客户端指纹
判成非官方客户端直接回 429），只有上游 2xx 才算健康，
429/5xx/传输失败都会把节点标成不健康并冷却。kilo 目标也带主动探测（`kilo.NewActiveProbe`，见
`internal/kilo/probe.go`）：经节点向 `{upstream_kilo}/chat/completions` 发一次最小匿名 `kilo-auto/free`
chat completion（与真实流量同款的匿名头与 body 整形），kilo 不校验 TLS 指纹，传输用普通 HTTP，不需要 Bun。

**健康状态按渠道隔离**：`ProbeTarget.Channel` 标明目标所属渠道；`Pool` 的 states/cooling 以
`(channel, nodeKey)` 为键，fill-first 的 current 与 round-robin 的 next 也按渠道分开。`probeNode` 先做
`1.1.1.1:443` 隧道检查（失败则所有渠道都判失败），再对每个目标独立探测；某个渠道的主动探测失败只影响该渠道的
健康与冷却。`nodeState.lastActive` 记录每个 `(channel, node)` 上次主动探测完成时间，`intervalDue` 判断是否到期；
未到期时健康节点只做 TLS 复检、不覆盖既有健康判定，启用主动探测的渠道里不健康节点也会直接等到下一次到期再重试
（避免每轮 tick 空转 TLS）。`transport.NodePool` 的 `Take(ctx, channel)` / `Report(node, channel, status)` 显式带渠道
（`opencode.NewClients` 固定 `opencode`，kilo 的 HTTP client 固定 `kilo`）。订阅刷新时任一启用渠道的新池健康数
为 0 就保留旧池；刷新只探测新增节点，同一节点按 `Dialer.Key()` 复用旧 `nodeState`（保留 `healthy` / `lastCheck` /
`lastActive` / 冷却），因此刷新不会重置已有节点的探测计时。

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
- **请求整形**（`shaping.go: buildPayload/cleanMessages`）：`messages[].reasoning_content → reasoning`、
  补 `stream_options.include_usage`、删 `api_key/apiKey/metadata`、工具调用 `arguments` 对象转字符串。
- **响应**：流式逐帧把 `reasoning` 镜像成 `reasoning_content`（`sseMirror`）；非流式把上游 SSE 聚合成
  一个 `chat.completion`（`sseCollector`）或给 JSON 补 `reasoning_content`（`decorateJSON`）。
- **错误**：上游非 2xx 翻成 OpenAI 风格错误体（`upstreamErrorBody`）。
- **模型目录来源（内置结构化数据，不实时拉取）**：kilo 的免费模型表写死在 `internal/kilo/models.go`
  的 `var builtinModels = []model.ModelInfo{...}`（真实上游 id、上下文、模态、参数等结构化字段）。运行期不请求
  上游，`Gateway.Models()` 直接返回它；`GET /v1/models` 只输出 `free=true` 的条目。
- **模型 id 原样使用**：上游 id 含 `/`（如 `kilo-auto/free`、`meta/muse-ember-1.1:free`）就**原样暴露、原样转发**，
  不替换斜杠、不加/去前缀。
- **路由判据**：服务端始终使用 `channel/` 前缀（如 `kilo/kilo-auto/free`），按前缀选渠道并去掉前缀后转发；sidecar 单实例保持原 id，magpie 插件里不加前缀。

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
  `/freellm/health` 保留聚合 `nodes{total,healthy,cooling,unknown}`（healthy=对所有启用渠道都健康、cooling/unknown=任一渠道），并新增 `channels: {"opencode": {...}, "kilo": {...}}` 的每渠道统计；
- `GET /v1/models`：按渠道顺序合并 `channel.Models()`；**服务端始终加 `channel/` 前缀**（`opencode/<id>`、`kilo/<id>`，单渠道也一样），同 id 保留一条（opencode 优先）；
- `POST /v1/chat/completions`：按模型归属或 `channel/` 前缀路由到对应 channel 的 `Handler()`；转发前去掉前缀，让上游收到原始模型 id；未知 → 第一个渠道（opencode）；
- 其它路径（`/v1/responses`、`/v1/messages` 等）由 chi 的 `/*` fallback 处理：请求体带 `model` 时按 `channel/` 前缀路由并去掉前缀；否则转给第一个渠道。
- **业务 handler 内部不判断路径/HTTP method/权限**；这些由 chi 路由和中间件负责。

## 7. 配置字段（`internal/config/config.go`，TOML 格式）

配置文件使用 TOML（示例见 `config.example.toml`），字段名与下表一致；`Load` 会拒绝未知字段。

| 字段 | 说明 |
| --- | --- |
| `listen` | 监听地址 |
| `server_keys` | 客户端 Key（多个） |
| `subscriptions` | 订阅地址/本地路径（可多个）：Clash YAML、Surge、Quantumult X、sing-box JSON、ssd://、base64 或明文 URI 列表、纯文本 |
| `strategy` | `fill-first` / `round-robin` |
| `retry` | 单请求最多尝试节点数 |
| `health_check_interval` | 健康检查（隧道 + 上游 TLS）间隔，Go duration 字符串（如 `"30s"` / `"30m"`），默认 `"30m"`；`"0s"` 关闭定时健康检查 |
| `active_probe_interval` | 主动探测（2xx 校验）间隔，Go duration 字符串（如 `"30m"` / `"1h"`），默认 `"30m"`；`"0s"` 关闭主动探测，只做 TLS |
| `subscription_refresh_interval` | 订阅刷新间隔，Go duration 字符串（如 `"30m"`），默认 `"30m"`；`"0s"` 关闭 |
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

## 9. magpie 插件（`packages/magpie-freellm`）

- magpie 把插件包里**每个以 `Plugin` 结尾的具名导出**当作独立 provider。因此 `index.mjs` 导出
  `FreellmOpencodePlugin` 和 `FreellmKiloPlugin`，对应 provider id `freellm-opencode` / `freellm-kilo`。
- `CHANNELS` 表：每个渠道的 `id` / `name` / `sidecar`（传给 Go 的 channel 值）/ `icon`。**不含任何模型数据**。
- 共享一个 `SidecarManager`（按 directory 缓存），一个控制进程承载所有实例。
- `sidecar.mjs`：`ensure(channel, subscription, strategy, activeProbeInterval)` 以 `channel::subscription` 为键，POST
  `/instances {channel, subscription, strategy, active_probe_interval}` 拿到某个 loopback 端口的网关实例；`health/restart/stop`
  同理带 channel。控制端对 `active_probe_interval`（Go duration 字符串）做校验，省略时默认 `30m`；响应带规范化后的
  `active_probe_interval`。控制进程可被新插件 host 通过 `magpie-freellm/magpie-freellm-control.v1.json` 认领。
- 控制端 `GET /models?channel=opencode|kilo` 直接返回该渠道内置的 magpie 模型表，不需要实例或订阅，
  因此模型列表不依赖网络；`provider.models()` 走这个接口。
- `sidecar.mjs` 的二进制定位：优先 `FREELLM_BIN`，其次 npm 平台包
  `@zhuweiyou/freellm-<os>-<arch>/bin/`（`npmBinaryPath()` 用 `createRequire.resolve` 找包），再回退到
  仓库根 `bin/` 和 `PATH`。
- `models.mjs`：只有 `read(control, channel)`，`fetch` 控制端的 `/models?channel=...` 并原样返回 Go 生成的
  magpie 模型表。**没有任何模型名/上下文/形状逻辑**（数据在各渠道 `models.go`，形状转换在 `internal/catalog`）。
- 账号 = 一个订阅（Clash YAML、Surge、Quantumult X、sing-box、ssd://、URI 列表、纯文本）；`auth.methods[0]` 是 keyless 的订阅输入 + 策略选择 + 主动探测间隔选择（`10m` / `30m` 建议 / `1h` / `0s` 关闭），无 channel 选择。主动探测间隔保存在账号 `metadata.active_probe_interval`，旧账号缺省按 `30m`。

## 10. 构建 / 测试

```bash
make build   # bin/freellm（默认服务端；-magpie-sidecar 为插件控制端）
make vet
make test    # go test ./...
make archcheck  # 只跑模块依赖边界守卫（internal/archcheck）
pnpm install
pnpm test    # = pnpm -r test，跑 packages/magpie-freellm 的插件测试
node scripts/build-binaries.mjs            # 交叉编译 6 个 npm 平台包的 freellm 二进制
node scripts/build-binaries.mjs --current  # 只编译当前平台
```

发版只在 GitHub Actions 的 **Release tag** workflow 手动触发，选择 `patch` / `minor` / `major`，不再由 `main` push 自动触发。
workflow 会在打 tag 前自动把 `packages/*/package.json`（主包 + 6 个平台包）的版本号统一改成新版本并提交到 `main`；
随后 `publish-npm.yml` 构建 6 平台二进制并发布全部 7 个 npm 包（详见第 13 节）。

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

## 13. npm 包结构与发布（pnpm workspace）

```
package.json                  # workspace root（private，只放 scripts / packageManager）
pnpm-workspace.yaml           # packages: ["packages/*"]
scripts/build-binaries.mjs    # 6 平台交叉编译（CGO_ENABLED=0）
packages/
  magpie-freellm/                              # 主包：README.md / index.mjs / sidecar.mjs / models.mjs
  freellm-win32-x64/        # 每个平台包只含 bin/freellm[.exe]
  freellm-win32-arm64/
  freellm-linux-x64/
  freellm-linux-arm64/
  freellm-darwin-x64/
  freellm-darwin-arm64/
```

- 平台包的 `package.json` 用 `os` / `cpu` 限定平台（`win32` / `linux` / `darwin` × `x64` / `arm64`），
  并设置 `preferUnplugged: true`；包内只有 `bin/`，不含 JS。
- 主包 `optionalDependencies` 用 `workspace:*` 引用 6 个平台包，`pnpm publish` / `pnpm pack` 时自动替换成
  精确版本。npm 安装时按 `os`/`cpu` 只装匹配的那一个；全部装不上时 `sidecar.mjs` 会报清晰错误，
  `FREELLM_BIN` 可强制指定二进制。
- `sidecar.mjs` 的 `npmBinaryPath()` 用 `createRequire(import.meta.url).resolve('<平台包>/package.json')`
  定位安装后的二进制；开发态回退到 `<repo>/bin` 和 `PATH`。
- 构建：`node scripts/build-binaries.mjs`（全部）、`--current`（当前平台）、`--only linux-x64`（CI matrix 用）。
- 发布：`release-tag.yml` 打 tag 前把 `packages/*/package.json` 全部 bump 到新版本；`publish-npm.yml`
  matrix 构建 6 平台二进制 → 上传 artifact → 下载并按平台放入各包 `bin/` → 先
  `pnpm --filter "@zhuweiyou/freellm-*" publish`，再 `pnpm --filter magpie-freellm publish`；
  同一 job 还会把 6 个平台二进制以 `freellm-<platform>[.exe]`、当前 tag 的 `config.example.toml`
  上传到对应 GitHub Release（`gh release upload --clobber`，重跑覆盖同名 asset，不会重复）。
  需要 `NPM_TOKEN` secret（npm 自动化 token），`--provenance` 需要 `id-token: write`。
