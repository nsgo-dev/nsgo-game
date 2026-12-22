// run-web.mjs runs the built tools/backendparity/wasm web bundle in Playwright's
// bundled headless Chromium on WebGPU and/or WebGL2 fallback, writes the captured
// PNGs and meta.json, and invokes `go run ./tools/backendparity -compare` to
// verify pixel parity against NSGo's software reference.
//
// Known upstream NSGo v0.7.0 WebGL2 issues tracked in nsgo-dev/nsgo:
//   - https://github.com/nsgo-dev/nsgo/issues/5354 (GPUOpWriteTexture passes Uint8Array for HALF_FLOAT/FLOAT)
//   - https://github.com/nsgo-dev/nsgo/issues/5355 (chained offscreen FBO Y-orientation inverted)
// By default all 7 scenes are enforced strictly on both WebGPU and WebGL2; CI may
// pass --allow-fail-webgl2=<scenes> and --allow-webgpu-skip until upstream fixes land.
import { spawnSync } from "node:child_process"
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs"
import os from "node:os"
import path from "node:path"
import process from "node:process"
import { fileURLToPath } from "node:url"

import { loadPlaywright, serveBundle } from "../startupcheck/browser.mjs"

const loadTimeoutMs = 240_000

const args = process.argv.slice(2)
let webDir = ""
let diffDir = process.env.NSGO_PARITY_DIFF_DIR || ""
let modes = ["webgpu", "webgl2"]
let allowWebGPUSkip = false
let allowFailWebGL2 = ""

for (const arg of args) {
  if (arg.startsWith("--modes=")) {
    modes = arg
      .slice("--modes=".length)
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean)
  } else if (arg.startsWith("--diff-dir=")) {
    diffDir = arg.slice("--diff-dir=".length)
  } else if (arg === "--allow-webgpu-skip") {
    allowWebGPUSkip = true
  } else if (arg.startsWith("--allow-fail-webgl2=")) {
    allowFailWebGL2 = arg.slice("--allow-fail-webgl2=".length).trim()
  } else if (!webDir) {
    webDir = arg
  } else if (!diffDir) {
    diffDir = arg
  }
}

if (!webDir || modes.length === 0) {
  console.error(
    "usage: node tools/backendparity/run-web.mjs <web-bundle-dir> [diff-dir] [--modes=webgpu,webgl2] [--allow-webgpu-skip] [--allow-fail-webgl2=s1,s2]",
  )
  process.exit(2)
}

if (diffDir) {
  mkdirSync(diffDir, { recursive: true })
}

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..")
const { chromium } = await loadPlaywright()
const server = await serveBundle(webDir)
let failed = false

try {
  for (const mode of modes) {
    if (mode !== "webgpu" && mode !== "webgl2") {
      throw new Error(`unknown browser backend mode ${JSON.stringify(mode)} (want webgpu or webgl2)`)
    }
    const ok = await runMode(chromium, server.url, mode)
    if (!ok) {
      failed = true
    }
  }
} finally {
  await server.stop()
}

process.exit(failed ? 1 : 0)

async function runMode(chromium, url, mode) {
  const launchOpts = { headless: true }
  if (process.env.CHROMIUM_EXECUTABLE_PATH) {
    launchOpts.executablePath = process.env.CHROMIUM_EXECUTABLE_PATH
  }
  if (mode === "webgpu") {
    const gpuArgs = ["--enable-unsafe-webgpu"]
    if (process.platform === "linux") {
      gpuArgs.push("--enable-features=Vulkan", "--use-vulkan=swiftshader", "--enable-unsafe-swiftshader")
    }
    launchOpts.args = gpuArgs
  } else {
    launchOpts.args = ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader"]
  }

  let browser
  const tmpDir = mkdtempSync(path.join(os.tmpdir(), `nsgo-web-parity-${mode}-`))
  const fatalErrors = []
  const consoleErrors = []
  try {
    browser = await chromium.launch(launchOpts)
    const context = await browser.newContext({
      viewport: { width: 320, height: 240 },
      deviceScaleFactor: 1,
    })
    const page = await context.newPage()

    page.on("pageerror", (error) => fatalErrors.push(`page error: ${error.message}`))
    page.on("console", (msg) => {
      const text = msg.text()
      if (msg.type() === "error") {
        consoleErrors.push(`console error: ${text}`)
      } else if (/^(panic|fatal error): /m.test(text)) {
        fatalErrors.push(`Go: ${text}`)
      }
    })

    if (mode === "webgl2") {
      await page.addInitScript(() => {
        globalThis.__nsgoForceWebGL2 = true
      })
    }

    await page.goto(url, { waitUntil: "load", timeout: loadTimeoutMs })

    const deadline = Date.now() + loadTimeoutMs
    let rawResult = null
    while (Date.now() < deadline) {
      rawResult = await page.evaluate(() => globalThis.__nsgoBackendParityResult ?? null)
      if (rawResult) break
      if (fatalErrors.length > 0) {
        throw new Error(`fatal errors while running ${mode}:\n  ${fatalErrors.join("\n  ")}`)
      }
      await page.waitForTimeout(200)
    }
    if (!rawResult) {
      const progress = await page.evaluate(() => globalThis.__nsgoBackendParityProgress ?? "none").catch(() => "unknown")
      throw new Error(`timed out after ${loadTimeoutMs}ms waiting for __nsgoBackendParityResult (${mode}, progress=${progress})`)
    }
    if (fatalErrors.length > 0) {
      throw new Error(`fatal page/Go errors during ${mode}:\n  ${fatalErrors.join("\n  ")}`)
    }

    const result = JSON.parse(rawResult)
    if (result.error) {
      if (mode === "webgpu" && allowWebGPUSkip) {
        console.warn(`SKIP webgpu: wasm harness reported WebGPU unavailability/loss: ${result.error}`)
        return true
      }
      throw new Error(`wasm harness reported error (${mode}): ${result.error}`)
    }
    if (mode === "webgpu" && result.api !== "webgpu") {
      const msg = `Chromium fell back to ${result.api || "none"} when webgpu was requested (adapter=${result.adapter || ""})`
      if (allowWebGPUSkip) {
        console.warn(`SKIP webgpu: ${msg}`)
        return true
      }
      throw new Error(msg)
    }

    const sceneErrors = {}
    for (const s of result.scenes || []) {
      const safeName = path.basename(String(s.name || ""))
      if (!safeName || safeName === "." || safeName === "..") continue
      if (s.error) {
        sceneErrors[safeName] = s.error
      } else if (s.pngBase64) {
        writeFileSync(path.join(tmpDir, `${safeName}.png`), Buffer.from(s.pngBase64, "base64"))
      }
    }
    writeFileSync(
      path.join(tmpDir, "meta.json"),
      JSON.stringify(
        {
          api: result.api,
          adapter: result.adapter,
          width: result.width,
          height: result.height,
          errors: sceneErrors,
        },
        null,
        2,
      ),
    )

    // Always run backendparity -compare before failing on consoleErrors so diff PNGs are preserved.
    const goArgs = ["run", "./tools/backendparity", "-compare", tmpDir, "-require-api", mode]
    if (diffDir) {
      goArgs.push("-diff-dir", diffDir)
    }
    if (mode === "webgl2" && allowFailWebGL2) {
      goArgs.push("-allow-fail-scenes", allowFailWebGL2)
    }
    const res = spawnSync("go", goArgs, {
      cwd: repoRoot,
      stdio: "inherit",
    })
    if (res.status !== 0) {
      console.error(`backend parity comparison failed for ${mode} (exit ${res.status})`)
      if (consoleErrors.length > 0) {
        console.error(`console errors during ${mode}:\n  ${consoleErrors.join("\n  ")}`)
      }
      return false
    }
    if (consoleErrors.length > 0) {
      console.error(`console errors during ${mode}:\n  ${consoleErrors.join("\n  ")}`)
      return false
    }
    return true
  } catch (err) {
    console.error(`web 3D parity (${mode}) failed: ${err.message}`)
    if (consoleErrors.length > 0) {
      console.error(`console errors during ${mode}:\n  ${consoleErrors.join("\n  ")}`)
    }
    return false
  } finally {
    if (browser) {
      let timedOut = false
      let timer
      try {
        await Promise.race([
          browser.close(),
          new Promise((resolve) => {
            timer = setTimeout(() => {
              timedOut = true
              resolve()
            }, 5_000)
          }),
        ])
      } finally {
        if (timer) clearTimeout(timer)
      }
      if (timedOut) {
        try {
          browser.process()?.kill("SIGKILL")
        } catch {
          // Process already exited.
        }
      }
    }
    rmSync(tmpDir, { recursive: true, force: true })
  }
}
