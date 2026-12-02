# magpie-ocproxy

把 **Clash 订阅**作为 magpie 的供应商账号使用。一个订阅地址 = 一个 magpie 账号。

## 安装

```bash
go install ./cmd/magpie-ocproxy-sidecar
magpie plugin add ./magpie-ocproxy
magpie plugin login ocproxy
```

## 使用

- 在 magpie 供应商列表里添加 `ocproxy`，填写一个 Clash 订阅地址即可
- 每个订阅是独立账号、独立节点池，账号之间由 magpie 负责路由和故障切换
- 默认使用 fill-first 选路，不限并发、不限用量
- 账号卡片显示节点总数、健康节点数、冷却节点数和未知节点数
- 模型列表直接读取该订阅实例的 `/v1/models`

## 开发

```bash
cd magpie-ocproxy
npm test
```
