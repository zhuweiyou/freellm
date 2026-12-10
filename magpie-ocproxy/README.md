# magpie-ocproxy

把 **Clash 订阅**作为 magpie 的供应商账号使用。一个订阅地址 = 一个 magpie 账号。

## 安装

```bash
go install ./cmd/magpie-ocproxy-sidecar
magpie plugin add ./magpie-ocproxy
magpie plugin login ocproxy
```

## 使用

- 在 magpie 供应商列表里添加 `ocproxy`，填写 Clash 订阅：支持 `http(s)://` 或本地 yml 路径
- 添加账号时下一步选择网关策略：填充优先（默认）或轮询
- 每个订阅是独立账号、独立节点池，账号之间由 magpie 负责路由和故障切换
- 关闭供应商或插件时 sidecar 会停止，不会在后台继续健康检查
- 默认 fill-first；远程订阅每 30 分钟刷新一次，健康检查每 10 分钟一次
- 不限并发、不限用量
- 账号卡片显示节点总数、健康节点数、冷却和未知节点数；探测中也会显示当前健康数，并带“正在探测”标记
- 模型的上下文大小、文本/图片等输入能力、思考强度都从该订阅实例的 `/v1/models` 读取

## 开发

```bash
cd magpie-ocproxy
npm test
```
