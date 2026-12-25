// Sidecar lifecycle for the magpie-freellm plugin.
//
// There is exactly one freellm process per magpie plugin host.
// That process hosts one independent freellm gateway instance per subscription
// (its own node pool, fill-first rotation, health loop and refresh loop), so the
// Node side only manages a single control process plus a map of subscriptions.

import { spawn } from "node:child_process"
import { createHash, randomBytes } from "node:crypto"
import { existsSync, readFileSync, statSync, unlinkSync } from "node:fs"
import { mkdir, readFile, rename, rm, writeFile } from "node:fs/promises"
import { createRequire } from "node:module"
import { createServer } from "node:net"
import { basename, dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

import { read as readModels } from "./models.mjs"

export const ROOT = "magpie-freellm"
// Long, namespaced name to avoid collisions with other plugins/files in the
// same directory. Versioned so a future format change can be detected.
const CONTROL_FILE = "magpie-freellm-control.v1.json"
const here = dirname(fileURLToPath(import.meta.url))
const require = createRequire(import.meta.url)

export function normalizeSubscription(value) {
  const raw = String(value ?? "").trim()
  if (!raw) return ""
  // file:// URLs are converted to a local path; everything else is passed
  // through. The Go side owns subscription parsing and reports its own error.
  if (raw.startsWith("file://")) {
    try {
      let path = decodeURIComponent(new URL(raw).pathname)
      if (process.platform === "win32" && /^\/[A-Za-z]:\//.test(path)) path = path.slice(1)
      return path || raw
    } catch {
      return raw
    }
  }
  return raw
}

export function normalizeStrategy(value) {
  const strategy = String(value ?? "").trim().toLowerCase()
  return strategy === "round-robin" ? "round-robin" : "fill-first"
}

export const DEFAULT_ACTIVE_PROBE_INTERVAL = "30m"

const DURATION_UNITS_MS = {
  h: 3600000,
  m: 60000,
  s: 1000,
  ms: 1,
  us: 0.001,
  "µs": 0.001,
  "μs": 0.001,
  ns: 0.000001,
}

// normalizeActiveProbeInterval parses Go-style duration strings ("30m", "1h",
// "1h30m") and returns a canonical string. Empty means 0s (active probe off).
// Returns null for invalid input.
export function normalizeActiveProbeInterval(value) {
  const raw = String(value ?? "").trim().toLowerCase()
  if (!raw) return "0s"
  if (raw === "0") return "0s"
  const pattern = /(\d+(?:\.\d+)?)(ns|us|µs|μs|ms|s|m|h)/g
  let totalMs = 0
  let end = 0
  for (const match of raw.matchAll(pattern)) {
    if (match.index !== end) return null
    totalMs += Number(match[1]) * DURATION_UNITS_MS[match[2]]
    end = match.index + match[0].length
  }
  if (end === 0 || end !== raw.length || !Number.isFinite(totalMs) || totalMs < 0) return null
  return formatDurationMs(totalMs)
}

function formatDurationMs(ms) {
  if (ms === 0) return "0s"
  if (Number.isInteger(ms / 3600000)) return `${ms / 3600000}h`
  if (Number.isInteger(ms / 60000)) return `${ms / 60000}m`
  if (Number.isInteger(ms / 1000)) return `${ms / 1000}s`
  return `${Number(ms.toFixed(6))}ms`
}

// normalizeChannel maps a channel to the value the Go sidecar expects; anything
// that is not "kilo" is treated as the default "opencode" channel.
export function normalizeChannel(value) {
  return String(value ?? "").trim().toLowerCase() === "kilo" ? "kilo" : "opencode"
}

function shortHash(value) {
  return createHash("sha256").update(String(value)).digest("hex").slice(0, 6)
}

export function accountName(value) {
  const raw = String(value ?? "").trim()
  let host = "subscription"
  try {
    host = new URL(raw).hostname || "local"
  } catch {
    host = basename(raw) || "local"
  }
  return `${host}·${shortHash(raw)}`
}

// Platform packages follow Node's own naming — process.platform + process.arch
// (win32-x64, darwin-arm64, ...), the same convention esbuild/swc/rollup use.
// The set is the explicit support matrix for the "no prebuilt package" error
// path; unknown platforms fall through to the dev/PATH fallbacks.
const SUPPORTED_PLATFORMS = new Set([
  "win32-x64",
  "win32-arm64",
  "linux-x64",
  "linux-arm64",
  "darwin-x64",
  "darwin-arm64",
])

export function platformPackageName(platform = process.platform, arch = process.arch) {
  const triple = `${platform}-${arch}`
  return SUPPORTED_PLATFORMS.has(triple) ? `@zhuweiyou/freellm-${triple}` : null
}

function binaryName(platform = process.platform) {
  return platform === "win32" ? "freellm.exe" : "freellm"
}

// npmBinaryPath resolves the freellm binary shipped by the optional platform package.
// npm/pnpm install only the package matching os/cpu, so a miss here simply
// means "not installed" and the caller falls back to the dev layout.
export function npmBinaryPath(platform = process.platform, arch = process.arch) {
  const pkg = platformPackageName(platform, arch)
  if (!pkg) return null
  try {
    const manifest = require.resolve(`${pkg}/package.json`)
    return join(dirname(manifest), "bin", binaryName(platform))
  } catch {
    return null
  }
}

export function binaryCandidates({ platform = process.platform, arch = process.arch } = {}) {
  const name = binaryName(platform)
  const candidates = []
  if (process.env.FREELLM_BIN) candidates.push(process.env.FREELLM_BIN)
  // Installed from npm: @zhuweiyou/freellm-<os>-<arch>/bin/freellm[.exe].
  const fromPackage = npmBinaryPath(platform, arch)
  if (fromPackage) candidates.push(fromPackage)
  // Running straight from the freellm repo: <repo>/packages/magpie-freellm + <repo>/bin.
  candidates.push(join(here, "..", "..", "bin", name))
  for (const path of String(process.env.PATH ?? "").split(platform === "win32" ? ";" : ":")) {
    if (path) candidates.push(join(path, name))
  }
  return [...new Set(candidates)]
}

export function findBinary() {
  const found = binaryCandidates().find((candidate) => {
    try {
      return existsSync(candidate) && statSync(candidate).isFile()
    } catch {
      return false
    }
  })
  if (found) return found
  const pkg = platformPackageName()
  throw new Error(
    `找不到 ${binaryName()}：` +
      (pkg
        ? `请确认已安装 ${pkg}（npm/pnpm 安装 magpie-freellm 时会按平台自动选择），`
        : `当前平台 ${process.platform}-${process.arch} 没有预编译包，`) +
      `或设置 FREELLM_BIN 指向二进制，或在仓库里执行 make build。`,
  )
}

function freePort() {
  return new Promise((resolve, reject) => {
    const server = createServer()
    server.once("error", reject)
    server.listen(0, "127.0.0.1", () => {
      const address = server.address()
      const port = typeof address === "object" && address ? address.port : 0
      server.close(() => resolve(port))
    })
  })
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function readJSON(path) {
  try {
    return JSON.parse(await readFile(path, "utf8"))
  } catch {
    return null
  }
}

export class SidecarManager {
  constructor({ directory, log = () => {} } = {}) {
    this.directory = directory
    this.log = log
    this.root = join(directory, ROOT)
    this.control = null
    this.instances = new Map()
    this.pluginOff = false
    this.providerOff = new Map()   // provider id -> bool
    this.chanProvider = new Map()  // channel value -> provider id
    this.watchedProviders = new Set()
    this.providerWatch = null
    process.once("exit", () => this.stopAllSync())
  }

  // watchProvider tracks this provider's on/off switch (and the plugin's own
  // switch). The two providers share one SidecarManager, so one provider being
  // off must NOT disable the other: off is tracked per provider and only that
  // provider's instances are stopped. Magpie stops calling plugin hooks while a
  // provider is off, so without this the Go health loops would keep running in
  // the background. The switches live in magpie's own files.
  watchProvider(provider, channel, { intervalMs = 3000 } = {}) {
    this.watchedProviders.add(provider)
    if (channel) this.chanProvider.set(normalizeChannel(channel), provider)
    if (this.providerWatch) return
    const tick = async () => {
      let pluginOff = false
      try {
        const plugins = JSON.parse(await readFile(join(this.directory, "plugins.json"), "utf8"))
        // Match only this package (npm spec or a local directory ending in
        // /magpie-freellm); an old duplicate spec must not decide the state of
        // the current install. The last matching entry is the active one.
        const matches = Array.isArray(plugins?.plugins)
          ? plugins.plugins.filter((item) => {
              const spec = String(item?.spec ?? "")
              return spec === "magpie-freellm" || spec.startsWith("magpie-freellm@") || spec.endsWith("/magpie-freellm")
            })
          : []
        const entry = matches[matches.length - 1] ?? null
        if (entry?.off === true) pluginOff = true
      } catch {}
      this.pluginOff = pluginOff

      let providers = []
      try {
        const parsed = JSON.parse(await readFile(join(this.directory, "providers.json"), "utf8"))
        if (Array.isArray(parsed?.providers)) providers = parsed.providers
      } catch {}
      for (const id of this.watchedProviders) {
        const entry = providers.find((item) => item?.id === id)
        this.providerOff.set(id, pluginOff || entry?.off === true)
      }

      // Stop only the instances whose provider is off (plugin-off stops all).
      for (const [key, entry] of [...this.instances]) {
        const provider = this.chanProvider.get(entry.channel)
        if (this.pluginOff || (provider && this.providerOff.get(provider))) {
          await this.stop(key).catch(() => {})
        }
      }
    }
    this.providerWatch = setInterval(tick, intervalMs)
    this.providerWatch.unref?.()
    void tick()
  }

  async stopAll() {
    for (const key of [...this.instances.keys()]) {
      await this.stop(key).catch(() => {})
    }
    const control = this.control
    if (!control) return
    this.control = null
    await this.#killControl(control)
    const path = this.#controlPath()
    const saved = await readJSON(path)
    // Only remove the file if it still points at this control; another host
    // (or a newer one) may already have adopted or replaced it.
    if (!saved?.pid || saved.pid === control.pid) {
      await rm(path, { force: true }).catch(() => {})
    }
  }

  #controlPath() {
    return join(this.root, CONTROL_FILE)
  }

  async #controlHealthy(control) {
    try {
      const res = await fetch(`http://127.0.0.1:${control.port}/healthz`, {
        signal: AbortSignal.timeout(800),
      })
      if (!res.ok) return false
      const body = await res.json()
      return body?.status === "ok"
    } catch {
      return false
    }
  }

  async #saveControl(control) {
    const path = this.#controlPath()
    const tmp = `${path}.tmp-${process.pid}-${Date.now()}`
    await mkdir(dirname(path), { recursive: true })
    await writeFile(
      tmp,
      JSON.stringify({ pid: control.child?.pid ?? control.pid ?? 0, port: control.port, key: control.key }, null, 2) + "\n",
      { mode: 0o600 },
    )
    // Atomic replace: readers never see a half-written control file.
    await rename(tmp, path)
  }

  async #killControl(control) {
    if (!control) return
    if (control.child && control.child.exitCode === null) {
      try {
        control.child.kill()
      } catch {}
      for (let i = 0; i < 20 && control.child.exitCode === null; i++) await sleep(100)
      if (control.child.exitCode === null) {
        try {
          control.child.kill("SIGKILL")
        } catch {}
      }
      return
    }
    if (control.pid) {
      try {
        process.kill(control.pid)
      } catch {}
    }
  }

  #controlStarting = null

  async #ensureControl() {
    if (this.control && (await this.#controlHealthy(this.control))) return this.control
    if (!this.#controlStarting) {
      this.#controlStarting = this.#startControl().finally(() => {
        this.#controlStarting = null
      })
    }
    return this.#controlStarting
  }

  async #startControl() {
    if (this.control) {
      await this.#killControl(this.control)
      this.control = null
    }

    // A sidecar left by a previous plugin host can be adopted: its control
    // port and key are on disk, and its instances are still in its memory.
    const saved = await readJSON(this.#controlPath())
    if (saved?.port && saved?.key && (await this.#controlHealthy(saved))) {
      this.control = { ...saved, child: null }
      return this.control
    }
    if (saved?.pid) {
      try {
        process.kill(saved.pid)
      } catch {}
    }

    const port = await freePort()
    const key = `sk-control-${randomBytes(24).toString("hex")}`
    const binary = findBinary()
    this.log("starting freellm control process")
    const child = spawn(binary, ["-magpie-sidecar", "-listen", `127.0.0.1:${port}`, "-key", key], {
      stdio: "ignore",
      windowsHide: true,
    })
    const control = { port, key, pid: child.pid ?? 0, child }

    const deadline = Date.now() + 30_000
    while (Date.now() < deadline) {
      if (child.exitCode !== null) {
        throw new Error(`freellm 启动失败（退出码 ${child.exitCode}）`)
      }
      if (await this.#controlHealthy(control)) {
        await this.#saveControl(control)
        this.control = control
        return control
      }
      await sleep(150)
    }
    try {
      child.kill("SIGKILL")
    } catch {}
    throw new Error("freellm 控制端口启动超时")
  }

  async #controlCall(method, path, body) {
    const control = await this.#ensureControl()
    const headers = { "x-magpie-key": control.key, accept: "application/json" }
    if (body !== undefined) headers["content-type"] = "application/json"
    const res = await fetch(`http://127.0.0.1:${control.port}${path}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(60_000),
    })
    const payload = await res.json().catch(() => null)
    if (!res.ok) throw new Error(payload?.error || `sidecar control 返回 ${res.status}`)
    return payload
  }

  async #instanceHealthy(entry) {
    try {
      const res = await fetch(`http://127.0.0.1:${entry.port}/freellm/health`, {
        signal: AbortSignal.timeout(1000),
      })
      if (!res.ok) return false
      const body = await res.json()
      return body?.status === "ok"
    } catch {
      return false
    }
  }

  // ensure returns a running gateway instance for one (channel, subscription).
  // #offNow reads the switches straight from magpie's files right now and
  // caches them, so a provider just turned on is usable immediately instead of
  // waiting for the 3s watcher tick (which can otherwise race the first
  // models() call and cache an empty list).
  async #offNow(provider) {
    let pluginOff = false
    try {
      const plugins = JSON.parse(await readFile(join(this.directory, "plugins.json"), "utf8"))
      const matches = Array.isArray(plugins?.plugins)
        ? plugins.plugins.filter((item) => {
            const spec = String(item?.spec ?? "")
            return spec === "magpie-freellm" || spec.startsWith("magpie-freellm@") || spec.endsWith("/magpie-freellm")
          })
        : []
      const entry = matches[matches.length - 1] ?? null
      if (entry?.off === true) pluginOff = true
    } catch {}
    this.pluginOff = pluginOff
    let providerOff = false
    if (provider) {
      try {
        const parsed = JSON.parse(await readFile(join(this.directory, "providers.json"), "utf8"))
        const entry = Array.isArray(parsed?.providers) ? parsed.providers.find((item) => item?.id === provider) : null
        providerOff = entry?.off === true
      } catch {}
      this.providerOff.set(provider, pluginOff || providerOff)
    }
    return pluginOff || providerOff
  }

  // The same subscription can back both channels, so the cache key includes the
  // channel.
  async ensure(channel, subscription, strategy = "fill-first", activeProbeInterval = DEFAULT_ACTIVE_PROBE_INTERVAL) {
    const chan = normalizeChannel(channel)
    const provider = this.chanProvider.get(chan)
    if (await this.#offNow(provider)) throw new Error("provider is off")
    const sub = normalizeSubscription(subscription)
    if (!sub) throw new Error("订阅地址为空或格式不正确")
    const wanted = normalizeStrategy(strategy)
    const wantedInterval = normalizeActiveProbeInterval(activeProbeInterval)
    if (!wantedInterval) throw new Error("主动探测间隔格式不正确")
    const key = `${chan}::${sub}`

    const cached = this.instances.get(key)
    if (
      cached &&
      cached.strategy === wanted &&
      cached.activeProbeInterval === wantedInterval &&
      (await this.#instanceHealthy(cached))
    ) {
      return cached
    }

    const created = await this.#controlCall("POST", "/instances", {
      channel: chan,
      subscription: sub,
      strategy: wanted,
      active_probe_interval: wantedInterval,
    })
    const entry = {
      id: String(created.id),
      port: Number(created.port),
      key: String(created.key),
      strategy: String(created.strategy || wanted),
      activeProbeInterval: wantedInterval,
      channel: String(created.channel || chan),
      subscription: sub,
    }
    this.instances.set(key, entry)
    return entry
  }

  async #healthOf(entry) {
    const res = await fetch(`http://127.0.0.1:${entry.port}/freellm/health`, {
      signal: AbortSignal.timeout(3000),
    })
    if (!res.ok) throw new Error(`freellm /freellm/health 返回 ${res.status}`)
    return res.json()
  }

  async health(channel, subscription, strategy = "fill-first", activeProbeInterval = DEFAULT_ACTIVE_PROBE_INTERVAL) {
    const entry = await this.ensure(channel, subscription, strategy, activeProbeInterval)
    return this.#healthOf(entry)
  }

  async restart(channel, subscription, strategy = "fill-first", activeProbeInterval = DEFAULT_ACTIVE_PROBE_INTERVAL) {
    const chan = normalizeChannel(channel)
    const sub = normalizeSubscription(subscription)
    const key = `${chan}::${sub}`
    const entry = this.instances.get(key) ?? (await this.ensure(chan, sub, strategy, activeProbeInterval))
    await this.#controlCall("DELETE", `/instances/${encodeURIComponent(entry.id)}`)
    this.instances.delete(key)
    const fresh = await this.ensure(chan, sub, strategy, activeProbeInterval)
    return this.#healthOf(fresh)
  }

  // models returns the channel's built-in model table from the control process.
  // It does not start a gateway instance, so listing models does not depend on
  // the subscription or network.
  async models(channel) {
    const control = await this.#ensureControl()
    return readModels(control, normalizeChannel(channel))
  }

  async stop(channel, subscription) {
    const chan = normalizeChannel(channel)
    const sub = normalizeSubscription(subscription)
    if (!sub) return
    const key = `${chan}::${sub}`
    const entry = this.instances.get(key)
    this.instances.delete(key)
    if (entry) {
      try {
        await this.#controlCall("DELETE", `/instances/${encodeURIComponent(entry.id)}`)
      } catch {}
    }
  }

  stopAllSync() {
    const control = this.control
    if (!control) return
    this.control = null
    this.instances.clear()
    try {
      control.child?.kill()
    } catch {}
    try {
      if (!control.child && control.pid) process.kill(control.pid)
    } catch {}
    try {
      const path = this.#controlPath()
      const saved = JSON.parse(readFileSync(path, "utf8"))
      if (!saved?.pid || saved.pid === control.pid) unlinkSync(path)
    } catch {}
  }
}
