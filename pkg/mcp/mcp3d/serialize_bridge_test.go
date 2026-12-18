//go:build !release

package mcp3d_test

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d"
)

// TestExportedSerializationMatchesTools checks that Nodes, NodeFromScene3D and CameraFromScene3D return exactly what game3d_nodes_list, game3d_node_inspect and game3d_camera return for the same scene and camera.
func TestExportedSerializationMatchesTools(t *testing.T) {
	sc, hero := serializeScene(t)
	cam := serializeCamera()
	b := mcp.New(mcp.Config{})
	if err := mcp3d.Attach(b, mcp3d.Config{Scene: sc, Camera: cam}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	raw, err := b.CallTool(ctx, mcp3d.ToolNodesList, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Nodes []mcp3d.Node `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, "Nodes vs "+mcp3d.ToolNodesList, mcp3d.Nodes(sc, nil), list.Nodes)

	raw, err = b.CallTool(ctx, mcp3d.ToolNodeInspect, json.RawMessage(`{"path":"root/hero"}`))
	if err != nil {
		t.Fatal(err)
	}
	var inspected mcp3d.Node
	if err := json.Unmarshal(raw, &inspected); err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, "NodeFromScene3D vs "+mcp3d.ToolNodeInspect, mcp3d.NodeFromScene3D(hero, mcp3d.NodePaths(sc), nil), inspected)

	raw, err = b.CallTool(ctx, mcp3d.ToolCamera, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var toolCam mcp3d.Camera
	if err := json.Unmarshal(raw, &toolCam); err != nil {
		t.Fatal(err)
	}
	direct, err := mcp3d.CameraFromScene3D(cam)
	if err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, "CameraFromScene3D vs "+mcp3d.ToolCamera, direct, toolCam)
}

func assertSameJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	g, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(g, w) {
		t.Fatalf("%s differ:\n got  %s\n want %s", what, g, w)
	}
}
