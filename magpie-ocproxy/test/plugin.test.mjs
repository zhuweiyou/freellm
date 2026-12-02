import test from "node:test"
import assert from "node:assert/strict"
import { tmpdir } from "node:os"

import { OcproxyPlugin, _internal } from "../index.mjs"
import * as models from "../models.mjs"
import { accountName, normalizeSubscription } from "../sidecar.mjs"

test("subscription URLs accept http, https and file only", () => {
  assert.equal(normalizeSubscription("https://example.com/sub.yaml"), "https://example.com/sub.yaml")
  assert.equal(normalizeSubscription("http://example.com/sub.yaml"), "http://example.com/sub.yaml")
  assert.equal(normalizeSubscription("file:///tmp/sub.yaml"), "file:///tmp/sub.yaml")
  assert.equal(normalizeSubscription("ftp://example.com/sub.yaml"), "")
  assert.equal(normalizeSubscription(""), "")
  assert.equal(normalizeSubscription("not a url"), "")
})

test("accounts on the same host but different subscriptions are distinct", () => {
  const a = accountName("https://example.com/a.yaml")
  const b = accountName("https://example.com/b.yaml")
  assert.equal(a.startsWith("example.com·"), true)
  assert.equal(b.startsWith("example.com·"), true)
  assert.notEqual(a, b)
})

test("model table drops ids with a slash", () => {
  const table = models.table([{ id: "beam-free" }, { id: "bad/model" }, { id: "beam-free" }])
  assert.deepEqual(Object.keys(table), ["beam-free"])
  assert.equal(table["beam-free"].api.npm, "@ai-sdk/openai-compatible")
})

test("config hook declares the provider without overwriting an existing one", async () => {
  const plugin = await OcproxyPlugin({ client: {}, directory: tmpdir() })
  const cfg = {}
  await plugin.config(cfg)
  assert.equal(cfg.provider.ocproxy.name, "ocproxy")
  assert.ok(cfg.provider.ocproxy.models["beam-free"])
  assert.equal(plugin.auth.methods[0].keyless, true)
  assert.equal(plugin.auth.methods[0].prompts[0].type, "text")
})

test("subscriptionOf reads the saved key or metadata", () => {
  assert.equal(_internal.subscriptionOf({ type: "api", key: "https://a.example/sub" }), "https://a.example/sub")
  assert.equal(_internal.subscriptionOf({ metadata: { subscription: "https://b.example/sub" } }), "https://b.example/sub")
  assert.equal(_internal.subscriptionOf(null), "")
})
