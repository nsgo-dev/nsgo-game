// The version the site names as the latest release, from the repository's tags at build time, so no page's words hold a version number that goes stale with the next release.

import { execFileSync } from 'node:child_process'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import type { Plugin } from 'vite'

// RELEASE_TAG is a published release's tag: vX.Y.Z, without the -rc.N, -beta.N or other suffix a prerelease carries.
export const RELEASE_TAG = /^v(\d+)\.(\d+)\.(\d+)$/

// DEV_RELEASE_VERSION is what a dev server shows when the clone holds no release tag, such as a shallow clone; it is plainly not a real version.
export const DEV_RELEASE_VERSION = 'vX.Y.Z'

// LEGACY_INDEX_VERSION matches a hard-coded version in an older tag's docs/<lang>/index.md (such as v0.3.0 carrying v0.1.0), so building an earlier tag replaces it with the tag's own version.
const LEGACY_INDEX_VERSION = /(NSGo Game\s+`)v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(`)/g

// latestRelease returns the highest release tag among tags, by version rather than by name, or undefined when none is a release.
export function latestRelease(tags: readonly string[]): string | undefined {
  let best: { tag: string; parts: number[] } | undefined
  for (const tag of tags) {
    const match = RELEASE_TAG.exec(tag.trim())
    if (!match) continue
    const parts = match.slice(1).map(Number)
    if (!best || compare(parts, best.parts) > 0) best = { tag: tag.trim(), parts }
  }
  return best?.tag
}

function compare(a: number[], b: number[]): number {
  for (let i = 0; i < a.length; i++) {
    const d = a[i]! - b[i]!
    if (d !== 0) return d
  }
  return 0
}

// gitTags lists the tags of the repository at dir, or none when git or the repository is missing.
export function gitTags(dir: string): string[] {
  try {
    return execFileSync('git', ['tag', '--list', 'v*'], { cwd: dir, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).split('\n').filter(Boolean)
  } catch {
    return []
  }
}

// releaseVersion is the version the site shows. A production build without a release tag fails, since it would otherwise publish a wrong number; the CI checkout fetches the tags for it. A dev server falls back to DEV_RELEASE_VERSION.
export function releaseVersion(tags: readonly string[], production: boolean): string {
  const tag = latestRelease(tags)
  if (tag) return tag
  if (production) throw new Error('website: no release tag (vX.Y.Z) in the repository, so the site cannot name the latest release. Fetch the tags (git fetch --tags, or fetch-tags in actions/checkout) and build again.')
  return DEV_RELEASE_VERSION
}

// isUnreleasedEnv reports whether the build is for the unreleased /next/ site from main.
export function isUnreleasedEnv(env: NodeJS.ProcessEnv = process.env): boolean {
  const raw = (env.SITE_UNRELEASED ?? '').trim().toLowerCase()
  return raw === '1' || raw === 'true'
}

// resolveSiteVersion returns the latest release tag, the version this build documents (a tag or "main"), and whether this build is the unreleased /next/ site.
export function resolveSiteVersion(
  tags: readonly string[],
  production: boolean,
  env: NodeJS.ProcessEnv = process.env,
): { release: string; version: string; unreleased: boolean } {
  const release = releaseVersion(tags, production)
  const unreleased = isUnreleasedEnv(env)
  const explicit = (env.SITE_VERSION ?? '').trim()
  return { release, version: explicit || (unreleased ? 'main' : release), unreleased }
}

// resolveContentRoot returns the repository directory whose docs, examples and Go packages the build reads: SITE_CONTENT_DIR when set (such as a checked-out release tag), or the repository root above websiteRoot.
export function resolveContentRoot(websiteRoot: string, env: NodeJS.ProcessEnv = process.env): string {
  const explicit = (env.SITE_CONTENT_DIR ?? '').trim()
  return explicit ? path.resolve(explicit) : path.resolve(websiteRoot, '../..')
}

// injectDocVersion replaces the {version} placeholder (and legacy hard-coded release versions in older tags' index pages) with the version this build documents.
export function injectDocVersion(slug: string, source: string, version: string): string {
  if (slug !== 'index') return source
  return source.replaceAll('{version}', version).replace(LEGACY_INDEX_VERSION, `$1${version}$2`)
}

// releaseVersionDefine defines __RELEASE_VERSION__, __SITE_VERSION__, __SITE_UNRELEASED__ and __SITE_ROOT_BASE__ for the site's code; `vite build` requires a release tag, `vite dev` falls back.
export function releaseVersionDefine({ rootBase = '/' }: { rootBase?: string } = {}): Plugin {
  return {
    name: 'nsgo-release-version',
    config(_, { command }) {
      // URL.pathname is not a filesystem path on Windows (`/C:/...`); convert the file URL so git receives a native cwd on every platform.
      const repo = fileURLToPath(new URL('../../../', import.meta.url))
      const info = resolveSiteVersion(gitTags(repo), command === 'build')
      return {
        define: {
          __RELEASE_VERSION__: JSON.stringify(info.release),
          __SITE_VERSION__: JSON.stringify(info.version),
          __SITE_UNRELEASED__: JSON.stringify(info.unreleased),
          __SITE_ROOT_BASE__: JSON.stringify(rootBase),
        },
      }
    },
  }
}
