// run-web.mjs runs the built tools/backendparity/wasm web bundle in Playwright's
// bundled headless Chromium on WebGPU and/or WebGL2 fallback, writes the captured
// PNGs and meta.json, and invokes `go run ./tools/backendparity -compare` to
// verify pixel parity against NSGo's software reference.
import { spawnSync } from "node:child_process"
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs"
import os from "node:os"
import path from "node:path"
import process from "node:process"

import { loadPlaywright, serveBundle } from "../startupcheck/browser.mjs"

const loadTimeoutMs = 240_000

const args = process.argv.slice(2)
let webDir = ""
let diffDir = process.env.NSGO_PARITY_DIFF_DIR || ""
let modes = ["webgpu", "webgl2"]
let allowWebGPUSkip = false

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
  } else if (!webDir) {
    webDir = arg
  } else if (!diffDir) {
    diffDir = arg
  }
}

if (!webDir || modes.length === 0) {
  console.error(
    "usage: node tools/backendparity/run-web.mjs <web-bundle-dir> [diff-dir] [--modes=webgpu,webgl2] [--allow-webgpu-skip]",
  )
  process.exit(2)
}

if (diffDir) {
  mkdirSync(diffDir, { recursive: true })
}

const repoRoot = path.resolve(new URL("../../", import.meta.url).pathname)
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
  const errors = []
  try {
    browser = await chromium.launch(launchOpts)
    const context = await browser.newContext({
      viewport: { width: 320, height: 240 },
      deviceScaleFactor: 1,
    })
    const page = await context.newPage()

    page.on("pageerror", (error) => errors.push(`page error: ${error.message}`))
    page.on("console", (msg) => {
      const text = msg.text()
      if (msg.type() === "error") {
        errors.push(`console error: ${text}`)
      } else if (/^(panic|fatal error): /m.test(text)) {
        errors.push(`Go: ${text}`)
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
      if (errors.length > 0) {
        throw new Error(`errors while running ${mode}:\n  ${errors.join("\n  ")}`)
      }
      await page.waitForTimeout(200)
    }
    if (!rawResult) {
      const progress = await page.evaluate(() => globalThis.__nsgoBackendParityProgress ?? "none").catch(() => "unknown")
      throw new Error(`timed out after ${loadTimeoutMs}ms waiting for __nsgoBackendParityResult (${mode}, progress=${progress})`)
    }
    if (errors.length > 0) {
      throw new Error(`console/page errors during ${mode}:\n  ${errors.join("\n  ")}`)
    }

    const result = JSON.parse(rawResult)
    if (result.error) {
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
      if (s.error) {
        sceneErrors[s.name] = s.error
      } else if (s.pngBase64) {
        writeFileSync(path.join(tmpDir, `${s.name}.png`), Buffer.from(s.pngBase64, "base64"))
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

    const goArgs = ["run", "./tools/backendparity", "-compare", tmpDir, "-require-api", mode]
    if (diffDir) {
      goArgs.push("-diff-dir", diffDir)
    }
    const res = spawnSync("go", goArgs, {
      cwd: repoRoot,
      stdio: "inherit",
    })
    if (res.status !== 0) {
      console.error(`backend parity comparison failed for ${mode} (exit ${res.status})`)
      return false
    }
    return true
  } catch (err) {
    console.error(`web 3D parity (${mode}) failed: ${err.message}`)
    return false
  } finally {
    if (browser) {
      await Promise.race([browser.close(), new Promise((resolve) => setTimeout(resolve, 5_000))])
    }
    rmSync(tmpDir, { recursive: true, force: true })
  }
}
