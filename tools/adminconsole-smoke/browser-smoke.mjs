import { spawn } from "node:child_process"
import { createInterface } from "node:readline"
import process from "node:process"

import { loadPlaywright } from "../startupcheck/browser.mjs"

const { chromium } = await loadPlaywright()

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

const withTimeout = (promise, ms) => {
  let timer
  return Promise.race([
    promise,
    new Promise((resolve) => {
      timer = setTimeout(resolve, ms)
      timer.unref?.()
    }),
  ]).finally(() => clearTimeout(timer))
}

const isAlive = (pid) => {
  if (!pid || pid <= 0) return false
  try {
    process.kill(pid, 0)
    return true
  } catch (err) {
    return err?.code === "EPERM"
  }
}

const isGroupAlive = (pgid) => {
  if (!pgid || pgid <= 0) return false
  if (process.platform === "win32") return isAlive(pgid)
  try {
    process.kill(-pgid, 0)
    return true
  } catch (err) {
    return err?.code === "EPERM"
  }
}

const waitForExit = async (pid, timeoutMs, isGroup = false) => {
  const check = () => (isGroup ? isGroupAlive(pid) : isAlive(pid))
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (!check()) return true
    await sleep(50)
  }
  return !check()
}

const killProcess = async (pid, isGroup = false) => {
  const check = () => (isGroup ? isGroupAlive(pid) : isAlive(pid))
  if (!pid || !check()) return
  const target = isGroup && process.platform !== "win32" ? -pid : pid
  try {
    process.kill(target, "SIGTERM")
  } catch {
    // Process already exited.
  }
  if (await waitForExit(pid, 5_000, isGroup)) return
  try {
    process.kill(target, "SIGKILL")
  } catch {
    // Process already exited.
  }
  await waitForExit(pid, 2_000, isGroup)
}

let helper = null
let helperLines = null
let helperChildPid = null
let browserServer = null
let browser = null
let browserPid = null
let primaryError = null
const cleanupErrors = []
// What the page logged and threw, printed when the test fails: an app that exits before it draws leaves the page blank and says why only here.
const pageLog = []

try {
  helper = spawn("go", ["run", "./tools/adminconsole-smoke"], {
    cwd: new URL("../../", import.meta.url),
    stdio: ["pipe", "pipe", "inherit"],
    detached: true,
  })
  helperLines = createInterface({ input: helper.stdout })
  const endpointLine = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("admin smoke helper did not start")), 120_000)
    const cleanup = () => {
      clearTimeout(timer)
      helper.off("error", onError)
      helper.off("exit", onExit)
    }
    const onError = (err) => {
      cleanup()
      reject(err)
    }
    const onExit = (code, signal) => {
      cleanup()
      reject(new Error(`admin smoke helper exited before printing endpoints (code=${code}, signal=${signal})`))
    }
    helperLines.once("line", (line) => {
      cleanup()
      resolve(line)
    })
    helper.once("error", onError)
    helper.once("exit", onExit)
  })
  const endpoints = JSON.parse(endpointLine)
  helperChildPid = endpoints.pid ?? null
  console.log(`daemons started: accounts=${endpoints.accounts} cloudsave=${endpoints.cloudsave} leaderboard=${endpoints.leaderboard}`)

  const launchOptions = { headless: true }
  if (process.env.ADMIN_SMOKE_BROWSER_EXECUTABLE) {
    launchOptions.executablePath = process.env.ADMIN_SMOKE_BROWSER_EXECUTABLE
  }
  browserServer = await chromium.launchServer(launchOptions)
  browserPid = browserServer.process()?.pid ?? null
  browser = await chromium.connect(browserServer.wsEndpoint())

  const page = await browser.newPage()
  const pageErrors = []
  const cspViolations = []
  const consoleCspErrors = []
  let cloudsaveRestoreRequest = null
  let cloudsaveRestoreStatus = null

  await page.exposeFunction("__reportCspViolation", (violation) => {
    cspViolations.push(violation)
  })
  await page.addInitScript(() => {
    window.__cspViolations = []
    const record = (event) => {
      const info = {
        violatedDirective: event.violatedDirective,
        effectiveDirective: event.effectiveDirective,
        blockedURI: event.blockedURI,
        sourceFile: event.sourceFile,
        lineNumber: event.lineNumber,
        columnNumber: event.columnNumber,
        sample: event.sample,
      }
      window.__cspViolations.push(info)
      if (typeof window.__reportCspViolation === "function") {
        window.__reportCspViolation(info)
      }
    }
    window.addEventListener("securitypolicyviolation", record, true)
  })

  page.on("pageerror", (error) => {
    pageErrors.push(error.message)
    pageLog.push(`page error: ${error.message}`)
  })
  page.on("console", (msg) => {
    const text = msg.text()
    pageLog.push(`console ${msg.type()}: ${text}`)
    if (msg.type() === "error" && /content security policy|refused to/i.test(text)) {
      consoleCspErrors.push(text)
    }
  })
  page.on("response", (response) => {
    const req = response.request()
    if (req.method() === "POST" && req.url() === `${endpoints.cloudsave}/admin/v1/cloudsave/accounts/${endpoints.player}/slots/main/restore`) {
      cloudsaveRestoreRequest = req.headers()
      cloudsaveRestoreStatus = response.status()
    }
  })

  const response = await page.goto(`${endpoints.accounts}/admin/`, { waitUntil: "commit" })
  console.log("browser loaded")
  const csp = response?.headers()["content-security-policy"] ?? ""
  for (const expected of [
    "script-src 'self' 'wasm-unsafe-eval'",
    `connect-src 'self' ${endpoints.cloudsave} ${endpoints.leaderboard}`,
    "frame-ancestors 'none'",
  ]) {
    if (!csp.includes(expected)) throw new Error(`CSP is missing ${expected}: ${csp}`)
  }
  if (csp.includes("'unsafe-eval'")) {
    throw new Error(`CSP must not allow 'unsafe-eval': ${csp}`)
  }
  console.log("csp header checked")

  const test = (id) => page.locator(`[data-testid="${id}"]`)
  const waitFor = async (id) => {
    await test(id).waitFor({ state: "visible", timeout: 20_000 })
  }
  const waitForVisibleText = async (text) => {
    await page.waitForFunction((wanted) => [...document.querySelectorAll("*")].some((element) => {
      const style = getComputedStyle(element)
      return element.textContent?.includes(wanted) && style.display !== "none" && style.visibility !== "hidden" && element.getBoundingClientRect().width > 0
    }), text, { timeout: 20_000 })
  }

  await waitFor("operator")
  await test("operator").fill("ada")
  await test("password").fill("browser smoke password 1")
  await test("signin").click()
  await waitFor("nav-saves")
  await waitFor("nav-boards")
  console.log("operator signed in across origins")

  const suspendReason = "支付争议，工单42"
  await test("nav-players").click()
  await test("search").fill("player@example.com")
  await test("search-button").click()
  await waitFor(`open-${endpoints.player}`)
  await test(`open-${endpoints.player}`).click()
  await waitFor("suspend")
  await test("suspend").click()
  await waitFor("confirm-reason")
  await test("confirm-reason").fill(suspendReason)
  await test("confirm").click()
  await waitFor("unsuspend")
  if ((await test("suspension").innerText()) !== "Suspended") throw new Error("account was not suspended")
  console.log("account suspension completed")

  const restoreReason = "存档回滚，工单7"
  await test("nav-saves").click()
  await test("save-account").fill(endpoints.player)
  await test("save-open").click()
  await waitFor("slot-main")
  await test("slot-main").click()
  await waitFor("restore-1")
  await test("restore-1").click()
  await waitFor("confirm-reason")
  await test("confirm-reason").fill(restoreReason)
  await test("confirm").click()
  await waitForVisibleText("Restored version 1 of main as version 3.")
  if (cloudsaveRestoreStatus !== 200) {
    throw new Error(`cross-origin cloudsave restore status = ${cloudsaveRestoreStatus}, want 200`)
  }
  if (!cloudsaveRestoreRequest?.["x-csrf-token"]) {
    throw new Error("cross-origin cloudsave restore did not send X-CSRF-Token")
  }
  const rawRestoreReason = cloudsaveRestoreRequest?.["x-admin-reason"]
  if (!rawRestoreReason) {
    throw new Error("cross-origin cloudsave restore did not send X-Admin-Reason")
  }
  if (!rawRestoreReason.includes("%") || decodeURIComponent(rawRestoreReason.replace(/\+/g, "%20")) !== restoreReason) {
    throw new Error(`cross-origin cloudsave restore X-Admin-Reason = ${JSON.stringify(rawRestoreReason)}, want percent-encoded ${JSON.stringify(restoreReason)}`)
  }
  console.log("cross-origin cloud save restore completed")

  await test("nav-boards").click()
  await waitFor("board-high-score")
  await test("board-high-score").click()
  await waitForVisibleText("4200")
  console.log("cross-origin leaderboard check completed")

  await test("nav-audit").click()
  await waitForVisibleText(suspendReason)
  await waitFor("audit-cloudsave")
  await test("audit-cloudsave").click()
  await waitForVisibleText(restoreReason)
  console.log("both accounts and cloudsave audit records verified")

  const domViolations = await page.evaluate(() => window.__cspViolations ?? [])
  const allViolations = [...cspViolations]
  for (const v of domViolations) {
    const key = JSON.stringify(v)
    if (!allViolations.some((x) => JSON.stringify(x) === key)) {
      allViolations.push(v)
    }
  }
  const isKnownNsgoDomEvalFallback = (v) =>
    v.effectiveDirective === "script-src" &&
    v.blockedURI === "eval" &&
    new RegExp(`^${endpoints.accounts.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}/admin/wasm_exec\\.[0-9a-f]+\\.js$`).test(v.sourceFile ?? "")

  let knownEvalFallbacks = 0
  const unexpectedViolations = []
  for (const v of allViolations) {
    if (isKnownNsgoDomEvalFallback(v) && knownEvalFallbacks === 0) {
      knownEvalFallbacks++
      continue
    }
    unexpectedViolations.push(v)
  }
  if (unexpectedViolations.length > 0) {
    throw new Error(`CSP violations detected: ${JSON.stringify(unexpectedViolations)}`)
  }
  if (consoleCspErrors.length > 0) {
    throw new Error(`CSP console errors detected: ${consoleCspErrors.join("; ")}`)
  }
  if (pageErrors.length > 0) {
    throw new Error(`browser page errors: ${pageErrors.join("; ")}`)
  }
} catch (err) {
  primaryError = err
} finally {
  if (browser) {
    try {
      await withTimeout(browser.close(), 5_000)
    } catch {
      // Close the server and force-kill below if the browser did not close cleanly.
    }
  }
  if (browserServer) {
    try {
      await withTimeout(browserServer.close(), 5_000)
    } catch {
      // Force-kill below if the browser server did not exit cleanly.
    }
  }
  if (browserPid && isAlive(browserPid)) {
    await killProcess(browserPid, false)
  }
  if (browserPid && isAlive(browserPid)) {
    cleanupErrors.push(new Error(`browser process ${browserPid} was left behind`))
  }
  if (helperLines) {
    helperLines.close()
  }
  if (helper) {
    try {
      helper.stdin?.end()
    } catch {
      // Ignore stdin close errors.
    }
    helper.stdout?.destroy()
    if (helperChildPid && isAlive(helperChildPid)) {
      await killProcess(helperChildPid, false)
    }
    await killProcess(helper.pid, true)
    if (isGroupAlive(helper.pid)) {
      cleanupErrors.push(new Error(`admin smoke helper process group ${helper.pid} was left behind`))
    }
  }
}

if (primaryError) {
  for (const line of pageLog) {
    console.error(line)
  }
  for (const err of cleanupErrors) {
    console.error(err.message)
  }
  throw primaryError
}
if (cleanupErrors.length > 0) {
  throw cleanupErrors[0]
}
