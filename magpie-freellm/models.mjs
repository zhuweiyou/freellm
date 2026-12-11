// Thin fetch of the magpie model table from the freellm gateway.
//
// All model data and shaping live in Go: the per-channel built-in tables
// (internal/opencode/models.go, internal/kilo/models.go) plus internal/catalog
// and the /magpie/models endpoint on each sidecar instance. This file only grabs
// the ready-made table; it does not know model names, contexts, modalities or
// capabilities.

export async function read(instance, { timeoutMs = 15_000 } = {}) {
  const headers = { accept: "application/json" }
  if (instance?.key) headers.authorization = `Bearer ${instance.key}`
  try {
    const res = await fetch(`http://127.0.0.1:${instance.port}/magpie/models`, {
      headers,
      signal: AbortSignal.timeout(timeoutMs),
    })
    if (!res.ok) return null
    const payload = await res.json()
    const table = payload?.models
    if (!table || typeof table !== "object") return null
    return Object.keys(table).length ? table : null
  } catch {
    return null
  }
}
