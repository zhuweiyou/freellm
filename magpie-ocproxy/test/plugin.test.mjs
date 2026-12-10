import test from "node:test"
import assert from "node:assert/strict"
import { tmpdir } from "node:os"

import { OcproxyPlugin, _internal } from "../index.mjs"
import * as models from "../models.mjs"
import { accountName, normalizeSubscription } from "../sidecar.mjs"

test("subscription input accepts URLs and local paths", () => {
  assert.equal(normalizeSubscription("https://example.com/sub.yaml"), "https://example.com/sub.yaml")
  assert.equal(normalizeSubscription("http://example.com/sub.yaml"), "http://example.com/sub.yaml")
  assert.equal(normalizeSubscription("file:///tmp/sub.yaml"), "/tmp/sub.yaml")
  assert.equal(normalizeSubscription("C:/work/sub.yaml"), "C:/work/sub.yaml")
  assert.equal(normalizeSubscription("/tmp/sub.yaml"), "/tmp/sub.yaml")
  assert.equal(normalizeSubscription(""), "")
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

test("model metadata carries context, modalities and reasoning efforts", () => {
  const table = models.table([
    {
      id: "meta-model",
      context_window: 1_000_000,
      max_input: 900_000,
      max_output: 128_000,
      metadata: { reasoning: true, tool_call: true, input_modalities: ["text", "image"] },
      reasoning_efforts: ["low", "high", "max"],
    },
  ])
  const model = table["meta-model"]
  assert.equal(model.limit.context, 1_000_000)
  assert.equal(model.limit.input, 900_000)
  assert.equal(model.limit.output, 128_000)
  assert.equal(model.capabilities.input.image, true)
  assert.equal(model.capabilities.reasoning, true)
  assert.deepEqual(Object.keys(model.variants), ["low", "high", "max"])
  assert.equal(model.variants.max.reasoningEffort, "max")
})

test("config hook declares the provider without overwriting an existing one", async () => {
  const plugin = await OcproxyPlugin({ client: {}, directory: tmpdir() })
  const cfg = {}
  await plugin.config(cfg)
  assert.equal(cfg.provider.ocproxy.name, "ocproxy")
  assert.ok(cfg.provider.ocproxy.models["deepseek-v4.1-flash-free"])
  assert.equal(plugin.auth.methods[0].keyless, true)
  assert.equal(plugin.auth.methods[0].prompts[0].type, "text")
  assert.equal(plugin.auth.methods[0].prompts[1].type, "select")
})

test("strategyOf defaults to fill-first and accepts round-robin", () => {
  assert.equal(_internal.strategyOf({
    type: "api",
    metadata: {},
  }), "fill-first")
  assert.equal(_internal.strategyOf({
    type: "api",
    metadata: { strategy: "round-robin" },
  }), "round-robin")
})

test("subscriptionOf reads the saved key or metadata", () => {
  assert.equal(_internal.subscriptionOf({ type: "api", key: "https://a.example/sub" }), "https://a.example/sub")
  assert.equal(_internal.subscriptionOf({ metadata: { subscription: "https://b.example/sub" } }), "https://b.example/sub")
  assert.equal(_internal.subscriptionOf(null), "")
})
