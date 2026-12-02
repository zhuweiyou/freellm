// The model list magpie shows for one ocproxy subscription.
//
// ocproxy exposes /v1/models with the metadata opencode2api learned from
// models.dev: context window, max input/output, reasoning/tool-call flags and
// input modalities (text, image, audio, video). We keep that metadata instead
// of inventing one shape for every model.

export const KNOWN = [
  {
    id: "deepseek-v4.1-flash-free",
    context: 200000,
    output: 32000,
    modalities: ["text", "image"],
    efforts: ["minimal", "low", "medium", "high", "xhigh", "max"],
    reasoning: true,
    toolcall: true,
  },
  {
    id: "flint-40b-free",
    context: 262144,
    output: 65536,
    modalities: ["text"],
    efforts: ["minimal", "low", "medium", "high", "xhigh", "max"],
    reasoning: true,
    toolcall: true,
  },
  {
    id: "hy4-flash-free",
    context: 1048576,
    output: 65536,
    modalities: ["text", "image"],
    efforts: ["minimal", "low", "medium", "high", "xhigh", "max"],
    reasoning: true,
    toolcall: true,
  },
  {
    id: "iceman-free",
    context: 262144,
    output: 131072,
    modalities: ["text"],
    efforts: ["minimal", "low", "medium", "high", "xhigh", "max"],
    reasoning: true,
    toolcall: true,
  },
  {
    id: "mimo-v2.6-flash-free",
    context: 200000,
    output: 32000,
    modalities: ["text", "image", "audio", "video"],
    efforts: ["minimal", "low", "medium", "high", "xhigh", "max"],
    reasoning: true,
    toolcall: true,
  },
  {
    id: "nemotron-3.5-lightning-free",
    context: 262144,
    output: 262144,
    modalities: ["text"],
    efforts: ["minimal", "low", "medium", "high", "xhigh", "max"],
    reasoning: true,
    toolcall: true,
  },
  {
    id: "nemotron-3.5-super-vl-free",
    context: 1048576,
    output: 131072,
    modalities: ["text", "image"],
    efforts: ["minimal", "low", "medium", "high", "xhigh", "max"],
    reasoning: true,
    toolcall: true,
  },
  {
    id: "seaglass-alpha-free",
    context: 1048576,
    output: 131072,
    modalities: ["text"],
    efforts: ["minimal", "low", "medium", "high", "xhigh", "max"],
    reasoning: true,
    toolcall: true,
  },
]

function finite(value) {
  const number = Number(value)
  return Number.isFinite(number) && number > 0 ? number : 0
}

function modalitiesOf(raw, metadata) {
  if (Array.isArray(raw?.modalities)) return raw.modalities
  if (Array.isArray(raw?.input)) return raw.input
  if (Array.isArray(metadata?.input_modalities)) return metadata.input_modalities
  return ["text"]
}

// modelEntry turns one /v1/models row into the OpenCode/magpie model shape.
export function modelEntry(raw) {
  const id = String(raw?.id ?? "")
  const metadata = raw?.metadata && typeof raw.metadata === "object" ? raw.metadata : {}
  const context =
    finite(raw?.context_window) || finite(raw?.context_length) || finite(raw?.context) || finite(metadata.context_window) || 200000
  const maxInput = finite(raw?.max_input) || finite(raw?.input) || finite(metadata.max_input)
  const output = finite(raw?.max_output) || finite(raw?.output) || finite(metadata.max_output) || 32000
  const modalities = modalitiesOf(raw, metadata)
  const image = modalities.includes("image")
  const audio = modalities.includes("audio")
  const video = modalities.includes("video")
  const pdf = modalities.includes("pdf")
  const attachment = image || audio || video || pdf
  const efforts = Array.isArray(raw?.reasoning_efforts)
    ? raw.reasoning_efforts
    : Array.isArray(raw?.efforts)
      ? raw.efforts
      : []
  const reasoning = Boolean(raw?.reasoning ?? raw?.supports_reasoning ?? metadata.reasoning) || efforts.length > 0
  const toolcall = Boolean(raw?.tool_call ?? metadata.tool_call ?? true)

  return {
    id,
    name: String(raw?.name ?? id),
    api: { id, npm: "@ai-sdk/openai-compatible" },
    status: "active",
    headers: {},
    options: {},
    limit: { context, ...(maxInput ? { input: maxInput } : {}), output },
    // The config hook reads these flat fields; the provider.models hook reads
    // the nested capabilities below. Keep both so static and live lists agree.
    reasoning,
    attachment,
    tool_call: toolcall,
    modalities: { input: modalities, output: ["text"] },
    capabilities: {
      temperature: true,
      reasoning,
      attachment,
      toolcall,
      input: { text: true, image, audio, video, pdf },
      output: { text: true, image: false, audio: false, video: false, pdf: false },
      interleaved: false,
    },
    ...(efforts.length
      ? { variants: Object.fromEntries(efforts.map((effort) => [effort, { reasoningEffort: effort }])) }
      : {}),
    release_date: "",
    free: true,
    rate: 0,
    rateWas: 0,
    cost: { input: 0, output: 0, cache: { read: 0, write: 0 } },
  }
}

export function table(list) {
  const out = {}
  for (const raw of list) {
    const id = String(raw?.id ?? raw ?? "")
    if (!id || id.includes("/") || out[id]) continue
    out[id] = modelEntry(typeof raw === "string" ? { id: raw } : raw)
  }
  return out
}

// read asks a running sidecar which models it serves, metadata included.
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
    const seen = new Set()
    const models = []
    for (const item of data) {
      const id = String(item?.id ?? "")
      if (!id || id.includes("/") || seen.has(id)) continue
      seen.add(id)
      models.push(item)
    }
    return models.length ? models : null
  } catch {
    return null
  }
}
