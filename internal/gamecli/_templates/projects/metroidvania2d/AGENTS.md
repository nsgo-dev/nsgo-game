# Project agent guide

- Keep authored files as plain text. Project and game data use versioned YAML with unknown fields refused.
- Run checks through the toolchain: `go tool nsgo check`, `go tool nsgo test`, and `go tool game check` from this project. Do not substitute `go vet` or `go test`.
- `game.yaml` owns the project name, ID and version. After editing it, run `go tool game project sync` to update `nsgo.yaml`.
- Run `go tool nsgo dev` for the game and `go tool game generate` for generated assets. Run `go tool game doctor` before building or releasing.
- Run `go tool game mcp install` once to register the editor's MCP server and the running game's `go tool nsgo mcp` server for Claude Code and Codex. The game attaches its tools with `mcp.Attach`; they appear when it runs under `go tool nsgo dev -automation`.
- The game layer's guides are at https://nsgo.games (https://nsgo.games/llms.txt lists every page), and each format's JSON Schema is under https://nsgo.games/schemas/. Read the matching guide before changing a format.
