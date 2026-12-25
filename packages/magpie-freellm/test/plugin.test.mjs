import test from "node:test"
import assert from "node:assert/strict"
import { createServer } from "node:http"
import { tmpdir } from "node:os"

import { FreellmOpencodePlugin, FreellmKiloPlugin, _internal } from "../index.mjs"
import * as models from "../models.mjs"
import {
  DEFAULT_ACTIVE_PROBE_INTERVAL,
  accountName,
  normalizeActiveProbeInterval,
  normalizeChannel,
  normalizeSubscription,
  platformPackageName,
} from "../sidecar.mjs"

test("subscription input accepts URLs and local paths", () => {
  assert.equal(normalizeSubscription("https://example.com/sub.yaml"), "https://example.com/sub.yaml")
  assert.equal(normalizeSubscription("http://example.com/sub.yaml"), "http://example.com/sub.yaml")
  assert.equal(normalizeSubscription("file:///tmp/sub.yaml"), "/tmp/sub.yaml")
  assert.equal(normalizeSubscription("C:/work/sub.yaml"), "C:/work/sub.yaml")
  assert.equal(normalizeSubscription("/tmp/sub.yaml"), "/tmp/sub.yaml")
  assert.equal(normalizeSubscription(""), "")
})

test("channel normalization defaults to opencode and accepts kilo", () => {
  assert.equal(normalizeChannel("kilo"), "kilo")
  assert.equal(normalizeChannel("KILO"), "kilo")
  assert.equal(normalizeChannel("opencode"), "opencode")
  assert.equal(normalizeChannel(""), "opencode")
  assert.equal(normalizeChannel(undefined), "opencode")
})

test("accounts on the same host but different subscriptions are distinct", () => {
  const a = accountName("https://example.com/a.yaml")
  const b = accountName("https://example.com/b.yaml")
  assert.equal(a.startsWith("example.com·"), true)
  assert.equal(b.startsWith("example.com·"), true)
  assert.notEqual(a, b)
})

test("each channel plugin declares exactly its own provider", async () => {
  const cases = [
    [FreellmOpencodePlugin, "freellm-opencode", "FreeLLM OpenCode"],
    [FreellmKiloPlugin, "freellm-kilo", "FreeLLM Kilo"],
  ]
  const ids = new Set()
  for (const [factory, id, name] of cases) {
    const plugin = await factory({ client: {}, directory: tmpdir() })
    const cfg = {}
    await plugin.config(cfg)
    const providerIds = Object.keys(cfg.provider)
    assert.equal(providerIds.length, 1)
    assert.equal(providerIds[0], id)
    assert.equal(cfg.provider[id].name, name)
    // Models are owned by Go and fetched per account; the static table is empty.
    assert.deepEqual(cfg.provider[id].models, {})
    assert.equal(plugin.auth.provider, id)
    assert.equal(plugin.provider.id, id)
    assert.equal(plugin.auth.methods[0].keyless, true)
    assert.equal(plugin.auth.methods[0].prompts[0].type, "text")
    assert.equal(plugin.auth.methods[0].prompts[1].type, "select")
    assert.equal(plugin.auth.methods[0].prompts[2].type, "select")
    assert.equal(plugin.auth.methods[0].prompts[2].key, "active_probe_interval")
    assert.deepEqual(
      plugin.auth.methods[0].prompts[2].options.map((option) => option.value),
      ["10m", "30m", "1h", "0s"],
    )
    assert.equal(plugin.auth.methods[0].prompts.length, 3)
    ids.add(plugin.auth.provider)
  }
  assert.equal(ids.size, 2)
})

test("strategyOf defaults to fill-first and accepts round-robin", () => {
  assert.equal(_internal.strategyOf({ type: "api", metadata: {} }), "fill-first")
  assert.equal(_internal.strategyOf({ type: "api", metadata: { strategy: "round-robin" } }), "round-robin")
})

test("subscriptionOf reads the saved key or metadata", () => {
  assert.equal(_internal.subscriptionOf({ type: "api", key: "https://a.example/sub" }), "https://a.example/sub")
  assert.equal(_internal.subscriptionOf({ metadata: { subscription: "https://b.example/sub" } }), "https://b.example/sub")
  assert.equal(_internal.subscriptionOf(null), "")
})

test("normalizeActiveProbeInterval parses durations and treats empty as off", () => {
  assert.equal(normalizeActiveProbeInterval(undefined), "0s")
  assert.equal(normalizeActiveProbeInterval(""), "0s")
  assert.equal(normalizeActiveProbeInterval("0"), "0s")
  assert.equal(normalizeActiveProbeInterval("30m"), "30m")
  assert.equal(normalizeActiveProbeInterval("1h"), "1h")
  assert.equal(normalizeActiveProbeInterval("1h30m"), "90m")
  assert.equal(normalizeActiveProbeInterval("90s"), "90s")
  assert.equal(normalizeActiveProbeInterval("nope"), null)
  assert.equal(normalizeActiveProbeInterval("-1m"), null)
})

test("activeProbeIntervalOf defaults old accounts to 30m", () => {
  assert.equal(_internal.activeProbeIntervalOf({ metadata: {} }), DEFAULT_ACTIVE_PROBE_INTERVAL)
  assert.equal(_internal.activeProbeIntervalOf({ metadata: { active_probe_interval: null } }), DEFAULT_ACTIVE_PROBE_INTERVAL)
  assert.equal(_internal.activeProbeIntervalOf({ metadata: { active_probe_interval: "1h" } }), "1h")
  assert.equal(_internal.activeProbeIntervalOf({ metadata: { active_probe_interval: "" } }), "0s")
})

test("active probe interval presets map to metadata", async () => {
  const plugin = await FreellmOpencodePlugin({ client: {}, directory: tmpdir() })
  const method = plugin.auth.methods[0]
  const authorize = (inputs) =>
    method.authorize({ subscription: "https://example.com/sub.yaml", strategy: "fill-first", ...inputs })

  for (const [choice, want] of [
    ["10m", "10m"],
    ["30m", "30m"],
    ["1h", "1h"],
    ["0s", "0s"],
    [undefined, "30m"],
  ]) {
    const result = await authorize({ active_probe_interval: choice })
    assert.equal(result.type, "success")
    assert.equal(result.metadata.active_probe_interval, want)
  }
})

test("platform package names follow the os-arch convention", () => {
  assert.equal(platformPackageName("win32", "x64"), "@zhuweiyou/freellm-win32-x64")
  assert.equal(platformPackageName("win32", "arm64"), "@zhuweiyou/freellm-win32-arm64")
  assert.equal(platformPackageName("linux", "x64"), "@zhuweiyou/freellm-linux-x64")
  assert.equal(platformPackageName("linux", "arm64"), "@zhuweiyou/freellm-linux-arm64")
  assert.equal(platformPackageName("darwin", "x64"), "@zhuweiyou/freellm-darwin-x64")
  assert.equal(platformPackageName("darwin", "arm64"), "@zhuweiyou/freellm-darwin-arm64")
  assert.equal(platformPackageName("freebsd", "x64"), null)
})

test("model table read uses the control endpoint without an instance", async () => {
  const server = createServer((req, res) => {
    if (req.url === "/models?channel=opencode" && req.headers["x-magpie-key"] === "control-key") {
      res.setHeader("content-type", "application/json")
      res.end(JSON.stringify({ models: { "big-pickle": { id: "big-pickle" } } }))
      return
    }
    res.statusCode = 404
    res.end()
  })
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve))
  const { port } = server.address()
  try {
    const table = await models.read({ port, key: "control-key" }, "opencode")
    assert.deepEqual(Object.keys(table), ["big-pickle"])
    assert.equal(await models.read({ port, key: "wrong-key" }, "opencode"), null)
  } finally {
    await new Promise((resolve) => server.close(resolve))
  }
})
