import test from "node:test"
import assert from "node:assert/strict"
import { tmpdir } from "node:os"

import { FreellmOpencodePlugin, FreellmKiloPlugin, _internal } from "../index.mjs"
import { accountName, normalizeChannel, normalizeSubscription } from "../sidecar.mjs"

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
