package editormcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// The names of the authored asset creation tools added to the editor's MCP server.
const (
	// ToolRigCreate creates a canonical skeletal rig (*.skel.yaml), opens it in the Rig Editor, and optionally places it in the open scene.
	ToolRigCreate = "rig_create"
	// ToolGridMapCreate creates a canonical 3D GridMap (*.gridmap.yaml), opens it for 3D painting, and optionally places it in the open scene.
	ToolGridMapCreate = "gridmap_create"
	// ToolTilesetCreate creates a canonical YAML tileset (*.tileset.yaml) from an image or sprite atlas and opens it in the Tileset Editor.
	ToolTilesetCreate = "tileset_create"
)

const rigCreateSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["file"],
  "properties": {
    "file": {"type": "string", "description": "Slash-separated project path ending in .skel.yaml or .skel.yml"},
    "name": {"type": "string", "description": "Optional rig display name; defaults to the file stem"},
    "atlas": {"type": "string", "description": "Optional source sprite atlas name used to preview and attach frames"},
    "place": {"type": "boolean", "description": "When true, also place a skeletal object referencing the new rig in the open scene"},
    "layer": {"type": "string", "description": "Optional target scene layer when place is true; defaults to the active layer"},
    "x": {"type": "number", "description": "Optional X coordinate in layer points when place is true"},
    "y": {"type": "number", "description": "Optional Y coordinate in layer points when place is true"}
  }
}`

const gridMapCreateSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["file"],
  "properties": {
    "file": {"type": "string", "description": "Slash-separated project path ending in .gridmap.yaml or .gridmap.yml"},
    "meshLibrary": {"type": "string", "description": "Optional slash-separated project path to a glTF (.gltf or .glb) mesh library"},
    "cellSize": {"type": "array", "minItems": 3, "maxItems": 3, "items": {"type": "number", "exclusiveMinimum": 0}, "description": "Optional [x, y, z] cell size in meters; defaults to [1, 1, 1]"},
    "place": {"type": "boolean", "description": "When true, also place a 3D object referencing the new GridMap in the open scene"},
    "layer": {"type": "string", "description": "Optional target scene layer when place is true; defaults to the active layer"},
    "x": {"type": "number", "description": "Optional X position when place is true"},
    "y": {"type": "number", "description": "Optional Y position when place is true"},
    "z": {"type": "number", "description": "Optional Z position when place is true"}
  }
}`

const tilesetCreateSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["file"],
  "properties": {
    "file": {"type": "string", "description": "Slash-separated project path ending in .tileset.yaml or .tileset.yml"},
    "name": {"type": "string", "description": "Optional tileset display name; defaults to the file stem"},
    "tileWidth": {"type": "integer", "minimum": 1, "description": "Tile width in points (default 16)"},
    "tileHeight": {"type": "integer", "minimum": 1, "description": "Tile height in points (default 16)"},
    "image": {"type": "string", "description": "Slash-separated project path to a grid image (mutually exclusive with atlas)"},
    "columns": {"type": "integer", "minimum": 1, "description": "Optional column count for an image tileset (inferred from image dimensions when omitted)"},
    "tileCount": {"type": "integer", "minimum": 1, "description": "Optional tile count for an image tileset (inferred from image dimensions when omitted)"},
    "spacing": {"type": "integer", "minimum": 0, "description": "Optional spacing in points between tiles in an image tileset"},
    "margin": {"type": "integer", "minimum": 0, "description": "Optional margin in points around an image tileset"},
    "atlas": {"type": "string", "description": "Sprite atlas name (mutually exclusive with image)"},
    "frames": {"type": "array", "items": {"type": "string"}, "description": "Optional atlas frame names in tile ID order (defaults to all frames in the atlas)"}
  }
}`

// RigCreateResult is the structured result of rig_create.
type RigCreateResult struct {
	File           string `json:"file"`
	Name           string `json:"name,omitempty"`
	Atlas          string `json:"atlas,omitempty"`
	PlacedObjectID string `json:"placedObjectId,omitempty"`
	YAML           string `json:"yaml"`
}

// GridMapCreateResult is the structured result of gridmap_create.
type GridMapCreateResult struct {
	File           string     `json:"file"`
	MeshLibrary    string     `json:"meshLibrary,omitempty"`
	CellSize       [3]float32 `json:"cellSize"`
	PlacedObjectID string     `json:"placedObjectId,omitempty"`
	YAML           string     `json:"yaml"`
}

// TilesetCreateResult is the structured result of tileset_create.
type TilesetCreateResult struct {
	File       string `json:"file"`
	Name       string `json:"name,omitempty"`
	TileWidth  int    `json:"tileWidth"`
	TileHeight int    `json:"tileHeight"`
	Image      string `json:"image,omitempty"`
	Atlas      string `json:"atlas,omitempty"`
	TileCount  int    `json:"tileCount"`
	YAML       string `json:"yaml"`
}

type rigCreateArgs struct {
	File  string  `json:"file"`
	Name  string  `json:"name"`
	Atlas string  `json:"atlas"`
	Place bool    `json:"place"`
	Layer string  `json:"layer"`
	X     float32 `json:"x"`
	Y     float32 `json:"y"`
}

type gridMapCreateArgs struct {
	File        string    `json:"file"`
	MeshLibrary string    `json:"meshLibrary"`
	CellSize    []float32 `json:"cellSize"`
	Place       bool      `json:"place"`
	Layer       string    `json:"layer"`
	X           float32   `json:"x"`
	Y           float32   `json:"y"`
	Z           float32   `json:"z"`
}

type tilesetCreateArgs struct {
	File       string   `json:"file"`
	Name       string   `json:"name"`
	TileWidth  int      `json:"tileWidth"`
	TileHeight int      `json:"tileHeight"`
	Image      string   `json:"image"`
	Columns    int      `json:"columns"`
	TileCount  int      `json:"tileCount"`
	Spacing    int      `json:"spacing"`
	Margin     int      `json:"margin"`
	Atlas      string   `json:"atlas"`
	Frames     []string `json:"frames"`
}

func newAssetTools() []Tool {
	return []Tool{
		{
			Name:        ToolRigCreate,
			Title:       "Create a skeletal rig",
			Description: "Create a canonical *.skel.yaml 2D skeletal rig inside the open project, open it in the Rig Editor, and optionally place a skeletal object referencing it in the open scene.",
			InputSchema: []byte(rigCreateSchema),
			Action:      ActionCreate,
			Target:      createFileTarget,
			targets:     createAndOptionalPlaceTargets,
			Handler:     rigCreate,
		},
		{
			Name:        ToolGridMapCreate,
			Title:       "Create a 3D GridMap",
			Description: "Create a canonical *.gridmap.yaml 3D GridMap inside the open project, open it in the 3D GridMap editor, and optionally place a 3D object referencing it in the open scene.",
			InputSchema: []byte(gridMapCreateSchema),
			Action:      ActionCreate,
			Target:      createFileTarget,
			targets:     createAndOptionalPlaceTargets,
			Handler:     gridMapCreate,
		},
		{
			Name:        ToolTilesetCreate,
			Title:       "Create a YAML tileset",
			Description: "Create a canonical *.tileset.yaml tileset from a grid image or sprite atlas inside the open project and open it in the Tileset Editor.",
			InputSchema: []byte(tilesetCreateSchema),
			Action:      ActionCreate,
			Target:      createFileTarget,
			Handler:     tilesetCreate,
		},
	}
}

func createFileTarget(args json.RawMessage, _ *editor.Editor) (editor.PermissionAction, string) {
	var in struct {
		File string `json:"file"`
	}
	_ = json.Unmarshal(args, &in)
	return editor.PermissionActionCreate, strings.TrimSpace(in.File)
}

func createAndOptionalPlaceTargets(args json.RawMessage, ed *editor.Editor) []editor.PermissionRequest {
	var in struct {
		File  string `json:"file"`
		Place bool   `json:"place"`
	}
	_ = json.Unmarshal(args, &in)
	reqs := []editor.PermissionRequest{
		{Action: editor.PermissionActionCreate, Target: strings.TrimSpace(in.File)},
	}
	if in.Place {
		target := ""
		if ed != nil {
			target = scenePath(ed, projectRoot(ed))
		}
		reqs = append(reqs, editor.PermissionRequest{Action: editor.PermissionActionEdit, Target: target})
	}
	return reqs
}

func validatePlaceTarget(ed *editor.Editor, layer string) error {
	if ed == nil || ed.Doc == nil {
		return errors.New("editor: no open scene")
	}
	if ed.Playing() {
		return editor.ErrPlaying
	}
	if ed.HistoryPreviewActive() {
		return editor.ErrHistoryPreview
	}
	target := strings.TrimSpace(layer)
	if target == "" {
		target = ed.ActiveLayer
	}
	if target == "" {
		if len(ed.Doc.Layers) == 0 {
			return errors.New("editor: scene has no layers")
		}
		return nil
	}
	for i := range ed.Doc.Layers {
		if ed.Doc.Layers[i].Name == target {
			return nil
		}
	}
	return fmt.Errorf("editor: unknown layer %q", target)
}

func rigCreate(ctx context.Context, c *Call) (*Result, error) {
	var args rigCreateArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("rig_create: %w", err)
	}
	clean, err := cleanProjectPath(args.File)
	if err != nil {
		return nil, fmt.Errorf("rig_create: %w", err)
	}
	var res RigCreateResult
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		if args.Place {
			if err := validatePlaceTarget(ed, args.Layer); err != nil {
				return fmt.Errorf("rig_create: place: %w", err)
			}
		}
		if err := ed.NewRigProjectFile(clean, strings.TrimSpace(args.Name), strings.TrimSpace(args.Atlas)); err != nil {
			return fmt.Errorf("rig_create: %w", err)
		}
		raw, err := ed.SaveRigYAML()
		if err != nil {
			return fmt.Errorf("rig_create: %w", err)
		}
		placedID := ""
		if args.Place {
			id, err := ed.PlaceOpenRig(strings.TrimSpace(args.Layer), args.X, args.Y)
			if err != nil {
				return fmt.Errorf("rig_create: place: %w", err)
			}
			placedID = id
		}
		name := ""
		if sd := ed.RigData(); sd != nil {
			name = sd.Name
		}
		res = RigCreateResult{
			File:           clean,
			Name:           name,
			Atlas:          ed.RigAtlas(),
			PlacedObjectID: placedID,
			YAML:           string(raw),
		}
		return nil
	}); err != nil {
		return nil, err
	}
	text := fmt.Sprintf("Created skeletal rig %s", res.File)
	if res.PlacedObjectID != "" {
		text += fmt.Sprintf(" and placed object %s", res.PlacedObjectID)
	}
	text += ".\n" + res.YAML
	return &Result{Text: text, Structured: res}, nil
}

func gridMapCreate(ctx context.Context, c *Call) (*Result, error) {
	var args gridMapCreateArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("gridmap_create: %w", err)
	}
	clean, err := cleanProjectPath(args.File)
	if err != nil {
		return nil, fmt.Errorf("gridmap_create: %w", err)
	}
	meshLib := ""
	if strings.TrimSpace(args.MeshLibrary) != "" {
		meshLib, err = cleanProjectPath(args.MeshLibrary)
		if err != nil {
			return nil, fmt.Errorf("gridmap_create: meshLibrary: %w", err)
		}
	}
	cellSize := math3d.Vec3{X: 1, Y: 1, Z: 1}
	if len(args.CellSize) > 0 {
		if len(args.CellSize) != 3 {
			return nil, errors.New("gridmap_create: cellSize must have 3 positive numbers [x, y, z]")
		}
		if args.CellSize[0] <= 0 || args.CellSize[1] <= 0 || args.CellSize[2] <= 0 {
			return nil, errors.New("gridmap_create: cellSize components must be positive")
		}
		cellSize = math3d.Vec3{X: args.CellSize[0], Y: args.CellSize[1], Z: args.CellSize[2]}
	}
	var res GridMapCreateResult
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		if args.Place {
			if err := validatePlaceTarget(ed, args.Layer); err != nil {
				return fmt.Errorf("gridmap_create: place: %w", err)
			}
		}
		if err := ed.NewGridMapProjectFile(clean, meshLib, cellSize); err != nil {
			return fmt.Errorf("gridmap_create: %w", err)
		}
		raw, err := ed.GridMapYAML()
		if err != nil {
			return fmt.Errorf("gridmap_create: %w", err)
		}
		placedID := ""
		if args.Place {
			id, err := ed.PlaceOpenGridMap(strings.TrimSpace(args.Layer), args.X, args.Y, args.Z)
			if err != nil {
				return fmt.Errorf("gridmap_create: place: %w", err)
			}
			placedID = id
		}
		res = GridMapCreateResult{
			File:           clean,
			MeshLibrary:    ed.GridMapMeshLibrary(),
			CellSize:       [3]float32{cellSize.X, cellSize.Y, cellSize.Z},
			PlacedObjectID: placedID,
			YAML:           string(raw),
		}
		return nil
	}); err != nil {
		return nil, err
	}
	text := fmt.Sprintf("Created GridMap %s", res.File)
	if res.PlacedObjectID != "" {
		text += fmt.Sprintf(" and placed object %s", res.PlacedObjectID)
	}
	text += ".\n" + res.YAML
	return &Result{Text: text, Structured: res}, nil
}

func tilesetCreate(ctx context.Context, c *Call) (*Result, error) {
	var args tilesetCreateArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("tileset_create: %w", err)
	}
	clean, err := cleanProjectPath(args.File)
	if err != nil {
		return nil, fmt.Errorf("tileset_create: %w", err)
	}
	imgPath := ""
	if strings.TrimSpace(args.Image) != "" {
		imgPath, err = cleanProjectPath(args.Image)
		if err != nil {
			return nil, fmt.Errorf("tileset_create: image: %w", err)
		}
	}
	var res TilesetCreateResult
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		opts := editor.NewTilesetOptions{
			Name:       strings.TrimSpace(args.Name),
			TileWidth:  args.TileWidth,
			TileHeight: args.TileHeight,
			Image:      imgPath,
			Columns:    args.Columns,
			TileCount:  args.TileCount,
			Spacing:    args.Spacing,
			Margin:     args.Margin,
			Atlas:      strings.TrimSpace(args.Atlas),
			Frames:     args.Frames,
		}
		if err := ed.NewTilesetProjectFile(clean, opts); err != nil {
			return fmt.Errorf("tileset_create: %w", err)
		}
		raw, err := ed.SaveTilesetYAML()
		if err != nil {
			return fmt.Errorf("tileset_create: %w", err)
		}
		doc := ed.TilesetDoc()
		res = TilesetCreateResult{
			File:       clean,
			Name:       doc.Name,
			TileWidth:  doc.TileWidth,
			TileHeight: doc.TileHeight,
			Image:      doc.Image,
			Atlas:      doc.Atlas,
			TileCount:  doc.Count(),
			YAML:       string(raw),
		}
		return nil
	}); err != nil {
		return nil, err
	}
	text := fmt.Sprintf("Created tileset %s (%d tiles, %dx%d).\n%s", res.File, res.TileCount, res.TileWidth, res.TileHeight, res.YAML)
	return &Result{Text: text, Structured: res}, nil
}
