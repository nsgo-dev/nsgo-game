// Pure state helpers for the playground's iframe lifecycle and share links.
// The browser page owns the actual iframe. Keeping the contract here makes a
// restart a deterministic new run and keeps a selected source file in links.

export interface PlaygroundRunState {
  run: number
}

export const initialPlaygroundRunState = (): PlaygroundRunState => ({ run: 0 })

export const startPlaygroundRun = (state: PlaygroundRunState): PlaygroundRunState => ({
  run: state.run === 0 ? 1 : state.run,
})

export const restartPlaygroundRun = (state: PlaygroundRunState): PlaygroundRunState => ({ run: state.run + 1 })

export const playgroundShareURL = (pageURL: string, file?: string): string => {
  const url = new URL(pageURL)
  url.hash = file ? encodeURIComponent(file) : ''
  return url.toString()
}
