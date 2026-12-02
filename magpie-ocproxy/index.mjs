// magpie provider plugin: one Clash subscription is one magpie account.
//
// This file is intentionally thin. All proxy semantics live in Go:
// cmd/magpie-ocproxy-sidecar reuses internal/app and internal/proxypool, so
// node selection is the same fill-first/round-robin pool, health checks and
// subscription refreshes as a normal ocproxy deployment. Node only:
//   - asks for the subscription URL and strategy when the account is added,
//   - starts/reuses one sidecar process and its subscription instance,
//   - forwards magpie's OpenAI-compatible requests to that instance.
//
// No limit is imposed on concurrency or usage: magpie's own account routing
// handles failover, and the Go pool handles every request it receives.

import * as models from "./models.mjs"
import { SidecarManager, accountName, normalizeSubscription } from "./sidecar.mjs"

const PROVIDER = "ocproxy"

function subscriptionOf(auth) {
  if (!auth || typeof auth !== "object") return ""
  return String(auth.key || auth.metadata?.subscription || "").trim()
}

function strategyOf(auth) {
  const value = String(auth?.metadata?.strategy ?? "").trim().toLowerCase()
  return value === "round-robin" || value === "round_robin" ? "round-robin" : "fill-first"
}

export async function OcproxyPlugin({ client: magpie, directory } = {}) {
  const log = (message, level = "info") => {
    try {
      magpie?.app?.log?.({ body: { service: PROVIDER, level, message } })
    } catch {}
  }
  const sidecars = new SidecarManager({ directory, log })

  return {
    config: async (cfg) => {
      cfg.provider ??= {}
      const provider = (cfg.provider[PROVIDER] ??= {})
      provider.name ??= "ocproxy"
      provider.npm ??= "@ai-sdk/openai-compatible"
      if (!provider.models || Object.keys(provider.models).length === 0) {
        provider.models = models.table(models.KNOWN)
      }
    },

    provider: {
      id: PROVIDER,
      async models(provider, { auth } = {}) {
        const subscription = subscriptionOf(auth)
        if (!subscription) return provider.models
        try {
          const instance = await sidecars.ensure(subscription, strategyOf(auth))
          const ids = await models.read(instance)
          if (!ids) {
            const fell = { ...provider.models }
            fell[Symbol.for("magpie.fellBack")] = true
            return fell
          }
          return models.table(ids)
        } catch {
          const fell = { ...provider.models }
          fell[Symbol.for("magpie.fellBack")] = true
          return fell
        }
      },
    },

    auth: {
      provider: PROVIDER,
      methods: [
        {
          type: "api",
          label: "订阅地址",
          // keyless: magpie must not ask a second API-key field; the one
          // prompt below is the credential for this account.
          keyless: true,
          prompts: [
            {
              type: "text",
              key: "subscription",
              message: "Clash 订阅地址",
              placeholder: "https://example.com/subscription.yaml",
              validate: (value) =>
                normalizeSubscription(value) ? undefined : "请输入 http(s):// 或 file:// 订阅地址",
            },
            {
              type: "select",
              key: "strategy",
              message: "网关策略",
              options: [
                { label: "填充优先（fill-first，默认）", value: "fill-first" },
                { label: "轮询（round-robin）", value: "round-robin" },
              ],
            },
          ],
          async authorize(inputs) {
            const subscription = normalizeSubscription(inputs?.subscription)
            if (!subscription) {
              return { type: "failed", error: "请输入有效的订阅地址" }
            }
            const strategy = strategyOf({ metadata: { strategy: inputs?.strategy } })
            return {
              type: "success",
              key: subscription,
              accountId: accountName(subscription),
              // magpie keeps metadata.email for API-key accounts; accountId
              // itself is not persisted for this sign-in type.
              metadata: { subscription, strategy, email: accountName(subscription) },
            }
          },
        },
      ],

      // API-key accounts never expire.
      async refresh() {
        return {}
      },

      // loader runs once per account. The sidecar starts lazily here (and in
      // provider.models/usage), so adding an account does not wait for the
      // subscription until the account is actually used.
      async loader(getAuth) {
        const auth = await getAuth()
        const subscription = subscriptionOf(auth)
        if (!subscription) return {}
        const strategy = strategyOf(auth)

        const instance = await sidecars.ensure(subscription, strategy)
        return {
          baseURL: `http://127.0.0.1:${instance.port}/v1`,
          apiKey: instance.key,
          async fetch(input, init = {}) {
            // Re-resolve per request: if a sidecar died and was restarted, the
            // loader's old port would be stale.
            const fresh = await sidecars.ensure(subscription, strategy)
            const given = new URL(input instanceof Request ? input.url : String(input))
            const target = new URL(given.pathname + given.search, `http://127.0.0.1:${fresh.port}`)
            const headers = new Headers(init.headers ?? (input instanceof Request ? input.headers : undefined))
            headers.set("authorization", `Bearer ${fresh.key}`)
            headers.delete("x-api-key")
            return fetch(target, { ...init, headers })
          },
        }
      },

      // No quota: report the subscription's node pool instead of invented
      // usage windows. `aside` keeps magpie's routing from treating this as a
      // spend window; the account card still shows the numbers.
      async usage(getAuth) {
        const auth = await getAuth()
        const subscription = subscriptionOf(auth)
        if (!subscription) return { windows: [] }
        try {
          const health = await sidecars.health(subscription, strategyOf(auth))
          const nodes = health?.nodes ?? {}
          const total = Number(nodes.total ?? 0)
          const healthy = Number(nodes.healthy ?? 0)
          const cooling = Number(nodes.cooling ?? 0)
          const unknown = Number(nodes.unknown ?? 0)
          const probing = total > 0 && unknown > 0 && healthy === 0
          const out = {
            plan: `ocproxy · ${health?.strategy ?? "fill-first"} · ${total} 节点`,
            user: accountName(subscription),
            windows: [
              {
                name: "节点",
                display:
                  total === 0
                    ? "订阅加载中…"
                    : probing
                      ? `正在探测节点… · 未知 ${unknown} / ${total}`
                      : `健康 ${healthy} / ${total} 个节点 · 冷却 ${cooling} · 未知 ${unknown}`,
                aside: true,
              },
            ],
          }
          if (!total) out.error = "订阅加载中或没有可用节点"
          return out
        } catch (error) {
          return {
            plan: "ocproxy",
            user: accountName(subscription),
            error: String(error?.message ?? error),
            windows: [],
          }
        }
      },
    },
  }
}

// Test hooks. Not a function, so magpie does not call it as a plugin.
export const _internal = { PROVIDER, subscriptionOf, strategyOf, accountName, normalizeSubscription }
