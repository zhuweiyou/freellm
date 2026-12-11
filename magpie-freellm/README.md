# magpie-freellm

把 **Clash 订阅**作为 magpie 的供应商账号使用。**一个包，两个渠道**：

| 供应商 id | 名称 | 上游 |
| --- | --- | --- |
| `freellm-opencode` | FreeLLM OpenCode | opencode.ai（经 opencode2api） |
| `freellm-kilo` | FreeLLM Kilo | Kilo AI Gateway（匿名免费层） |

一个订阅地址 = 一个 magpie 账号。两个渠道各自一张供应商卡，互不影响，模型目录在 magpie 里合并展示——所以添加账号时**不需要先选渠道**，直接把两个供应商都装上即可。

## 安装

```bash
go install ./cmd/magpie-freellm-sidecar
magpie plugin add ./magpie-freellm
```

装好后在 magpie 供应商列表里会看到两张卡：`FreeLLM OpenCode` 和 `FreeLLM Kilo`；分别登录（填订阅）即可。

## 使用

- 在某个供应商卡下添加账号，填写 Clash 订阅：支持 `http(s)://` 或本地 yml 路径
- 添加账号时下一步选择网关策略：填充优先（默认）或轮询
- 每个订阅是独立账号、独立节点池与独立渠道实例，账号之间由 magpie 负责路由和故障切换
- 两个渠道可以用**同一个订阅**：它们在同一 sidecar 里是互相隔离的两个实例
- 关闭供应商或插件时 sidecar 会停止，不会在后台继续健康检查
- 默认 fill-first；远程订阅每 30 分钟刷新一次，健康检查每 10 分钟一次
- 不限并发、不限用量
- 账号卡片显示节点总数、健康节点数、冷却和未知节点数；探测中也会显示当前健康数，并带“正在探测”标记
- 模型的上下文大小、文本/图片等输入能力、思考强度来自**内置模型表**（经该订阅实例的 `/v1/models` 提供）
- `freellm-kilo` 的模型 id **原样保留上游命名**（含 `/`，如 `kilo-auto/free`），magpie 侧照常选择即可

## 说明

- 同一个订阅可以同时加到两个渠道，互不影响
- 插件实现细节见 [`../AGENTS.md`](../AGENTS.md)
