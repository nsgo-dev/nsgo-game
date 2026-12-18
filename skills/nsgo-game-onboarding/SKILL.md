---
name: nsgo-game-onboarding
description: Set up and check an agent's connection to an NSGo game project after the nsgo-game plugin is installed or when a person asks to connect to the editor. Reuses an existing setup, proves the editor connection with a read-only tool call, checks that `go tool game` resolves, then waits for the person's game brief.
---

# NSGo Game onboarding

1. Reuse an existing plugin or MCP setup and keep every unrelated MCP server and setting. Install only what is missing: the `nsgo-game-editor` server (`go tool game mcp`, which `go tool game mcp install` writes into `.mcp.json` and `.codex/config.toml`) and the `nsgo-game` server (`go tool nsgo mcp`), both started in the project directory.
2. Prove the connection with a call to the read-only `selection_get` tool on the `nsgo-game-editor` server; a configuration file alone does not prove a connection. If the call says no editor has the project open, tell the person to open it with `go tool game editor .` and do not report the editor as connected.
3. Check that `go tool game help` runs in the project. If it does not, the project needs `go get -tool github.com/nsgo-dev/nsgo-game/cmd/game@latest`.
4. Ask the person for the game brief, and change nothing before they give it. The `nsgo-game` skill covers the work after that.
