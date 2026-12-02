// The model list magpie shows for one ocproxy subscription.
//
// ocproxy exposes the same OpenAI-compatible /v1/models as the gateway. The
// static list below is only what to show before an account's sidecar has
// answered, and what to keep when the live read fails.

export const KNOWN = [
  "beam-free",
  "deepseek-v4.1-flash-free",
  "flint-40b-free",
  "hy4-flash-free",
  "iceman-free",
  "mimo-v2.6-flash-free",
  "nemotron-3.5-lightning-free",
  "nemotron-3.5-super-vl-free",
  "seaglass-alpha-free",
]

export function modelEntry(id) {
  return {
    id,
    name: id,
    api: { id, npm: "@ai-sdk/openai-compatible" },
    limit: { context: 200_000, output: 32_000 },
    capabilities: { reasoning: false, toolcall: true, attachment: false },
    free: true,
    cost: { input: 0, output: 0 },
    release_date: "",
  }
}

export function table(list) {
  const out = {}
  for (const raw of list) {
    const id = String(raw?.id ?? raw ?? "")
    if (!id || id.includes("/") || out[id]) continue
    out[id] = modelEntry(id)
  }
  return out
}

// read asks a running sidecar which models it serves.
export async function read(instance, { timeoutMs = 15_000 } = {}) {
  const headers = { accept: "application/json" }
  if (instance?.key) headers.authorization = `Bearer ${instance.key}`
  try {
    const res = await fetch(`http://127.0.0.1:${instance.port}/v1/models`, {
      headers,
      signal: AbortSignal.timeout(timeoutMs),
    })
    if (!res.ok) return null
    const payload = await res.json()
    const data = Array.isArray(payload?.data) ? payload.data : []
    const ids = []
    for (const item of data) {
      const id = String(item?.id ?? "")
      if (!id || id.includes("/") || ids.includes(id)) continue
      ids.push(id)
    }
    return ids.length ? ids : null
  } catch {
    return null
  }
}
