package gamecli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

// mcpCommand serves the editor's MCP tools on standard input and output for an agent that starts it, forwarding to the editor that has the project open, writes project-level MCP configurations for Claude Code and Codex with `mcp install`, or prints a setup prompt for an agent with `mcp prompt`.
var mcpCommand = &command{
	name:    "mcp",
	args:    "[install|prompt|selftest]",
	summary: "Serve the editor's MCP tools on stdio, run `mcp install` to configure Claude Code and Codex for this project, print an agent setup prompt with `mcp prompt`, or run `mcp selftest` with a YAML evidence report",
	define:  defineMCP,
	complete: map[string]completion{
		"project": filePaths,
		"":        oneOf("install", "prompt", "selftest"),
	},
}

func defineMCP(a *app, fs *flag.FlagSet) func() error {
	dir := fs.String("project", ".", "the project: its directory, a directory inside it, or its game.yaml")
	host := fs.String("host", "", "with prompt: the agent the setup prompt is for, claude, codex or other (default other)")
	out := fs.String("output", "release-check.yaml", "selftest evidence YAML path")
	return func() error {
		if fs.NArg() > 0 && fs.Arg(0) == "prompt" {
			if err := fs.Parse(fs.Args()[1:]); err != nil {
				if errors.Is(err, flag.ErrHelp) {
					return flag.ErrHelp
				}
				return errUsageReported
			}
			if fs.NArg() > 0 {
				return usagef("expected no arguments after prompt, got %d", fs.NArg())
			}
			prompt, err := mcpSetupPrompt(*host)
			if err != nil {
				return err
			}
			fmt.Fprint(a.stdout, prompt)
			return nil
		}
		if fs.NArg() > 0 {
			if fs.Arg(0) == "selftest" {
				if err := fs.Parse(fs.Args()[1:]); err != nil {
					if errors.Is(err, flag.ErrHelp) {
						return flag.ErrHelp
					}
					return errUsageReported
				}
				if fs.NArg() > 0 {
					return usagef("expected no arguments after selftest, got %d", fs.NArg())
				}
				if *host != "" {
					return usagef("-host is only for mcp prompt")
				}
				return runMCPReleaseSelftest(a, *dir, *out)
			}
			if fs.Arg(0) == "install" {
				if err := fs.Parse(fs.Args()[1:]); err != nil {
					if errors.Is(err, flag.ErrHelp) {
						return flag.ErrHelp
					}
					return errUsageReported
				}
				if fs.NArg() > 0 {
					return usagef("expected no arguments after install, got %d", fs.NArg())
				}
				if *host != "" {
					return usagef("-host is only for mcp prompt")
				}
				return runMCPInstall(a, *dir)
			}
			return usagef("unknown subcommand %q (expected none, install, prompt or selftest)", fs.Arg(0))
		}
		if *host != "" {
			return usagef("-host is only for mcp prompt")
		}
		root, err := editormcp.ProjectRoot(*dir)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return editormcp.NewProxy(root).Run(ctx, &mcp.IOTransport{Reader: io.NopCloser(a.stdin), Writer: nopWriteCloser{a.stdout}})
	}
}

// runMCPInstall writes the project's Claude Code and Codex MCP configuration: the editor's server plus the servers in the editor's Settings › Tools, which, as in the editor, are the running game's go tool nsgo mcp server when no list has been saved or the settings cannot be read.
func runMCPInstall(a *app, dir string) error {
	extra := editor.DefaultAgentMCPServers()
	if settingsPath, perr := editor.DefaultSettingsPath(); perr == nil {
		if s, serr := editor.LoadEditorSettings(settingsPath); serr == nil && s.Agent != nil && len(s.Agent.MCPServers) > 0 {
			extra = s.Agent.MCPServers
		}
	}
	res, err := editormcp.InstallWithServers(dir, extra)
	if err != nil {
		return err
	}
	for _, f := range res.Files {
		verb := "Wrote"
		if !f.Changed {
			verb = "Unchanged"
		}
		fmt.Fprintf(a.stdout, "%s %s (%s)\n", verb, f.RelPath, f.Client)
	}
	return nil
}

// nopWriteCloser is a writer the MCP transport may close without closing what it writes to, standard output.
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
