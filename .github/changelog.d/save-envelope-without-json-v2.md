### Fixed

- `pkg/save`: read the save envelope with `encoding/json` alone, so the web release of a game that saves links the smaller JSON package again, about 110 KB less to download (#5309).
