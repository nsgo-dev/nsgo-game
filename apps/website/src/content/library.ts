// The plugins page's entries: the library index's Go plugins and packs as one list, with the command that installs each, and the filter the page applies to them.

import { GITHUB_URL } from '../links'
import type { LibraryIndex, LibraryMetadata, PackKind } from './types'

// The kinds the page filters by, in the order it shows them; a Go plugin is of kind plugin, as an editor plugin pack is.
export const ENTRY_KINDS: readonly PackKind[] = ['plugin', 'asset', 'template']

export interface LibraryEntry extends LibraryMetadata {
  // key is unique on the page: a Go plugin and a pack may share a name.
  key: string
  name: string
  kind: PackKind
  // goPlugin tells a Go plugin, installed by game plugin add, from a pack, installed by game library install.
  goPlugin: boolean
  version: string
  description: string
  license: string
  // module is a Go plugin's module path.
  module?: string
  // engine is a Go plugin's constraint on the engine's version.
  engine?: string
  // source is where the entry's files or code are published.
  source: string
  install: string
}

// libraryEntries lists the index's Go plugins and packs together, sorted by name, as game library list sorts them.
export function libraryEntries(index: LibraryIndex): LibraryEntry[] {
  const plugins: LibraryEntry[] = index.plugins.map((p) => ({
    key: `plugin:${p.name}`,
    name: p.name,
    kind: 'plugin',
    goPlugin: true,
    version: p.version,
    description: p.description,
    license: p.license,
    module: p.module,
    engine: p.engine,
    source: `https://pkg.go.dev/${p.module}`,
    install: `go tool game plugin add ${p.module}`,
    ...metadata(p),
  }))
  const packs: LibraryEntry[] = index.packs.map((p) => ({
    key: `pack:${p.name}`,
    name: p.name,
    kind: p.kind,
    goPlugin: false,
    version: p.packVersion,
    description: p.description,
    license: p.license,
    source: /^https?:\/\//.test(p.source) ? p.source : `${GITHUB_URL}/tree/main/library/${p.source}`,
    install: `go tool game library install ${p.name}`,
    ...metadata(p),
  }))
  return [...plugins, ...packs].sort((a, b) => a.name.localeCompare(b.name) || Number(b.goPlugin) - Number(a.goPlugin))
}

function metadata(e: LibraryMetadata): LibraryMetadata {
  return { tags: e.tags, authors: e.authors, ...(e.homepage ? { homepage: e.homepage } : {}), ...(e.icon ? { icon: e.icon } : {}), screenshots: e.screenshots }
}

// matchesQuery reports whether an entry's name, module, description and tags together hold every word of query, ignoring case, as game library list matches them. An empty query matches every entry.
export function matchesQuery(entry: LibraryEntry, query: string): boolean {
  const text = [entry.name, entry.module ?? '', entry.description, ...entry.tags].join(' ').toLowerCase()
  return query
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((word) => text.includes(word))
}

// filterEntries keeps the entries of kind, or of every kind for 'all', that match query.
export function filterEntries(entries: readonly LibraryEntry[], kind: PackKind | 'all', query: string): LibraryEntry[] {
  return entries.filter((e) => (kind === 'all' || e.kind === kind) && matchesQuery(e, query))
}
