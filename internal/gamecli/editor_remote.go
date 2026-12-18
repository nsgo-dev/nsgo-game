package gamecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

var editorRemoteVerbs = []string{"status", "tools", "call", "resources", "read"}

func isEditorRemoteVerb(s string) bool {
	return slices.Contains(editorRemoteVerbs, s)
}

type editorRemoteOptions struct {
	project string
	asJSON  bool
	file    string
	timeout time.Duration
}

func runEditorRemote(a *app, verb string, args []string, opts editorRemoteOptions) error {
	if opts.timeout < 0 {
		return usagef("-timeout must be >= 0")
	}
	if verb != "call" && opts.file != "" {
		return usagef("-file is only valid with `editor call`")
	}
	root, err := editormcp.ProjectRoot(opts.project)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var cancel context.CancelFunc
	if opts.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, opts.timeout)
		defer cancel()
	}

	switch verb {
	case "status":
		if len(args) != 0 {
			return usagef("editor status takes no positional arguments, got %d", len(args))
		}
		return runEditorStatus(ctx, a, root, opts.asJSON)
	case "tools":
		if len(args) > 1 {
			return usagef("editor tools takes at most one filter argument, got %d", len(args))
		}
		filter := ""
		if len(args) == 1 {
			filter = args[0]
		}
		return runEditorTools(ctx, a, root, filter, opts.asJSON)
	case "call":
		if len(args) < 1 || len(args) > 2 {
			return usagef("editor call expects <tool> [args-json], got %d arguments", len(args))
		}
		rawArgs := ""
		if len(args) == 2 {
			rawArgs = args[1]
		}
		return runEditorCall(ctx, a, root, args[0], rawArgs, opts.file, opts.asJSON)
	case "resources":
		if len(args) != 0 {
			return usagef("editor resources takes no positional arguments, got %d", len(args))
		}
		return runEditorResources(ctx, a, root, opts.asJSON)
	case "read":
		if len(args) != 1 {
			return usagef("editor read expects <uri>, got %d arguments", len(args))
		}
		return runEditorRead(ctx, a, root, args[0], opts.asJSON)
	default:
		return usagef("unknown editor subcommand %q", verb)
	}
}

func runEditorStatus(ctx context.Context, a *app, root string, asJSON bool) error {
	sock, err := editormcp.Endpoint(root)
	if err != nil {
		return err
	}
	cs, err := editormcp.Connect(ctx, root, nil)
	if err != nil {
		if asJSON {
			_ = writeIndentedJSON(a.stdout, map[string]any{
				"connected": false,
				"project":   root,
				"endpoint":  sock,
				"error":     err.Error(),
			})
			return errReported
		}
		return err
	}
	defer func() { _ = cs.Close() }()

	initRes := cs.InitializeResult()
	serverName, serverTitle, serverVer, proto := "", "", "", ""
	if initRes != nil {
		proto = initRes.ProtocolVersion
		if initRes.ServerInfo != nil {
			serverName = initRes.ServerInfo.Name
			serverTitle = initRes.ServerInfo.Title
			serverVer = initRes.ServerInfo.Version
		}
	}
	if asJSON {
		return writeIndentedJSON(a.stdout, map[string]any{
			"connected":       true,
			"project":         root,
			"endpoint":        sock,
			"server":          serverName,
			"title":           serverTitle,
			"version":         serverVer,
			"protocolVersion": proto,
		})
	}
	fmt.Fprintf(a.stdout, "connected: true\nproject:   %s\nendpoint:  %s\n", root, sock)
	if serverTitle != "" && serverName != "" {
		fmt.Fprintf(a.stdout, "server:    %s (%s)\n", serverTitle, serverName)
	} else if serverName != "" {
		fmt.Fprintf(a.stdout, "server:    %s\n", serverName)
	}
	if proto != "" {
		fmt.Fprintf(a.stdout, "protocol:  %s\n", proto)
	}
	return nil
}

func runEditorTools(ctx context.Context, a *app, root, filter string, asJSON bool) error {
	cs, err := editormcp.Connect(ctx, root, nil)
	if err != nil {
		return err
	}
	defer func() { _ = cs.Close() }()

	needle := strings.ToLower(strings.TrimSpace(filter))
	var tools []*mcp.Tool
	for t, iterErr := range cs.Tools(ctx, nil) {
		if iterErr != nil {
			return iterErr
		}
		if needle != "" && !strings.Contains(strings.ToLower(t.Name), needle) && !strings.Contains(strings.ToLower(t.Description), needle) {
			continue
		}
		tools = append(tools, t)
	}
	slices.SortFunc(tools, func(x, y *mcp.Tool) int { return strings.Compare(x.Name, y.Name) })
	if asJSON {
		if tools == nil {
			tools = []*mcp.Tool{}
		}
		return writeIndentedJSON(a.stdout, tools)
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	for _, t := range tools {
		fmt.Fprintf(tw, "%s\t%s\n", t.Name, firstLine(t.Description))
	}
	return tw.Flush()
}

func runEditorCall(ctx context.Context, a *app, root, tool, rawArgs, filePath string, asJSON bool) error {
	if filePath != "" && rawArgs != "" {
		return usagef("editor call accepts either -file or positional args-json, not both")
	}
	var payload []byte
	switch {
	case filePath == "-":
		var err error
		if payload, err = io.ReadAll(a.stdin); err != nil {
			return fmt.Errorf("read args from stdin: %w", err)
		}
	case filePath != "":
		var err error
		if payload, err = os.ReadFile(filePath); err != nil {
			return fmt.Errorf("read args file %s: %w", filePath, err)
		}
	case rawArgs != "":
		payload = []byte(rawArgs)
	}

	argsMap := map[string]any{}
	if trimmed := bytes.TrimSpace(payload); len(trimmed) > 0 {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var decoded any
		if err := dec.Decode(&decoded); err != nil {
			return usagef("invalid JSON arguments for %s: %v", tool, err)
		}
		var trailing any
		if err := dec.Decode(&trailing); err != io.EOF {
			return usagef("invalid JSON arguments for %s: unexpected trailing content", tool)
		}
		obj, ok := decoded.(map[string]any)
		if !ok {
			return usagef("arguments for %s must be a JSON object", tool)
		}
		argsMap = obj
	}

	cs, err := editormcp.Connect(ctx, root, nil)
	if err != nil {
		return err
	}
	defer func() { _ = cs.Close() }()

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      tool,
		Arguments: argsMap,
	})
	if err != nil {
		return err
	}
	if asJSON {
		if err := writeIndentedJSON(a.stdout, res); err != nil {
			return err
		}
		if res.IsError {
			return errReported
		}
		return nil
	}

	out := a.stdout
	if res.IsError {
		out = a.stderr
	}
	printed := false
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			if v.Text != "" {
				fmt.Fprintln(out, v.Text)
				printed = true
			}
		case *mcp.ImageContent:
			fmt.Fprintf(out, "[image %s %d bytes]\n", v.MIMEType, len(v.Data))
			printed = true
		case *mcp.EmbeddedResource:
			if v.Resource != nil && v.Resource.Text != "" {
				fmt.Fprintln(out, v.Resource.Text)
				printed = true
			} else if v.Resource != nil {
				fmt.Fprintf(out, "[resource %s %s %d bytes]\n", v.Resource.URI, v.Resource.MIMEType, len(v.Resource.Blob))
				printed = true
			}
		default:
			if err := writeIndentedJSON(out, c); err != nil {
				return err
			}
			printed = true
		}
	}
	if !printed && res.StructuredContent != nil {
		if err := writeIndentedJSON(out, res.StructuredContent); err != nil {
			return err
		}
		printed = true
	}
	if res.IsError {
		if printed {
			return errReported
		}
		return errors.New("tool call failed")
	}
	return nil
}

func runEditorResources(ctx context.Context, a *app, root string, asJSON bool) error {
	cs, err := editormcp.Connect(ctx, root, nil)
	if err != nil {
		return err
	}
	defer func() { _ = cs.Close() }()

	var list []*mcp.Resource
	for r, iterErr := range cs.Resources(ctx, nil) {
		if iterErr != nil {
			return iterErr
		}
		list = append(list, r)
	}
	slices.SortFunc(list, func(x, y *mcp.Resource) int { return strings.Compare(x.URI, y.URI) })
	if asJSON {
		if list == nil {
			list = []*mcp.Resource{}
		}
		return writeIndentedJSON(a.stdout, list)
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	for _, r := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.URI, r.MIMEType, firstLine(r.Description))
	}
	return tw.Flush()
}

func runEditorRead(ctx context.Context, a *app, root, uri string, asJSON bool) error {
	cs, err := editormcp.Connect(ctx, root, nil)
	if err != nil {
		return err
	}
	defer func() { _ = cs.Close() }()

	res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return err
	}
	if asJSON {
		return writeIndentedJSON(a.stdout, res)
	}
	for _, c := range res.Contents {
		if c.Text != "" {
			if strings.HasSuffix(c.Text, "\n") {
				fmt.Fprint(a.stdout, c.Text)
			} else {
				fmt.Fprintln(a.stdout, c.Text)
			}
		} else {
			fmt.Fprintf(a.stdout, "[binary %s %d bytes]\n", c.MIMEType, len(c.Blob))
		}
	}
	return nil
}

func writeIndentedJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}
