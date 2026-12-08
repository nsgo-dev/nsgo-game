import { type KeyboardEvent, useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react'
import { examples, sources } from 'virtual:playground'
import { CopyCommand } from '../components/CopyCommand'
import { Icon } from '../components/Icon'
import { LocaleLink } from '../components/LocaleLink'
import { PLAYGROUND_BUILDS, type PlaygroundId, playgroundEntry } from '../content/playground'
import { SHOWCASE_ENTRIES, type ShowcaseEntry } from '../content/showcase'
import type { PlaygroundExample, PlaygroundFile, PlaygroundSource } from '../content/types'
import { type Copy, copies } from '../copy'
import { type Lang, pageHead, useLang } from '../i18n'
import { GITHUB_URL } from '../links'
import {
  createMobilePlayState,
  enterMobilePlay,
  exitStageFullscreen,
  fullscreenElementOf,
  hintKind,
  isMobilePlayActive,
  lockFrameTouch,
  lockPageScroll,
  mobilePlayReducer,
  readCoarsePointer,
  readScreenOrientation,
  shouldLockPageScroll,
  shouldShowRotatePrompt,
  tryUnlockOrientation,
} from './playgroundMobile'
import {
  OVERLAY_POST_TYPE,
  type OverlayHostWindow,
  parsePlaygroundStatusMessage,
  playgroundOverlayUrl,
  registerPlaygroundOverlay,
  statusErrorToLoadError,
} from './playgroundOverlay'
import { buildPlaygroundShareURL, decodePlaygroundShareHash, diffEditableFiles } from './playgroundShare'
import { initialPlaygroundRunState, playgroundShareURL } from './playgroundState'
import { formatLoadError, type PlaygroundLoadError, validatePlaygroundYAML } from './playgroundValidate'

// The playground runs each example's prebuilt web target in a same-origin frame beside its files.
// Editable YAML files (vars.yaml, game.yaml, controls.touch.yaml) are validated against their
// published JSON Schemas in the browser, delivered into the frame through an overlay before
// startup, and shareable via compressed URL fragments. Editing Go code still uses the local dev server.

type PlaygroundCopy = Copy['playground']

export function findPlaygroundExample(id: string): PlaygroundExample | undefined {
  return examples.find((example) => example.id === id)
}

// An example's title and description are its showcase entry's.
function entryOf(id: PlaygroundId): ShowcaseEntry {
  const entry = SHOWCASE_ENTRIES.find((e) => e.id === id)
  if (!entry) throw new Error(`playground: ${id} has no showcase entry`)
  return entry
}

export const playgroundHead = (lang: Lang) => pageHead(lang, 'playground/', copies[lang].playground.title, copies[lang].playground.description)

export function playgroundExampleHead(lang: Lang, id: PlaygroundId | undefined) {
  if (!id) return {}
  const entry = entryOf(id)
  return pageHead(lang, `playground/${id}/`, copies[lang].playground.exampleTitle(entry.title[lang]), entry.description[lang])
}

// buildUrl is the address of an example's web build, the page nsgo build wrote for it.
const buildUrl = (id: PlaygroundId) => `${import.meta.env.BASE_URL}${PLAYGROUND_BUILDS}/${id}/`

const sourceUrl = (id: PlaygroundId, file: string) => `${GITHUB_URL}/blob/main/examples/${id}/${file}`

const totalLines = (example: PlaygroundExample) => example.files.reduce((sum, file) => sum + file.lines, 0)

function recordsEqual(a: Record<string, string>, b: Record<string, string>): boolean {
  const keysA = Object.keys(a)
  const keysB = Object.keys(b)
  if (keysA.length !== keysB.length) return false
  for (const k of keysA) {
    if (!Object.hasOwn(b, k) || a[k] !== b[k]) return false
  }
  return true
}

export function PlaygroundIndex() {
  const lang = useLang()
  const copy = copies[lang].playground
  return (
    <div className="container playground">
      <header className="page-head">
        <h1>{copy.heading}</h1>
        <p>{copy.intro}</p>
      </header>
      <ol className="showcase-grid playground-grid" aria-label={copy.examples}>
        {examples.map((example) => {
          const entry = entryOf(example.id)
          return (
            <li key={example.id} className="showcase-card hud">
              <div className="showcase-card__top">
                <span className="hud-label">{copy.files(example.files.length)}</span>
                <span className="chip chip--cleared">Web</span>
              </div>
              <h2>
                <LocaleLink page="playgroundExample" example={example.id} lang={lang}>
                  {entry.title[lang]}
                </LocaleLink>
              </h2>
              <p className="showcase-card__desc">{entry.description[lang]}</p>
              <ul className="showcase-card__tags">
                {entry.tags.map((tag) => (
                  <li key={tag}>{tag}</li>
                ))}
              </ul>
              <div className="showcase-card__foot">
                <span className="showcase-card__meta">{copy.lines(totalLines(example))}</span>
                <div className="showcase-card__links">
                  <LocaleLink page="playgroundExample" example={example.id} lang={lang}>
                    {copy.open}
                    <Icon name="arrow" size={12} />
                  </LocaleLink>
                </div>
              </div>
            </li>
          )
        })}
      </ol>
    </div>
  )
}

export function PlaygroundExamplePage({ example }: { example: PlaygroundExample }) {
  const lang = useLang()
  const copy = copies[lang].playground
  const entry = entryOf(example.id)
  const name = entry.title[lang]
  return (
    <div className="container playground">
      <nav className="playground__examples" aria-label={copy.examples}>
        <LocaleLink page="playground" lang={lang} className="playground__home" activeOptions={{ exact: true }}>
          {copy.heading}
        </LocaleLink>
        {examples.map((other) => (
          <LocaleLink key={other.id} page="playgroundExample" example={other.id} lang={lang} activeProps={{ 'aria-current': 'page' }}>
            {entryOf(other.id).title[lang]}
          </LocaleLink>
        ))}
      </nav>
      <header className="page-head">
        <h1>{name}</h1>
        <p>{entry.description[lang]}</p>
      </header>
      {/* Keyed by the example, so moving to another resets the run, edits, and selected tab cleanly. */}
      <PlaygroundWorkspace key={example.id} example={example} name={name} copy={copy} />
      <section className="playground__local" aria-labelledby="playground-local-title">
        <h2 id="playground-local-title">{copy.local.title}</h2>
        <p>{copy.local.body}</p>
        <div className="playground__commands">
          <CopyCommand command={`git clone ${GITHUB_URL}.git`} />
          <CopyCommand command={`cd game/examples/${example.id}`} />
          <CopyCommand command="go tool nsgo dev -target web" />
        </div>
      </section>
    </div>
  )
}

function PlaygroundWorkspace({ example, name, copy }: { example: PlaygroundExample; name: string; copy: PlaygroundCopy }) {
  const [source, setSource] = useState<PlaygroundSource | null>(null)
  const [defaults, setDefaults] = useState<Record<string, string>>({})
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const [selected, setSelected] = useState(0)
  const [runState, setRunState] = useState(initialPlaygroundRunState)
  const [activeToken, setActiveToken] = useState<string | null>(null)
  const [appliedEdits, setAppliedEdits] = useState<Record<string, string>>({})
  const [errors, setErrors] = useState<PlaygroundLoadError[]>([])
  const [shareNotice, setShareNotice] = useState<'invalid' | 'too-large' | null>(null)
  const [shareCopied, setShareCopied] = useState(false)
  const [jumpTarget, setJumpTarget] = useState<{ file: string; line: number; seq: number } | null>(null)
  const frameRef = useRef<HTMLIFrameElement>(null)
  const copyTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  const editableFiles = useMemo(() => example.files.filter((f) => f.editable && f.schema), [example.files])
  const editableNameSet = useMemo(() => new Set(editableFiles.map((f) => f.name)), [editableFiles])

  // Load example sources and restore any shared YAML edits from the URL fragment.
  useEffect(() => {
    let live = true
    void Promise.all([sources[example.id](), decodePlaygroundShareHash(window.location.hash, editableNameSet)]).then(([loaded, decoded]) => {
      if (!live) return
      const defs: Record<string, string> = {}
      for (const file of loaded.files) {
        if (file.editable && typeof file.text === 'string') defs[file.name] = file.text
      }
      const nextDrafts: Record<string, string> = { ...defs }
      if (decoded.ok) {
        for (const [fname, content] of Object.entries(decoded.edits)) {
          if (Object.hasOwn(defs, fname)) nextDrafts[fname] = content
        }
        setShareNotice(null)
      } else {
        setShareNotice(decoded.error)
      }
      setSource(loaded)
      setDefaults(defs)
      setDrafts(nextDrafts)
      if (decoded.file) {
        const idx = example.files.findIndex((f) => f.name === decoded.file)
        if (idx >= 0) setSelected(idx)
      }
    })
    return () => {
      live = false
      if (copyTimer.current) clearTimeout(copyTimer.current)
    }
  }, [example.id, example.files, editableNameSet])

  // Listen for runtime overlay status/errors posted back from the same-origin iframe.
  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      if (event.origin !== window.location.origin) return
      if (!frameRef.current || event.source !== frameRef.current.contentWindow) return
      const status = parsePlaygroundStatusMessage(event.data, example.id, activeToken)
      if (!status) return
      if (status.error) {
        const loadErr = statusErrorToLoadError(status.error)
        setErrors([loadErr])
      }
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [example.id, activeToken])

  const currentEdits = useMemo(() => diffEditableFiles(defaults, drafts), [defaults, drafts])
  const editedFileSet = useMemo(() => new Set(Object.keys(currentEdits)), [currentEdits])
  const hasEdits = editedFileSet.size > 0
  const hasPendingEdits = runState.run > 0 && !recordsEqual(currentEdits, appliedEdits)
  const hasActiveCustomYAML = runState.run > 0 && Object.keys(appliedEdits).length > 0

  const syncHash = useCallback(
    (fileName: string | undefined, edits: Record<string, string>) => {
      if (Object.keys(edits).length === 0) {
        window.history.replaceState(window.history.state, '', playgroundShareURL(window.location.href, fileName))
        return
      }
      void buildPlaygroundShareURL(window.location.href, fileName, edits)
        .then((nextUrl) => {
          window.history.replaceState(window.history.state, '', nextUrl)
        })
        .catch(() => {
          setShareNotice('too-large')
        })
    },
    [],
  )

  const selectTab = useCallback(
    (index: number) => {
      setSelected(index)
      const file = example.files[index]
      if (file) syncHash(file.name, currentEdits)
    },
    [example.files, currentEdits, syncHash],
  )

  const updateDraft = useCallback((fileName: string, nextText: string) => {
    setDrafts((prev) => ({ ...prev, [fileName]: nextText }))
    setErrors((prev) => prev.filter((e) => e.file !== fileName))
  }, [])

  const validateAllEditable = useCallback((): PlaygroundLoadError[] => {
    const allErrors: PlaygroundLoadError[] = []
    for (const file of editableFiles) {
      if (!file.schema) continue
      const hasDraft = Object.hasOwn(drafts, file.name)
      const hasDefault = Object.hasOwn(defaults, file.name)
      if (!hasDraft && !hasDefault) continue
      const text = hasDraft ? drafts[file.name]! : defaults[file.name]!
      const fileErrors = validatePlaygroundYAML(file.name, file.schema, text)
      allErrors.push(...fileErrors)
    }
    return allErrors
  }, [editableFiles, drafts, defaults])

  const runWithEdits = useCallback(
    (mode: 'start' | 'restart'): boolean => {
      const found = validateAllEditable()
      if (found.length > 0) {
        setErrors(found)
        const first = found[0]!
        const errTab = example.files.findIndex((f) => f.name === first.file)
        if (errTab >= 0) setSelected(errTab)
        if (first.line > 0) setJumpTarget({ file: first.file, line: first.line, seq: Date.now() })
        return false
      }

      setErrors([])
      setShareNotice(null)
      const diff = diffEditableFiles(defaults, drafts)
      const nextRun = runState.run === 0 && mode === 'start' ? 1 : runState.run + 1
      const { token } = registerPlaygroundOverlay(window as OverlayHostWindow, example.id, nextRun, diff)
      setActiveToken(token)
      setAppliedEdits(diff)
      setRunState({ run: nextRun })
      syncHash(example.files[selected]?.name, diff)
      return true
    },
    [validateAllEditable, defaults, drafts, runState.run, example.id, example.files, selected, syncHash],
  )

  const resetEdits = useCallback(() => {
    setDrafts({ ...defaults })
    setErrors([])
    setShareNotice(null)
    syncHash(example.files[selected]?.name, {})
  }, [defaults, example.files, selected, syncHash])

  const shareLink = useCallback(() => {
    const fileName = example.files[selected]?.name
    void buildPlaygroundShareURL(window.location.href, fileName, currentEdits)
      .then(async (shareUrl) => {
        setShareNotice(null)
        window.history.replaceState(window.history.state, '', shareUrl)
        try {
          await navigator.clipboard?.writeText(shareUrl)
        } catch {
          // Clipboard permission may be unavailable in headless contexts; URL bar is still updated.
        }
        setShareCopied(true)
        if (copyTimer.current) clearTimeout(copyTimer.current)
        copyTimer.current = setTimeout(() => setShareCopied(false), 1800)
      })
      .catch(() => {
        setShareNotice('too-large')
      })
  }, [example.files, selected, currentEdits])

  const jumpToError = useCallback(
    (err: PlaygroundLoadError) => {
      const idx = example.files.findIndex((f) => f.name === err.file)
      if (idx >= 0) setSelected(idx)
      if (err.line > 0) setJumpTarget({ file: err.file, line: err.line, seq: Date.now() })
    },
    [example.files],
  )

  const onOverlayFrameLoaded = useCallback(() => {
    if (!activeToken || !frameRef.current?.contentWindow) return
    try {
      frameRef.current.contentWindow.postMessage(
        { type: OVERLAY_POST_TYPE, version: 1, token: activeToken, example: example.id, files: appliedEdits },
        window.location.origin,
      )
    } catch {
      // Ignore postMessage failures if iframe navigated away.
    }
  }, [activeToken, example.id, appliedEdits])

  return (
    <div className="playground__body">
      <Stage
        example={example}
        name={name}
        copy={copy}
        run={runState.run}
        frameRef={frameRef}
        activeToken={activeToken}
        hasActiveCustomYAML={hasActiveCustomYAML}
        hasPendingEdits={hasPendingEdits}
        onRunStart={() => runWithEdits('start')}
        onRestart={() => runWithEdits('restart')}
        onFrameLoaded={onOverlayFrameLoaded}
      />
      <SourcePane
        example={example}
        source={source}
        drafts={drafts}
        selected={selected}
        editedFileSet={editedFileSet}
        errors={errors}
        run={runState.run}
        hasEdits={hasEdits}
        hasPendingEdits={hasPendingEdits}
        shareNotice={shareNotice}
        shareCopied={shareCopied}
        jumpTarget={jumpTarget}
        copy={copy}
        onSelect={selectTab}
        onEdit={updateDraft}
        onRun={() => runWithEdits(runState.run === 0 ? 'start' : 'restart')}
        onReset={resetEdits}
        onShare={shareLink}
        onJumpToError={jumpToError}
      />
    </div>
  )
}

// Stage loads the game only when asked, since its WebAssembly is megabytes, and restarts it by loading its frame again with the active overlay token.
function Stage({
  example,
  name,
  copy,
  run,
  frameRef,
  activeToken,
  hasActiveCustomYAML,
  hasPendingEdits,
  onRunStart,
  onRestart,
  onFrameLoaded,
}: {
  example: PlaygroundExample
  name: string
  copy: PlaygroundCopy
  run: number
  frameRef: React.RefObject<HTMLIFrameElement | null>
  activeToken: string | null
  hasActiveCustomYAML: boolean
  hasPendingEdits: boolean
  onRunStart: () => boolean
  onRestart: () => boolean
  onFrameLoaded: () => void
}) {
  const orientation = playgroundEntry(example.id).orientation
  const [mobile, dispatch] = useReducer(mobilePlayReducer, orientation, (pref) => createMobilePlayState(pref))
  const stage = useRef<HTMLElement>(null)
  const frameTouchUnlock = useRef<(() => void) | null>(null)
  const baseUrl = buildUrl(example.id)
  const url = playgroundOverlayUrl(baseUrl, activeToken)
  const megabytes = (example.wasm / 1_000_000).toFixed(1)
  const active = isMobilePlayActive(mobile)
  const showRotate = shouldShowRotatePrompt(mobile)
  const hint = hintKind(mobile)

  // A game reads the keyboard only while its frame has the focus.
  const focus = useCallback(() => {
    frameRef.current?.focus()
    frameRef.current?.contentWindow?.focus()
  }, [frameRef])

  const applyFrameTouchLock = useCallback(() => {
    frameTouchUnlock.current?.()
    frameTouchUnlock.current = active ? lockFrameTouch(frameRef.current?.contentDocument) : null
  }, [active, frameRef])

  const onFrameLoad = useCallback(() => {
    focus()
    applyFrameTouchLock()
    onFrameLoaded()
  }, [focus, applyFrameTouchLock, onFrameLoaded])

  const startInline = () => {
    if (!onRunStart()) return
    dispatch({ type: 'started' })
  }

  const enterPlay = () => {
    if (!onRunStart()) return
    void enterMobilePlay(stage.current, document, window.screen, orientation).then(({ mode, orientationLocked }) => {
      dispatch({ type: 'enteredMode', mode, orientationLocked })
    })
  }

  const exitPlay = useCallback(() => {
    tryUnlockOrientation(window.screen)
    void exitStageFullscreen(document)
    dispatch({ type: 'exitedMode' })
  }, [])

  // Track coarse pointer and screen orientation on the client.
  useEffect(() => {
    const syncCoarse = () => dispatch({ type: 'coarseChanged', coarse: readCoarsePointer(window) })
    const syncOrientation = () => dispatch({ type: 'screenOrientationChanged', screenOrientation: readScreenOrientation(window) })
    syncCoarse()
    syncOrientation()
    const coarseQuery = typeof window.matchMedia === 'function' ? window.matchMedia('(pointer: coarse)') : undefined
    const landscapeQuery = typeof window.matchMedia === 'function' ? window.matchMedia('(orientation: landscape)') : undefined
    coarseQuery?.addEventListener?.('change', syncCoarse)
    landscapeQuery?.addEventListener?.('change', syncOrientation)
    window.addEventListener('resize', syncOrientation)
    window.addEventListener('orientationchange', syncOrientation)
    window.screen?.orientation?.addEventListener?.('change', syncOrientation)
    return () => {
      coarseQuery?.removeEventListener?.('change', syncCoarse)
      landscapeQuery?.removeEventListener?.('change', syncOrientation)
      window.removeEventListener('resize', syncOrientation)
      window.removeEventListener('orientationchange', syncOrientation)
      window.screen?.orientation?.removeEventListener?.('change', syncOrientation)
    }
  }, [])

  // Sync state when the user exits native fullscreen via the browser or back gesture.
  useEffect(() => {
    const onFullscreenChange = () => {
      if (mobile.mode === 'fullscreen' && fullscreenElementOf(document) !== stage.current) {
        tryUnlockOrientation(window.screen)
        dispatch({ type: 'exitedMode' })
      }
    }
    document.addEventListener('fullscreenchange', onFullscreenChange)
    document.addEventListener('webkitfullscreenchange', onFullscreenChange)
    return () => {
      document.removeEventListener('fullscreenchange', onFullscreenChange)
      document.removeEventListener('webkitfullscreenchange', onFullscreenChange)
    }
  }, [mobile.mode])

  // Escape leaves the fixed-viewport fallback overlay.
  useEffect(() => {
    if (mobile.mode !== 'overlay') return
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Escape') exitPlay()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [mobile.mode, exitPlay])

  // Lock page scroll while mobile play mode is active.
  useEffect(() => {
    if (!shouldLockPageScroll(mobile)) return
    return lockPageScroll(document, window)
  }, [mobile])

  // Lock touch-action and overscroll inside the same-origin iframe while playing on mobile.
  useEffect(() => {
    applyFrameTouchLock()
    return () => {
      frameTouchUnlock.current?.()
      frameTouchUnlock.current = null
    }
  }, [applyFrameTouchLock])

  // Release fullscreen and orientation lock if the page unmounts while playing.
  useEffect(() => {
    return () => {
      tryUnlockOrientation(window.screen)
      void exitStageFullscreen(document)
    }
  }, [])

  const stageClasses = [
    'playground__stage',
    'hud',
    mobile.coarse ? 'playground__stage--coarse' : '',
    active ? 'playground__stage--mobile' : '',
    mobile.mode === 'overlay' ? 'playground__stage--overlay' : '',
    mobile.mode === 'fullscreen' ? 'playground__stage--fullscreen' : '',
  ]
    .filter(Boolean)
    .join(' ')

  return (
    <section ref={stage} className={stageClasses} aria-label={name} data-play-mode={mobile.mode} data-orientation={orientation} data-run={run}>
      {active && (
        <div className="playground__mobile-bar">
          <span className="playground__mobile-title">{name}</span>
          <div className="playground__mobile-actions">
            {run > 0 && (
              <button type="button" className="btn btn--secondary playground__mobile-btn" onClick={() => onRestart()}>
                {copy.restart}
              </button>
            )}
            <button type="button" className="btn btn--secondary playground__mobile-btn" onClick={exitPlay}>
              <Icon name="close" size={14} />
              {copy.exitFullscreen}
            </button>
          </div>
        </div>
      )}
      <div className="playground__screen">
        {run > 0 ? (
          <iframe key={run} ref={frameRef} className="playground__frame" src={url} title={copy.running(name)} allow="autoplay; fullscreen; gamepad" onLoad={onFrameLoad} />
        ) : example.built ? (
          <div className="playground__poster">
            {mobile.coarse ? (
              <div className="playground__poster-actions">
                <button type="button" className="btn btn--primary btn--large" onClick={enterPlay}>
                  <Icon name="maximize" size={14} />
                  {copy.playFullscreen}
                </button>
                <button type="button" className="btn btn--secondary" onClick={startInline}>
                  <Icon name="play" size={14} />
                  {copy.run}
                </button>
              </div>
            ) : (
              <button type="button" className="btn btn--primary btn--large" onClick={startInline}>
                <Icon name="play" size={14} />
                {copy.run}
              </button>
            )}
            <span className="playground__size">{copy.download(megabytes)}</span>
          </div>
        ) : (
          <div className="playground__poster">
            <p>{copy.notBuilt}</p>
            <CopyCommand command={`bun run --cwd apps/website playground ${example.id}`} />
          </div>
        )}
        {showRotate && (
          <div className="playground__rotate" role="status" aria-live="polite">
            <Icon name="rotate" size={32} className={`playground__rotate-icon playground__rotate-icon--${orientation}`} />
            <p className="playground__rotate-text">{orientation === 'portrait' ? copy.rotatePortrait : copy.rotateLandscape}</p>
            <button type="button" className="btn btn--secondary playground__mobile-btn" onClick={() => dispatch({ type: 'dismissedRotate' })}>
              {copy.continueAnyway}
            </button>
          </div>
        )}
      </div>
      <div className="playground__bar">
        <span className="playground__hint">
          {hasPendingEdits ? copy.pendingChanges : hasActiveCustomYAML ? copy.customActive : hint === 'touch' ? copy.touchHint : hint === 'keyboard' ? copy.focus : ''}
        </span>
        <div className="playground__actions">
          {mobile.coarse && example.built && (
            <button type="button" className="btn btn--primary" onClick={enterPlay}>
              <Icon name="maximize" size={14} />
              {copy.playFullscreen}
            </button>
          )}
          {run > 0 && (
            <button type="button" className={hasPendingEdits ? 'btn btn--primary' : 'btn btn--secondary'} onClick={() => onRestart()}>
              {hasPendingEdits ? copy.applyAndRun : copy.restart}
            </button>
          )}
          {example.built && (
            <a className="btn btn--secondary" href={url} target="_blank" rel="noopener">
              {copy.newTab}
              <Icon name="external" size={14} />
            </a>
          )}
        </div>
      </div>
    </section>
  )
}

function SourcePane({
  example,
  source,
  drafts,
  selected,
  editedFileSet,
  errors,
  run,
  hasEdits,
  hasPendingEdits,
  shareNotice,
  shareCopied,
  jumpTarget,
  copy,
  onSelect,
  onEdit,
  onRun,
  onReset,
  onShare,
  onJumpToError,
}: {
  example: PlaygroundExample
  source: PlaygroundSource | null
  drafts: Record<string, string>
  selected: number
  editedFileSet: ReadonlySet<string>
  errors: PlaygroundLoadError[]
  run: number
  hasEdits: boolean
  hasPendingEdits: boolean
  shareNotice: 'invalid' | 'too-large' | null
  shareCopied: boolean
  jumpTarget: { file: string; line: number; seq: number } | null
  copy: PlaygroundCopy
  onSelect: (index: number) => void
  onEdit: (fileName: string, text: string) => void
  onRun: () => boolean
  onReset: () => void
  onShare: () => void
  onJumpToError: (err: PlaygroundLoadError) => void
}) {
  const tabs = useRef<(HTMLButtonElement | null)[]>([])
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const gutterRef = useRef<HTMLDivElement>(null)
  const files = example.files

  const onTabKey = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0
    if (!step) return
    event.preventDefault()
    const next = (selected + step + files.length) % files.length
    onSelect(next)
    tabs.current[next]?.focus()
  }

  const current: PlaygroundFile | undefined = files[selected]
  const loadedFile = source?.files.find((file) => file.name === current?.name)
  const isEditable = Boolean(current?.editable && current?.schema)
  const draftText = current && isEditable ? (Object.hasOwn(drafts, current.name) ? drafts[current.name]! : (loadedFile?.text ?? '')) : ''
  const errorLinesForCurrent = useMemo(() => {
    const set = new Set<number>()
    if (!current) return set
    for (const err of errors) {
      if (err.file === current.name && err.line > 0) set.add(err.line)
    }
    return set
  }, [errors, current])

  // Move cursor and scroll to the requested error line when jumpTarget updates.
  useEffect(() => {
    if (!jumpTarget || !current || jumpTarget.file !== current.name || !isEditable) return
    const el = textareaRef.current
    if (!el) return
    const lines = draftText.split('\n')
    const lineIdx = Math.max(0, Math.min(jumpTarget.line - 1, lines.length - 1))
    let offset = 0
    for (let i = 0; i < lineIdx; i++) offset += lines[i]!.length + 1
    el.focus()
    el.setSelectionRange(offset, offset + (lines[lineIdx]?.length ?? 0))
    const lineHeight = parseFloat(window.getComputedStyle(el).lineHeight) || 20.8
    el.scrollTop = Math.max(0, (lineIdx - 2) * lineHeight)
    if (gutterRef.current) gutterRef.current.scrollTop = el.scrollTop
  }, [jumpTarget, current, isEditable, draftText])

  const onEditorKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
      event.preventDefault()
      onRun()
      return
    }
    if (event.key === 'Tab' && !event.shiftKey && current) {
      event.preventDefault()
      const el = event.currentTarget
      const start = el.selectionStart
      const end = el.selectionEnd
      const next = `${draftText.slice(0, start)}  ${draftText.slice(end)}`
      onEdit(current.name, next)
      requestAnimationFrame(() => {
        el.setSelectionRange(start + 2, start + 2)
      })
    }
  }

  const syncGutterScroll = () => {
    if (gutterRef.current && textareaRef.current) {
      gutterRef.current.scrollTop = textareaRef.current.scrollTop
    }
  }

  const displayLineCount = isEditable && source ? Math.max(1, draftText.split('\n').length) : (current?.lines ?? 0)

  return (
    <section className="editor hud playground__source" aria-label={copy.source}>
      <div className="playground__toolbar">
        <div className="playground__toolbar-meta">
          {current && (
            <span className={`playground__badge ${isEditable ? 'playground__badge--editable' : 'playground__badge--readonly'}`}>
              {isEditable ? copy.editableBadge : copy.readOnlyBadge}
            </span>
          )}
          {hasEdits && <span className="playground__edited-count">{copy.editedStatus(editedFileSet.size)}</span>}
        </div>
        <div className="playground__toolbar-actions">
          {example.built && (
            <button type="button" className="btn btn--primary playground__tool-btn" data-testid="playground-run" onClick={() => onRun()}>
              <Icon name="play" size={12} />
              {run > 0 && hasPendingEdits ? copy.applyAndRun : copy.run}
            </button>
          )}
          <button type="button" className="btn btn--secondary playground__tool-btn" data-testid="playground-share" onClick={onShare}>
            {shareCopied ? copy.shareCopied : copy.share}
          </button>
          {hasEdits && (
            <button type="button" className="btn btn--secondary playground__tool-btn" data-testid="playground-reset" onClick={onReset}>
              {copy.reset}
            </button>
          )}
        </div>
      </div>

      <div className="editor__tabs" role="tablist" aria-label={copy.source} onKeyDown={onTabKey}>
        {files.map((file, index) => {
          const isMod = editedFileSet.has(file.name)
          const hasErr = errors.some((e) => e.file === file.name)
          const tabClass = [
            'editor__tab',
            file.editable ? 'editor__tab--editable' : '',
            isMod ? 'editor__tab--modified' : '',
            hasErr ? 'editor__tab--error' : '',
          ]
            .filter(Boolean)
            .join(' ')
          return (
            <button
              key={file.name}
              ref={(element) => {
                tabs.current[index] = element
              }}
              type="button"
              role="tab"
              id={`file-tab-${index}`}
              className={tabClass}
              aria-selected={index === selected}
              aria-controls="file-panel"
              tabIndex={index === selected ? 0 : -1}
              onClick={() => onSelect(index)}
            >
              {file.name}
              {isMod && <span className="editor__dot" aria-hidden="true" />}
            </button>
          )
        })}
      </div>

      {shareNotice && (
        <div className="playground__notice" role="status" aria-live="polite">
          {shareNotice === 'too-large' ? copy.shareTooLarge : copy.shareInvalid}
        </div>
      )}

      {errors.length > 0 && (
        <div className="playground__errors" role="alert" data-testid="playground-errors">
          <div className="playground__errors-head">
            <strong>{copy.errorTitle}</strong>
            {run > 0 && <span className="playground__errors-kept">{copy.errorKeptRunning}</span>}
          </div>
          <ul className="playground__errors-list">
            {errors.map((err, idx) => (
              <li key={`${err.file}:${err.line}:${err.column}:${idx}`} className="playground__error-item">
                {err.line > 0 && (
                  <button type="button" className="playground__error-loc" onClick={() => onJumpToError(err)}>
                    {`${err.file}:${err.line}`}
                  </button>
                )}
                <span className="playground__error-msg">{formatLoadError(err)}</span>
              </li>
            ))}
          </ul>
        </div>
      )}

      {/* Editable YAML files render as plain text in a textarea (never innerHTML); read-only Go/nsgo.yaml use build-time Shiki HTML. */}
      <div className="editor__panel playground__code" role="tabpanel" id="file-panel" aria-labelledby={`file-tab-${selected}`} aria-busy={!loadedFile} tabIndex={isEditable ? undefined : 0}>
        {!loadedFile ? (
          <p className="playground__loading">{copy.loading}</p>
        ) : isEditable && current ? (
          <div className="playground__editor-wrap">
            <div ref={gutterRef} className="playground__gutter" aria-hidden="true">
              {Array.from({ length: displayLineCount }, (_, i) => {
                const lineNum = i + 1
                return (
                  <span key={lineNum} className={errorLinesForCurrent.has(lineNum) ? 'playground__line-num playground__line-num--error' : 'playground__line-num'}>
                    {lineNum}
                  </span>
                )
              })}
            </div>
            <textarea
              ref={textareaRef}
              className="playground__textarea"
              data-testid="playground-editor"
              aria-label={current.name}
              value={draftText}
              spellCheck={false}
              autoCapitalize="off"
              autoCorrect="off"
              onScroll={syncGutterScroll}
              onKeyDown={onEditorKeyDown}
              onChange={(event) => onEdit(current.name, event.target.value)}
            />
          </div>
        ) : (
          <div dangerouslySetInnerHTML={{ __html: loadedFile.html }} />
        )}
      </div>

      {current && (
        <div className="playground__file">
          <span>
            {copy.lines(displayLineCount)}
            {!isEditable && <span className="playground__readonly-note"> · {copy.readOnlyNotice}</span>}
          </span>
          <a href={sourceUrl(example.id, current.name)} target="_blank" rel="noopener noreferrer">
            {copy.github}
            <Icon name="external" size={12} />
          </a>
        </div>
      )}
    </section>
  )
}
