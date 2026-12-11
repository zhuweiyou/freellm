// Sidecar lifecycle for the magpie-freellm plugin.
//
// There is exactly one magpie-freellm-sidecar process per magpie plugin host.
// That process hosts one independent freellm gateway instance per subscription
// (its own node pool, fill-first rotation, health loop and refresh loop), so the
// Node side only manages a single control process plus a map of subscriptions.

import { spawn } from "node:child_process"
import { createHash, randomBytes } from "node:crypto"
import { existsSync, statSync, unlinkSync } from "node:fs"
import { mkdir, readFile, rm, writeFile } from "node:fs/promises"
import { createServer } from "node:net"
import { basename, dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

export const ROOT = "magpie-freellm"
const here = dirname(fileURLToPath(import.meta.url))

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
  return strategy === "round-robin" || strategy === "round_robin" || strategy === "rr" ? "round-robin" : "fill-first"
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

function binaryName() {
  return process.platform === "win32" ? "magpie-freellm-sidecar.exe" : "magpie-freellm-sidecar"
}

export function binaryCandidates(directory) {
  const name = binaryName()
  const candidates = []
  if (process.env.FREELLM_SIDECAR_BIN) candidates.push(process.env.FREELLM_SIDECAR_BIN)
  candidates.push(join(directory, ROOT, "bin", name))
  // Running straight from the freellm repo: <repo>/magpie-freellm + <repo>/bin.
  candidates.push(join(here, "..", "bin", name))
  for (const path of String(process.env.PATH ?? "").split(process.platform === "win32" ? ";" : ":")) {
    if (path) candidates.push(join(path, name))
  }
  return [...new Set(candidates)]
}

export function findBinary(directory) {
  const found = binaryCandidates(directory).find((candidate) => {
    try {
      return existsSync(candidate) && statSync(candidate).isFile()
    } catch {
      return false
    }
  })
  if (found) return found
  throw new Error(
    `找不到 ${binaryName()}：请先执行 ` +
      `go build -o bin/${binaryName()} ./cmd/magpie-freellm-sidecar，` +
      `或设置 FREELLM_SIDECAR_BIN 指向它。`,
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
    this.providerOff = false
    this.providerWatch = null
    process.once("exit", () => this.stopAllSync())
  }

  // watchProvider stops the shared sidecar when magpie turns this provider
  // (or its plugin) off. Magpie does not call plugin hooks while a provider is
  // off, so without this the Go health loops would keep running in the
  // background. The provider/plugin switches are kept in magpie's own files.
  watchProvider(provider, { intervalMs = 3000 } = {}) {
    if (this.providerWatch) return
    const tick = async () => {
      let off = false
      try {
        const providers = JSON.parse(await readFile(join(this.directory, "providers.json"), "utf8"))
        const entry = Array.isArray(providers?.providers)
          ? providers.providers.find((item) => item?.id === provider)
          : null
        if (entry?.off === true) off = true
      } catch {}
      try {
        const plugins = JSON.parse(await readFile(join(this.directory, "plugins.json"), "utf8"))
        const entry = Array.isArray(plugins?.plugins)
          ? plugins.plugins.find((item) => String(item?.spec ?? "").includes("magpie-freellm"))
          : null
        if (entry?.off === true) off = true
      } catch {}
      this.providerOff = off
      if (off) await this.stopAll()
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
    await rm(this.#controlPath(), { force: true }).catch(() => {})
  }

  #controlPath() {
    return join(this.root, "control.json")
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
    await mkdir(dirname(path), { recursive: true })
    await writeFile(
      path,
      JSON.stringify({ pid: control.child?.pid ?? control.pid ?? 0, port: control.port, key: control.key }, null, 2) + "\n",
      { mode: 0o600 },
    )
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

  async #ensureControl() {
    if (this.control && (await this.#controlHealthy(this.control))) return this.control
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
    const binary = findBinary(this.directory)
    this.log("starting magpie-freellm-sidecar control process")
    const child = spawn(binary, ["-listen", `127.0.0.1:${port}`, "-key", key], {
      stdio: "ignore",
      windowsHide: true,
    })
    const control = { port, key, pid: child.pid ?? 0, child }

    const deadline = Date.now() + 30_000
    while (Date.now() < deadline) {
      if (child.exitCode !== null) {
        throw new Error(`magpie-freellm-sidecar 启动失败（退出码 ${child.exitCode}）`)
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
    throw new Error("magpie-freellm-sidecar 控制端口启动超时")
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
  // The same subscription can back both channels, so the cache key includes the
  // channel.
  async ensure(channel, subscription, strategy = "fill-first") {
    if (this.providerOff) throw new Error("provider is off")
    const chan = normalizeChannel(channel)
    const sub = normalizeSubscription(subscription)
    if (!sub) throw new Error("订阅地址为空或格式不正确")
    const wanted = normalizeStrategy(strategy)
    const key = `${chan}::${sub}`

    const cached = this.instances.get(key)
    if (cached && cached.strategy === wanted && (await this.#instanceHealthy(cached))) return cached

    const created = await this.#controlCall("POST", "/instances", { channel: chan, subscription: sub, strategy: wanted })
    const entry = {
      id: String(created.id),
      port: Number(created.port),
      key: String(created.key),
      strategy: String(created.strategy || wanted),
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

  async health(channel, subscription, strategy = "fill-first") {
    const entry = await this.ensure(channel, subscription, strategy)
    return this.#healthOf(entry)
  }

  async restart(channel, subscription, strategy = "fill-first") {
    const chan = normalizeChannel(channel)
    const sub = normalizeSubscription(subscription)
    const key = `${chan}::${sub}`
    const entry = this.instances.get(key) ?? (await this.ensure(chan, sub, strategy))
    await this.#controlCall("DELETE", `/instances/${encodeURIComponent(entry.id)}`)
    this.instances.delete(key)
    const fresh = await this.ensure(chan, sub, strategy)
    return this.#healthOf(fresh)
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
      unlinkSync(this.#controlPath())
    } catch {}
  }
}
