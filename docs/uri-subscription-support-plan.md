# Base64 / URI 订阅兼容支持（已实现）

> 状态：**已实现**（分支 `feat/uri-subscription-support`，基于 main `26f03ca`）；后续在同一分支又补齐了 Surge / Quantumult X / sing-box / ssd，并把 `proxyparse` 移到 `internal/` 顶层拆成子包。
> 触发样例：
> - `https://raw.githubusercontent.com/zhuhaiuk/free-nodes/main/nodes.txt`（base64 的 25 行 URI：11 https、5 socks5、7 vless、1 vmess、1 hysteria2）
> - `https://raw.githubusercontent.com/Pawdroid/Free-servers/main/sub`（base64 的 11 行 `vless://`）
> - 同源 Clash YAML：`https://raw.githubusercontent.com/zhuhaiuk/free-nodes/main/clash_config.yaml`

## 1. 现象与根因

用 freellm 加载这些 URI 订阅时直接失败：

```
freellm: no usable node in subscription (skipped 1 unsupported entries)
```

两个原因，都是**我们程序这边**：

1. **真 bug：base64 判断写错**
   - `internal/proxyparse/plain/plain.go（decodeWholeBase64）`：
     ```go
     if compact == "" || strings.ContainsAny(compact, "://") {
     ```
   - `strings.ContainsAny` 的第二个参数是**字符集合** `{':', '/'}`，不是子串；base64 字母表本身含 `/`（两条样例里都有），于是整段 base64 被误判成「含 :// 的 URL」而**跳过解码**。之后整段被当成一行，所以是 `skipped 1`（正确解码后应是 `skipped 11` / `skipped 25`）。
   - 应改为 `strings.Contains(compact, "://")`。
2. **功能缺口：URI 回退只支持 http/socks5**
   - `internal/proxyparse/plain/plain.go（supported）` 的 `supported` 只有 `http`、`https`、`socks5`、`socks5h`；`vless`/`vmess`/`trojan`/`ss`/`hysteria2` 等 URI 行被直接跳过。
   - 这些协议目前只有 **Clash YAML**（`proxies:`）走 mihomo `adapter.ParseProxy` 才能解析。
   - 而 `base64(每行一条 vless://...)` 是很常见的 v2ray 通用订阅格式，期望兼容。

## 2. 目标

- 修复 `decodeWholeBase64` 的 `ContainsAny` bug（含 `/` 的 base64 能正常解码）。
- 让 `ParseSubscription` 支持 **base64 或明文的 URI 订阅**，至少覆盖：
  `vless://`、`vmess://`、`trojan://`、`ss://`、`hysteria2://` / `hy2://`、`tuic://`、`anytls://`、`hysteria://` 等；
- 现有行为不回退：Clash YAML 优先、sing-box JSON、纯文本 `IP:PORT[:USER:PASS]`、http/https/socks5 URI 照旧；
- 不新增第三方依赖（mihomo 已内置转换器）；
- 加单测 + 用上面两条样例做本地解析验证。

## 3. 现成能力：mihomo 自带 `ConvertsV2Ray`

`github.com/metacubex/mihomo/common/convert`（当前 mihomo v1.19.33 已依赖）：

```go
func ConvertsV2Ray(buf []byte) ([]map[string]any, error)
```

- 内部先 `DecodeBase64(buf)`（解不出就按原文），再按行切 `scheme://`；支持：
  `hysteria`、`hysteria2`/`hy2`(+realm)、`tuic`、`trojan`、`vless`、`vmess`、`ss`、`ssr`、
  `socks`/`socks5`/`socks5h`/`http`/`https`、`anytls`、`mierus`。
- 输出是 Clash 风格的 `map[string]any` 切片，可直接喂 `mh.ParseProxy(map)`（`proxyparse/mihomo.go` 现有 `mihomoNode` 包装）。
- **坑**：它对 `http/socks` URI 的 userinfo 会再 `DecodeBase64` 一次（`user:pass` 明文会被当 base64 解坏）。所以 http/https/socks5 行继续走我们现有的 `parseLine`/`Entry`，不要交给 converter。

## 4. 实现方案

1. **修 bug**
   - `parser.go:87`：`strings.ContainsAny(compact, "://")` → `strings.Contains(compact, "://")`。
   - 加回归单测：含 `/` 与 `+` 的 base64 能被解码（当前会误判）。
2. **新增 `parseV2Ray`（建议放新文件 `internal/proxyparse/uri/uri.go`）**
   - 先逐行分类（`strings.Split` 解码后的正文，或直接对原文按行）：
     - `http://`、`https://`、`socks5://`、`socks5h://`：保留现有 `parseLine` 的 `Entry` 路径（避免上节 userinfo 被二次 base64 解码的坑）；
     - 其它 scheme（vless/vmess/trojan/ss/hysteria/hysteria2/hy2/tuic/anytls/ssr/...）：把这些行重新拼成文本，交给 `convert.ConvertsV2Ray`；
     - 无 scheme 行：保持现有 `ParseContent` 逻辑（纯文本 IP:PORT 等）。
   - `ConvertsV2Ray` 返回的每个 map：
     - 有 `dialer-proxy` 的按 Clash 同样规则跳过并计 `skipped`（如果其输出会带该字段）；
     - `mh.ParseProxy(raw)` 失败 → `skipped++`；
     - 成功包成 `mihomoNode{name, kind, key: clashKey(raw), proxy}`（`name` 取 `raw["name"]`，`kind` 取 `raw["type"]`）。
   - 返回 `([]model.Dialer, skipped int, ok bool)`，与现有 `parseClash` 风格一致。
3. **`ParseSubscription` 调整**（`subscription.go`）
   - 顺序：`parseClash(body)`（Clash YAML，原样）→ 新的 URI 路径（`parseURISubscription`，内部处理 base64/明文 + 上述分流）→ 现有 `ParseContent` 兜底。
   - 注意：如果整段是 base64 的混合 URI 列表，需要先正确解码（修 bug 后可用，或直接用 `convert.DecodeBase64` 辅助），再按行分流；不要把整段直接丢给 `ConvertsV2Ray` 而把 http/socks 行也歪解。
   - skipped 计数保持累计（Clash 路径与 URI 路径一致）。
4. **name / 去重**
   - converter 内部已做 `uniqueName`；`clashKey` 去掉 name 后 hash，可作为稳定 Key（与 YAML 节点一致）。
5. **不动的部分**
   - `ParseContent` 对 sing-box JSON 的结构化解析、`parser_test.go` 的既有断言；
   - 不引入新依赖（`common/convert` 属于已有 mihomo 模块）。

## 5. 边界与风险

- `ConvertsV2Ray` 是 mihomo 内部实现，随内核升级行为可能变（当前锁定 v1.19.33）。
- `https://ip:port?allowInsecure=1#...`：我们的 `Entry{scheme: https}` 会走 TLS+CONNECT；converter 会生成 `type: http, tls: true`。两者都要验证（nodes.txt 里有 11 条 https）。
- `socks5://user:pass@...` 明文 userinfo 交给现有 `Entry` 解析，不走 converter（见 3 的坑）。
- 极简/怪异 URI 行：解析失败只计 skipped，不整体报错。
- 混合行里某条坏掉不影响其它行。
- `ParseSubscription` 已有 `ParseContent` 会返回 `[]Entry` 而非 `[]model.Dialer`，接入时保持返回 `model.Dialer` 接口的现有签名不变。

## 6. 测试与验证

**新增 `internal/proxyparse/uri/uri_test.go`（内联样例，不含真实订阅/真实凭据）：**

- base64 含 `/` 的回归：构造 base64 中必有 `/` 的输入 → 正常解码出节点，不再 `skipped 1`。
- base64 包装的多行 `vless://`（含 `security=reality&pbk=...&sni=...&fp=chrome&flow=xtls-rprx-vision#name`）→ `ParseSubscription` 产出 1 个 `Kind()=="vless"` 节点，Label 含 name。
- `vmess://<base64 json>`、`trojan://password@host:port?sni=...`、`hysteria2://password@host:port?sni=...`、`ss://...` 各 1 条 → 节点 Kind 正确。
- 混合：明文 `http://user:pass@host:port`、`socks5://user:pass@host:port` + base64 的 `vless://...` 同订阅 → http/socks 的账号密码不被二次解码，且 vless 被解析。
- 明文（未 base64）URI 列表也能解析。
- 原有 Clash YAML / sing-box JSON / 纯文本测试全部保持通过。

**手动样例验证（不提交订阅文件）：**

```bash
# 1) ZhuhaiUK nodes.txt（base64 25 行）
go test ./internal/proxyparse/... -run TestTmpNodesTxt -v
# 期望：解析出 25 个节点（至少 7 vless、1 vmess、1 hysteria2、16 http/https/socks5），skipped 0
# 2) Pawdroid sub（base64 11 行 vless）
# 期望：11 个 vless 节点，skipped 0
```

**回归命令：**

```bash
gofmt -l cmd internal
go vet ./...
go test ./...
go test -race ./internal/proxypool/...
go test ./internal/archcheck
```

注意：这些公开订阅的节点当前在 opencode 免费层基本都是 429（额度耗尽），所以验证只看**解析出节点数与协议**，不要求探测健康。

## 7. 不包含

- 不实现「订阅转换服务」、不引入外部转换库（复用 mihomo `common/convert`）。
- 不改 PR #2 的主动探测逻辑；不改按渠道健康隔离（另一个计划 `docs/per-channel-health-plan.md`）。
- 不保证样例订阅的出口当前可用/健康。
- 不处理 gh 镜像站（`gh.api.99988866.xyz` 等）的 TLS 不可达问题。

## 8. 参考

- `internal/proxyparse/plain/plain.go（decodeWholeBase64）`（`ContainsAny` bug）
- `internal/proxyparse/plain/plain.go（supported）`（`supported` 白名单：只有 http/https/socks5/socks5h）
- `internal/proxyparse/subscription.go`（`ParseSubscription` 入口）
- `internal/proxyparse/clash/clash.go`（`parseClash` / `mihomoNode` / `clashKey`）
- mihomo `common/convert/converter.go`：`ConvertsV2Ray`（支持的 scheme 列表在 switch 里）
- 样例：
  - `https://raw.githubusercontent.com/zhuhaiuk/free-nodes/main/nodes.txt`
  - `https://raw.githubusercontent.com/zhuhaiuk/free-nodes/main/clash_config.yaml`
  - `https://raw.githubusercontent.com/Pawdroid/Free-servers/main/sub`
