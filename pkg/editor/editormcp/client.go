package editormcp

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Connect opens an MCP client session over the project's local Unix domain socket to the running
// editor that has the project at root open (as ProjectRoot returns it). Call Close on the returned
// session when done. When impl is nil, a default CLI client implementation is used.
func Connect(ctx context.Context, root string, impl *mcp.Implementation) (*mcp.ClientSession, error) {
	conn, err := Dial(ctx, root)
	if err != nil {
		return nil, err
	}
	if impl == nil {
		impl = &mcp.Implementation{
			Name:    "game editor cli",
			Title:   "NSGo Game CLI",
			Version: "cli",
		}
	}
	client := mcp.NewClient(impl, nil)
	cs, err := client.Connect(ctx, &mcp.IOTransport{Reader: conn, Writer: conn}, &mcp.ClientSessionOptions{ProtocolVersion: editorProtocol})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("editormcp: connect to the editor of %s: %w", root, err)
	}
	return cs, nil
}
