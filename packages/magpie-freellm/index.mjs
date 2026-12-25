// magpie provider plugin for freellm.
//
// ONE package, TWO providers (channels), matching magpie's multi-provider model:
// magpie treats every named `*Plugin` export as its own provider, so the two
// channels appear side-by-side in the provider list and their model catalogs
// merge naturally at magpie's routing layer — no "pick a channel" prompt needed.
//
//   - FreellmOpencodePlugin → provider id "freellm-opencode"
//       proxies opencode.ai through the opencode2api gateway
//   - FreellmKiloPlugin     → provider id "freellm-kilo"
//       proxies the Kilo AI Gateway (anonymous free tier), see zhuweiyou/kilo2api
//
// Both providers take a subscription (Clash YAML, Surge, Quantumult X,
// sing-box JSON, ssd://, base64 or plain URI list, or plain text) as the
// account credential (a subscription = one account), and
// both are backed by the same
// freellm Go binary: one control process hosts an independent
// freellm gateway instance per (channel, subscription).

import {
  DEFAULT_ACTIVE_PROBE_INTERVAL,
  SidecarManager,
  accountName,
  normalizeActiveProbeInterval,
  normalizeStrategy,
  normalizeSubscription,
} from "./sidecar.mjs"

const OPENCODE_ICON =
  "data:image/svg+xml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHdpZHRoPSI2NCIgaGVpZ2h0PSI2NCI+PHJlY3Qgd2lkdGg9IjY0IiBoZWlnaHQ9IjY0IiByeD0iMTIiIGZpbGw9IiMwZjE3MmEiLz48dGV4dCB4PSIzMiIgeT0iNDMiIGZvbnQtZmFtaWx5PSJBcmlhbCxIZWx2ZXRpY2Esc2Fucy1zZXJpZiIgZm9udC1zaXplPSIzMiIgZm9udC13ZWlnaHQ9IjcwMCIgZmlsbD0iIzIyZDNlZSIgdGV4dC1hbmNob3I9Im1pZGRsZSI+TzwvdGV4dD48L3N2Zz4="
const KILO_ICON =
  "data:image/svg+xml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHdpZHRoPSI2NCIgaGVpZ2h0PSI2NCI+PHJlY3Qgd2lkdGg9IjY0IiBoZWlnaHQ9IjY0IiByeD0iMTIiIGZpbGw9IiMxYzE5MTciLz48dGV4dCB4PSIzMiIgeT0iNDMiIGZvbnQtZmFtaWx5PSJBcmlhbCxIZWx2ZXRpY2Esc2Fucy1zZXJpZiIgZm9udC1zaXplPSIzMiIgZm9udC13ZWlnaHQ9IjcwMCIgZmlsbD0iI2Y1OWUwYiIgdGV4dC1hbmNob3I9Im1pZGRsZSI+SzwvdGV4dD48L3N2Zz4="

// One channel table. `sidecar` is the channel value sent to the Go sidecar;
// `models` is the offline fallback catalog shown before a subscription loads.
const CHANNELS = {
  opencode: {
    id: "freellm-opencode",
    name: "FreeLLM OpenCode",
    sidecar: "opencode",
    icon: OPENCODE_ICON,
  },
  kilo: {
    id: "freellm-kilo",
    name: "FreeLLM Kilo",
    sidecar: "kilo",
    icon: KILO_ICON,
  },
}

// A single SidecarManager per directory is shared by both providers, so the Go
// control process (and its instances) is not duplicated across channels.
// Stored on process (not module scope): magpie may load the plugin module more
// than once in the same host process, and module-level state would then spawn
// one control process per module instance.
const MANAGERS_KEY = Symbol.for("magpie.freellm.managers")
const managers = (process[MANAGERS_KEY] ??= new Map())
function managerFor(directory, log) {
  const key = String(directory ?? "")
  let manager = managers.get(key)
  if (!manager) {
    manager = new SidecarManager({ directory, log })
    managers.set(key, manager)
  }
  return manager
}

function subscriptionOf(auth) {
  if (!auth || typeof auth !== "object") return ""
  return String(auth.key || auth.metadata?.subscription || "").trim()
}

function strategyOf(auth) {
  return normalizeStrategy(auth?.metadata?.strategy)
}

function activeProbeIntervalOf(auth) {
  const metadata = auth?.metadata
  if (!metadata || !Object.prototype.hasOwnProperty.call(metadata, "active_probe_interval")) {
    return DEFAULT_ACTIVE_PROBE_INTERVAL
  }
  return normalizeActiveProbeInterval(metadata.active_probe_interval) ?? DEFAULT_ACTIVE_PROBE_INTERVAL
}

function makePlugin(CHANNEL) {
  return async function freellmPlugin({ client: magpie, directory } = {}) {
    const log = (message, level = "info") => {
      try {
        magpie?.app?.log?.({ body: { service: CHANNEL.id, level, message } })
      } catch {}
    }
    const sidecars = managerFor(directory, log)
    sidecars.watchProvider(CHANNEL.id, CHANNEL.sidecar)

    const fallback = (provider) => {
      const fell = { ...provider.models }
      fell[Symbol.for("magpie.fellBack")] = true
      return fell
    }

    return {
      config: async (cfg) => {
        cfg.provider ??= {}
        const provider = (cfg.provider[CHANNEL.id] ??= {})
        provider.name ??= CHANNEL.name
        provider.npm ??= "@ai-sdk/openai-compatible"
        // Models are owned by Go; the plugin fetches the channel's built-in
        // table from the sidecar control process. Before an account is signed
        // in, the card shows an empty list.
        provider.models ??= {}
      },

      provider: {
        id: CHANNEL.id,
        async models(provider, { auth } = {}) {
          const subscription = subscriptionOf(auth)
          if (!subscription) return provider.models
          try {
            const table = await sidecars.models(CHANNEL.sidecar)
            if (!table) return fallback(provider)
            return table
          } catch {
            return fallback(provider)
          }
        },
      },

      auth: {
        provider: CHANNEL.id,
        icon: CHANNEL.icon,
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
                message: "订阅地址（Clash、Surge、Quantumult X、sing-box、URI 列表、纯文本）或本地文件路径",
                placeholder: "支持 http(s)://、file:// 或本地路径",
                validate: (value) => (String(value ?? "").trim() ? undefined : "请输入订阅地址或本地文件路径"),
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
              {
                type: "select",
                key: "active_probe_interval",
                message: "主动探测间隔（2xx 探测会消耗额度）",
                options: [
                  { label: "10 分钟（较耗额度）", value: "10m" },
                  { label: "30 分钟（建议）", value: "30m" },
                  { label: "1 小时", value: "1h" },
                  { label: "关闭（仅 TLS 探测）", value: "0s" },
                ],
              },
            ],
            async authorize(inputs) {
              const subscription = normalizeSubscription(inputs?.subscription)
              if (!subscription) {
                return { type: "failed", error: "请输入有效的订阅地址" }
              }
              const strategy = normalizeStrategy(inputs?.strategy)
              const activeProbeInterval = normalizeActiveProbeInterval(inputs?.active_probe_interval ?? "30m")
              if (!activeProbeInterval) {
                return { type: "failed", error: "主动探测间隔格式不正确" }
              }
              return {
                type: "success",
                key: subscription,
                accountId: accountName(subscription),
                // magpie keeps metadata.email for API-key accounts; accountId
                // itself is not persisted for this sign-in type.
                metadata: {
                  subscription,
                  strategy,
                  active_probe_interval: activeProbeInterval,
                  email: accountName(subscription),
                },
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
          const activeProbeInterval = activeProbeIntervalOf(auth)

          const instance = await sidecars.ensure(CHANNEL.sidecar, subscription, strategy, activeProbeInterval)
          return {
            baseURL: `http://127.0.0.1:${instance.port}/v1`,
            apiKey: instance.key,
            async fetch(input, init = {}) {
              // Re-resolve per request: if a sidecar died and was restarted, the
              // loader's old port would be stale.
              const fresh = await sidecars.ensure(CHANNEL.sidecar, subscription, strategy, activeProbeInterval)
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
            const health = await sidecars.health(
              CHANNEL.sidecar,
              subscription,
              strategyOf(auth),
              activeProbeIntervalOf(auth),
            )
            const nodes = health?.nodes ?? {}
            const total = Number(nodes.total ?? 0)
            const healthy = Number(nodes.healthy ?? 0)
            const cooling = Number(nodes.cooling ?? 0)
            const unknown = Number(nodes.unknown ?? 0)
            const probing = total > 0 && unknown > 0
            const out = {
              plan: `${CHANNEL.name} · ${health?.strategy ?? "fill-first"} · ${total} 节点`,
              user: accountName(subscription),
              windows: [
                {
                  name: "节点",
                  display:
                    total === 0
                      ? "订阅加载中…"
                      : `${probing ? "正在探测 · " : ""}健康 ${healthy} / ${total} 个节点 · 冷却 ${cooling} · 未知 ${unknown}`,
                  aside: true,
                },
              ],
            }
            if (!total) out.error = "订阅加载中或没有可用节点"
            return out
          } catch (error) {
            return {
              plan: CHANNEL.name,
              user: accountName(subscription),
              error: String(error?.message ?? error),
              windows: [],
            }
          }
        },
      },
    }
  }
}

// One named export per channel — magpie registers each as its own provider.
export const FreellmOpencodePlugin = makePlugin(CHANNELS.opencode)
export const FreellmKiloPlugin = makePlugin(CHANNELS.kilo)

// Test hooks. Not a function, so magpie does not treat it as a plugin.
export const _internal = {
  CHANNELS,
  subscriptionOf,
  strategyOf,
  activeProbeIntervalOf,
  accountName,
  normalizeSubscription,
  normalizeActiveProbeInterval,
}
