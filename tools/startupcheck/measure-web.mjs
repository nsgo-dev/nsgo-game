import { readFileSync } from "node:fs"
import process from "node:process"

import { WASM_FILE, launchChromium, loadPlaywright, serveBundle, wasmFileEncoding } from "./browser.mjs"

const { chromium } = await loadPlaywright()

const [webDir, budgetPath = "tools/benchmarks/startup-budget.json"] = process.argv.slice(2)
if (!webDir) {
  console.error("usage: node tools/startupcheck/measure-web.mjs <web-bundle-dir> [budget-json]")
  process.exit(2)
}

const budget = JSON.parse(readFileSync(budgetPath, "utf8"))
const profile = budget.network_profile ?? {
  name: "slow-4g",
  download_bps: 200000,
  upload_bps: 93750,
  latency_ms: 150,
}

const PROBES = {
  "examples/starburst": {
    viewport: { width: 1280, height: 720 },
    async waitFirstFrame(page, timeout) {
      return page.evaluate(async (limit) => {
        const deadline = performance.now() + limit
        while (performance.now() < deadline) {
          const canvas = document.querySelector('[data-testid="arena-canvas"]')
          if (canvas) {
            const rect = canvas.getBoundingClientRect()
            if (rect.width > 0 && rect.height > 0) {
              await new Promise((r) => requestAnimationFrame(r))
              return performance.now()
            }
          }
          await new Promise((r) => requestAnimationFrame(r))
        }
        throw new Error("timed out waiting for arena-canvas first frame")
      }, timeout)
    },
    async waitFirstPlayable(page, timeout) {
      return page.evaluate(async (limit) => {
        const deadline = performance.now() + limit
        while (performance.now() < deadline) {
          const root = document.querySelector('[data-testid="starburst-root"]')
          const wave = document.querySelector('[data-testid="hud-wave"]')
          const pauseBtn = document.querySelector('[data-testid="btn-pause"]')
          if (root && wave && pauseBtn) {
            const waveRect = wave.getBoundingClientRect()
            const pauseRect = pauseBtn.getBoundingClientRect()
            if (waveRect.width > 0 && pauseRect.width > 0 && (wave.textContent ?? "").includes("WAVE")) {
              await new Promise((r) => requestAnimationFrame(r))
              return performance.now()
            }
          }
          await new Promise((r) => requestAnimationFrame(r))
        }
        throw new Error("timed out waiting for Starburst playable HUD")
      }, timeout)
    },
    async verifyInteractive(page) {
      await page.locator('[data-testid="btn-pause"]').click({ timeout: 10_000 })
      await page.locator('[data-testid="overlay-title"]').waitFor({ state: "visible", timeout: 10_000 })
      const overlayTitle = await page.locator('[data-testid="overlay-title"]').innerText()
      if (!overlayTitle.includes("PAUSED")) {
        throw new Error(`expected PAUSED overlay after clicking pause button, got ${JSON.stringify(overlayTitle)}`)
      }
    },
  },
  "template/tap2d/template": {
    viewport: { width: 420, height: 720 },
    async waitFirstFrame(page, timeout) {
      return page.evaluate(async (limit) => {
        const deadline = performance.now() + limit
        while (performance.now() < deadline) {
          const canvas = document.querySelector('[data-testid="game-canvas"]')
          if (canvas) {
            const rect = canvas.getBoundingClientRect()
            if (rect.width > 0 && rect.height > 0) {
              await new Promise((r) => requestAnimationFrame(r))
              return performance.now()
            }
          }
          await new Promise((r) => requestAnimationFrame(r))
        }
        throw new Error("timed out waiting for game-canvas first frame")
      }, timeout)
    },
    async waitFirstPlayable(page, timeout) {
      return page.evaluate(async (limit) => {
        const deadline = performance.now() + limit
        while (performance.now() < deadline) {
          // A fresh profile opens the first-launch accessibility prompt over the arena and hides the HUD until it is answered, so the prompt's Continue button is the first control a new player can use; a profile that has answered it goes straight to the score HUD.
          const loading = document.querySelector('[data-testid="loading-screen"]')
          const canvas = document.querySelector('[data-testid="game-canvas"]')
          const score = document.querySelector('[data-testid="score"]')
          const firstLaunch = document.querySelector('[data-testid="first-launch-continue"]')
          if (!loading && canvas && canvas.getBoundingClientRect().width > 0) {
            const hudReady = score && score.getBoundingClientRect().width > 0 && (score.textContent ?? "").includes("Score: 0")
            const promptReady = firstLaunch && firstLaunch.getBoundingClientRect().width > 0
            if (hudReady || promptReady) {
              await new Promise((r) => requestAnimationFrame(r))
              return performance.now()
            }
          }
          await new Promise((r) => requestAnimationFrame(r))
        }
        throw new Error("timed out waiting for Tap2D playable HUD or first-launch prompt")
      }, timeout)
    },
    async verifyInteractive(page) {
      const firstLaunch = page.locator('[data-testid="first-launch-continue"]')
      if (await firstLaunch.isVisible()) {
        await firstLaunch.click({ timeout: 10_000 })
        await firstLaunch.waitFor({ state: "detached", timeout: 10_000 })
      }
      await page.waitForFunction(
        () => (document.querySelector('[data-testid="score"]')?.textContent ?? "").includes("Score: 0"),
        undefined,
        { timeout: 10_000 },
      )
      await page.locator('[data-testid="game-canvas"]').click({ position: { x: 210, y: 300 }, timeout: 10_000 })
      await page.waitForFunction(
        () => (document.querySelector('[data-testid="score"]')?.textContent ?? "").includes("Score: 1"),
        undefined,
        { timeout: 10_000 },
      )
    },
  },
}

const probe = PROBES[budget.target ?? "examples/starburst"]
if (!probe) {
  console.error(`unsupported startup target ${JSON.stringify(budget.target)}; supported targets: ${Object.keys(PROBES).join(", ")}`)
  process.exit(2)
}

const server = await serveBundle(webDir)
const { url } = server

const browser = await launchChromium(chromium)
try {
  const context = await browser.newContext({ viewport: probe.viewport })
  const page = await context.newPage()
  const errors = []
  page.on("pageerror", (error) => errors.push(error.message))

  let wasmEncoding = ""
  let wasmTransferHeader = 0
  page.on("response", (res) => {
    const fileEncoding = wasmFileEncoding(res.url())
    if (fileEncoding !== null) {
      wasmEncoding = fileEncoding || (res.headers()["content-encoding"] ?? "")
      const cl = Number(res.headers()["content-length"] ?? "0")
      if (Number.isFinite(cl) && cl > 0) {
        wasmTransferHeader = cl
      }
    }
  })

  const cdp = await context.newCDPSession(page)
  await cdp.send("Network.enable")
  await cdp.send("Network.setCacheDisabled", { cacheDisabled: true })
  await cdp.send("Network.emulateNetworkConditions", {
    offline: false,
    latency: profile.latency_ms,
    downloadThroughput: profile.download_bps,
    uploadThroughput: profile.upload_bps,
  })

  const timeoutMs = Math.max(90_000, Math.ceil((budget.max_first_playable_ms ?? 45_000) * 2))
  await page.goto(url, { waitUntil: "commit", timeout: timeoutMs })

  const firstFrameMs = await probe.waitFirstFrame(page, timeoutMs)
  const firstPlayableMs = await probe.waitFirstPlayable(page, timeoutMs)

  // Gather resource timing for the WebAssembly module, which the NSGo loader fetches as a precompressed copy when the browser can decompress it.
  const wasmStats = await page.evaluate((pattern) => {
    const entries = performance.getEntriesByType("resource")
    const wasm = entries.find((e) => new RegExp(pattern).test(new URL(e.name).pathname))
    if (!wasm) return { responseEnd: 0, transferSize: 0 }
    return {
      responseEnd: wasm.responseEnd || 0,
      transferSize: wasm.transferSize || wasm.encodedBodySize || 0,
    }
  }, WASM_FILE.source)

  // Confirm interactivity after recording timings so the check does not inflate measurements.
  await probe.verifyInteractive(page)

  if (errors.length > 0) {
    throw new Error(`browser page errors: ${errors.join("; ")}`)
  }

  const measurement = {
    wasm_response_end_ms: Number(wasmStats.responseEnd.toFixed(1)),
    wasm_transfer_bytes: wasmStats.transferSize || wasmTransferHeader,
    wasm_encoding: wasmEncoding || "identity",
    first_frame_ms: Number(firstFrameMs.toFixed(1)),
    first_playable_ms: Number(Math.max(firstFrameMs, firstPlayableMs).toFixed(1)),
  }
  console.log(JSON.stringify(measurement))
} finally {
  await Promise.race([browser.close(), new Promise((resolve) => setTimeout(resolve, 1_000))])
  await server.stop()
}
