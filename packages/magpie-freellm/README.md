# magpie-freellm

把**订阅**（Clash YAML、Surge、Quantumult X、sing-box JSON、ssd://、base64 或明文 URI 列表、纯文本）变成 [magpie](https://usemagpie.ai) 的免费模型供应商，支持两个渠道：

- **FreeLLM OpenCode** — opencode.ai 免费通道
- **FreeLLM Kilo** — Kilo AI Gateway 匿名免费通道

## 安装

```bash
magpie plugin add magpie-freellm
```

安装时 npm 会根据当前平台自动选择对应的 `@zhuweiyou/freellm-*` 二进制包
（Windows / Linux / macOS × x64 / arm64），**不需要 Go 工具链，也不需要本地编译**。

## 使用

1. 在 magpie 中打开 **供应商 → 添加供应商 → 来自插件**
2. 选择 **FreeLLM OpenCode** 或 **FreeLLM Kilo**
3. 填写订阅地址（Clash YAML、Surge、Quantumult X、sing-box JSON、ssd://、base64 或明文 URI 列表（如 vless、vmess、trojan、ss、hysteria2 等）或纯文本；支持 `http(s)://`、`file://` 或本地路径）
4. 选择网关策略：填充优先（`fill-first`，默认）或轮询（`round-robin`）
5. 选择主动探测间隔：10 分钟 / 30 分钟（建议）/ 1 小时 / 关闭（仅 TLS 探测）

每个订阅 = 一个独立账号，账号之间由 magpie 负责路由和切换；同一个订阅可以同时加到两个渠道，
两个渠道的模型会在 magpie 里合并展示。

## 说明

插件会启动一个本地 `freellm` 控制进程，为每个订阅创建独立的网关实例（自己的节点池、健康检查、
订阅刷新和选路）。模型目录由 Go 侧内置，运行期不请求上游模型列表。
主动探测间隔按账号保存：主动探测会向真实上游发一次最小推理请求，只有 2xx 才算健康；关闭或设为 0 时只做 TLS 探测。

## 链接

- 项目主页：<https://github.com/zhuweiyou/freellm>
- 问题反馈：<https://github.com/zhuweiyou/freellm/issues>
- License: MIT
