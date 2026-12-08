### Fixed

- `template/coop2d`: opening a room no longer reads `core.Storage` off the UI goroutine, which raced with rendering under `-race`; `OpenSession` now takes the saved `Resume`, loaded with `LoadResume` on the UI goroutine, and never touches the store, and a session whose saved resume token is invalid forgets it on its first `Step`. Games made from the template update calls to `OpenSession(url, code, saved, store)` (#3169).
