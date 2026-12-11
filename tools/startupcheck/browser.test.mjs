import { afterEach, describe, expect, test } from "bun:test"
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs"
import os from "node:os"
import path from "node:path"

import { loadPlaywright, resolvePlaywrightEntry } from "./browser.mjs"

const tempDirs = []

function makeTempDir() {
  const dir = mkdtempSync(path.join(os.tmpdir(), "startupcheck-browser-test-"))
  tempDirs.push(dir)
  return dir
}

afterEach(() => {
  while (tempDirs.length > 0) {
    rmSync(tempDirs.pop(), { recursive: true, force: true })
  }
})

describe("resolvePlaywrightEntry and loadPlaywright", () => {
  test("prefers an ESM playwright package adjacent to an earlier PATH bin dir", async () => {
    const root = makeTempDir()
    const firstBin = path.join(root, "first", "node_modules", ".bin")
    const firstPkg = path.join(root, "first", "node_modules", "playwright")
    const secondBin = path.join(root, "second", "node_modules", ".bin")
    const secondPkg = path.join(root, "second", "node_modules", "playwright")
    mkdirSync(firstBin, { recursive: true })
    mkdirSync(firstPkg, { recursive: true })
    mkdirSync(secondBin, { recursive: true })
    mkdirSync(secondPkg, { recursive: true })

    writeFileSync(path.join(firstPkg, "index.mjs"), 'export const marker = "pinned-esm"\n')
    writeFileSync(path.join(firstPkg, "index.js"), 'module.exports = { marker: "pinned-cjs" }\n')
    writeFileSync(path.join(secondPkg, "index.mjs"), 'export const marker = "later-esm"\n')

    const envPath = [firstBin, secondBin].join(path.delimiter)
    const located = resolvePlaywrightEntry(envPath)
    expect(located).toEqual({ kind: "esm", entry: path.join(firstPkg, "index.mjs") })

    const loaded = await loadPlaywright(envPath)
    expect(loaded.marker).toBe("pinned-esm")
  })

  test("falls back to CommonJS index.js when index.mjs is absent", async () => {
    const root = makeTempDir()
    const binDir = path.join(root, "node_modules", ".bin")
    const pkgDir = path.join(root, "node_modules", "playwright")
    mkdirSync(binDir, { recursive: true })
    mkdirSync(pkgDir, { recursive: true })

    writeFileSync(path.join(pkgDir, "index.js"), 'module.exports = { marker: "cjs-only" }\n')

    const located = resolvePlaywrightEntry(binDir)
    expect(located).toEqual({ kind: "cjs", entry: path.join(pkgDir, "index.js") })

    const loaded = await loadPlaywright(binDir)
    expect(loaded.marker).toBe("cjs-only")
  })

  test("returns null when no PATH directory has a sibling playwright package", () => {
    const root = makeTempDir()
    const binDir = path.join(root, "empty-bin")
    mkdirSync(binDir, { recursive: true })
    expect(resolvePlaywrightEntry(binDir)).toBeNull()
  })
})
