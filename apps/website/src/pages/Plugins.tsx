import { useState } from 'react'
import { library } from 'virtual:library'
import { CopyCommand } from '../components/CopyCommand'
import { ENTRY_KINDS, type LibraryEntry, filterEntries, libraryEntries } from '../content/library'
import type { PackKind } from '../content/types'
import { copies } from '../copy'
import { type Lang, pageHead, useLang } from '../i18n'

const ENTRIES = libraryEntries(library)

export const pluginsHead = (lang: Lang) => {
  const copy = copies[lang]
  return pageHead(lang, 'plugins/', `${copy.plugins.title} — NSGo Game`, copy.plugins.lead)
}

// The plugins page: the shared library's Go plugins and packs, from library/index.yaml at build time, with a kind filter, a search and each one's install command.
export function Plugins() {
  const lang = useLang()
  const copy = copies[lang]
  const words = copy.plugins
  const [kind, setKind] = useState<PackKind | 'all'>('all')
  const [query, setQuery] = useState('')
  const matching = filterEntries(ENTRIES, 'all', query)
  const shown = filterEntries(matching, kind, '')
  const filters: { key: PackKind | 'all'; name: string; n: number }[] = [
    { key: 'all', name: words.all, n: matching.length },
    ...ENTRY_KINDS.map((key) => ({ key, name: words.kinds[key], n: matching.filter((e) => e.kind === key).length })),
  ]
  return (
    <div className="container" data-pagefind-body>
      <header className="page-hero rise">
        <span className="px sprite-crystal" aria-hidden="true" />
        <h1 className="display-1">{words.title}</h1>
        <p>{words.lead}</p>
      </header>
      <section className="catalog" aria-label={copy.nav.plugins}>
        <div className="catalog__bar">
          <div className="catalog__filters" role="group" aria-label={copy.nav.plugins}>
            {filters.map((f) => (
              <button key={f.key} type="button" className="catalog__filter" aria-pressed={f.key === kind} onClick={() => setKind(f.key)}>
                {f.name}
                <span>{f.n}</span>
              </button>
            ))}
          </div>
          <label className="catalog__search">
            <span className="sr-only">{words.search}</span>
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="11" cy="11" r="7" />
              <path d="M20 20l-3.5-3.5" />
            </svg>
            <input type="search" value={query} placeholder={words.search} onChange={(event) => setQuery(event.target.value)} />
          </label>
        </div>
        {shown.length === 0 ? (
          <p className="catalog__empty" role="status">
            {words.noMatch}
          </p>
        ) : (
          <ul className="catalog__grid">
            {shown.map((entry) => (
              <EntryCard key={entry.key} entry={entry} lang={lang} />
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}

function EntryCard({ entry, lang }: { entry: LibraryEntry; lang: Lang }) {
  const words = copies[lang].plugins
  return (
    <li className="package-card library-card">
      <div className="library-card__head">
        {entry.icon ? (
          <img className="library-card__icon" src={entry.icon} alt="" width={44} height={44} loading="lazy" decoding="async" />
        ) : (
          <span className="library-card__icon library-card__icon--none" aria-hidden="true">
            {entry.name.charAt(0)}
          </span>
        )}
        <div className="library-card__title">
          <span className="package-card__name" data-pagefind-weight="8">
            {entry.name}
          </span>
          <span className="library-card__version">{entry.version}</span>
        </div>
        <span className={`category library-card__kind--${entry.kind}`}>{words.kind[entry.kind]}</span>
      </div>
      <p className="package-card__desc">{entry.description}</p>
      {entry.authors.length > 0 && <p className="library-card__authors">{words.authors.replace('{names}', entry.authors.join(', '))}</p>}
      <ul className="chips">
        <li>{entry.license}</li>
        {entry.engine && (
          <li>
            game <code>{entry.engine}</code>
          </li>
        )}
        {entry.tags.map((tag) => (
          <li key={tag}>{tag}</li>
        ))}
      </ul>
      {entry.screenshots.length > 0 && (
        <ul className="library-card__shots" aria-label={words.screenshots}>
          {entry.screenshots.map((shot) => (
            <li key={shot}>
              <a href={shot} target="_blank" rel="noopener noreferrer">
                <img src={shot} alt="" width={160} height={90} loading="lazy" decoding="async" />
              </a>
            </li>
          ))}
        </ul>
      )}
      <CopyCommand command={entry.install} />
      <div className="package-card__foot">
        {entry.module && <code className="package-card__path">{entry.module}</code>}
        <span className="package-card__links">
          {entry.homepage && (
            <a href={entry.homepage} target="_blank" rel="noopener noreferrer">
              {words.homepage}
            </a>
          )}
          <a href={entry.source} target="_blank" rel="noopener noreferrer">
            {words.source}
          </a>
        </span>
      </div>
    </li>
  )
}
