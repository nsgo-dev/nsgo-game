// Helpers shared by the scripts that drive Playwright's Chromium: measure-web.mjs (startup budget), smoke-web.mjs (web smoke run), and tools/adminconsole-smoke/browser-smoke.mjs.
import { spawn } from "node:child_process"
import { existsSync } from "node:fs"
import { createRequire } from "node:module"
import path from "node:path"
import { createInterface } from "node:readline"
import process from "node:process"
import { pathToFileURL } from "node:url"

// WASM_FILE matches the WebAssembly module of a web bundle: a plain .wasm, or the precompressed copy (app.<hash>.wasm.gzip, .wasm.br and their short spellings) that the NSGo web loader fetches and decompresses itself when the browser can.
export const WASM_FILE = /\.wasm(?:\.(br|brotli|gz|gzip))?$/

// wasmFileEncoding returns how the module a URL names is stored: "br" or "gzip" for a precompressed copy, "" for a plain .wasm, and null for any other URL.
export function wasmFileEncoding(url) {
  const match = WASM_FILE.exec(new URL(url, "http://localhost/").pathname)
  if (!match) return null
  if (match[1] === "br" || match[1] === "brotli") return "br"
  if (match[1] === "gz" || match[1] === "gzip") return "gzip"
  return ""
}

// resolvePlaywrightEntry locates the playwright package adjacent to a PATH bin directory (such as bunx --package=playwright@1.65.1's cache).
export function resolvePlaywrightEntry(envPath = process.env.PATH ?? "") {
  for (const dir of envPath.split(path.delimiter)) {
    if (!dir) continue
    const esm = path.resolve(dir, "..", "playwright", "index.mjs")
    if (existsSync(esm)) {
      return { kind: "esm", entry: esm }
    }
    const cjs = path.resolve(dir, "..", "playwright", "index.js")
    if (existsSync(cjs)) {
      return { kind: "cjs", entry: cjs }
    }
  }
  return null
}

// loadPlaywright imports playwright, checking PATH before bare import("playwright") so bunx --bun --package=playwright@1.65.1 loads the pinned package instead of triggering Bun's auto-installer for the latest version when the repository has no node_modules.
export async function loadPlaywright(envPath = process.env.PATH ?? "") {
  const located = resolvePlaywrightEntry(envPath)
  if (located) {
    if (located.kind === "esm") {
      return await import(pathToFileURL(located.entry).href)
    }
    return createRequire(import.meta.url)(located.entry)
  }
  try {
    return await import("playwright")
  } catch {
    throw new Error("cannot locate playwright package; run via bunx --package=playwright@1.65.1")
  }
}

// launchChromium starts Playwright's headless Chromium, or the binary CHROMIUM_EXECUTABLE_PATH names.
export async function launchChromium(chromium) {
  const options = { headless: true }
  if (process.env.CHROMIUM_EXECUTABLE_PATH) {
    options.executablePath = process.env.CHROMIUM_EXECUTABLE_PATH
  }
  return chromium.launch(options)
}

// serveBundle serves webDir with go run ./tools/startupcheck -serve and returns its URL and a stop function that ends the server's whole process group.
export async function serveBundle(webDir) {
  const repoRoot = new URL("../../", import.meta.url)
  const server = spawn("go", ["run", "./tools/startupcheck", "-serve", path.resolve(webDir)], {
    cwd: repoRoot,
    stdio: ["ignore", "pipe", "inherit"],
    detached: true,
  })
  const stop = async () => {
    if (server.exitCode !== null) return
    try {
      process.kill(process.platform === "win32" ? server.pid : -server.pid, "SIGTERM")
    } catch {
      server.kill("SIGTERM")
    }
    await Promise.race([
      new Promise((resolve) => server.once("exit", resolve)),
      new Promise((resolve) => setTimeout(resolve, 1_000)),
    ])
  }

  const lines = createInterface({ input: server.stdout })
  try {
    const infoLine = await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error("startupcheck static server did not start")), 60_000)
      lines.once("line", (line) => {
        clearTimeout(timer)
        resolve(line)
      })
      server.once("error", reject)
      server.once("exit", (code) => {
        clearTimeout(timer)
        reject(new Error(`startupcheck static server exited early with code ${code}`))
      })
    })
    return { url: JSON.parse(infoLine).url, stop }
  } catch (err) {
    await stop()
    throw err
  }
}
