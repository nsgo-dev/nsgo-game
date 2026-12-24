package tilemap_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestTilesetV2AddAndFlips(t *testing.T) {
	doc := loadTilesetDoc(t, "layers_v2.tileset.yaml")
	if doc.Version != tilemap.TilesetCurrentVersion {
		t.Fatalf("version = %d, want %d", doc.Version, tilemap.TilesetCurrentVersion)
	}
	if cp := doc.Clone(); cp == doc || len(cp.PhysicsLayers) != 2 || len(cp.NavigationLayers) != 1 {
		t.Fatalf("Clone mismatch: %+v", cp)
	}

	const (
		bitWorld  = physics.LayerMask(1 << 0)
		bitPlayer = physics.LayerMask(1 << 1)
		bitEnemy  = physics.LayerMask(1 << 2)
		bitFence  = physics.LayerMask(1 << 3)
	)
	layerBits := map[string]physics.LayerMask{
		"world":  bitWorld,
		"player": bitPlayer,
		"enemy":  bitEnemy,
		"fence":  bitFence,
	}
	mats := map[string]tilemap.TileMaterial{
		"materials/stone.physics.yaml": {Friction: 0.7, HasFriction: true, Restitution: 0.0, HasRestitution: true},
		"materials/ice.physics.yaml":   {Friction: 0.05, HasFriction: true},
	}

	m := tilemap.New(4, 4, 16, 16)
	ts, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{
		LayerMask: func(names []string) (physics.LayerMask, error) {
			var mask physics.LayerMask
			for _, n := range names {
				mask |= layerBits[n]
			}
			return mask, nil
		},
		PhysicsMaterial: func(path string) (tilemap.TileMaterial, error) {
			return mats[path], nil
		},
	})
	if err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}

	pls := m.PhysicsLayers()
	if len(pls) != 2 || pls[0].Name != "world" || pls[0].Layer != bitWorld || pls[0].Mask != (bitPlayer|bitEnemy) || !pls[0].Material.HasFriction || pls[0].Material.Friction != 0.7 {
		t.Fatalf("PhysicsLayers = %+v", pls)
	}
	if pls[1].Name != "fence" || pls[1].Layer != bitFence || pls[1].Mask != bitEnemy {
		t.Fatalf("fence PhysicsLayer = %+v", pls[1])
	}

	// Tile 1 (GID 2): conveyor ice on "world" layer.
	tp, ok := m.TilePhysics(2, "world")
	if !ok || tp.VelocityX != 60 || tp.MaterialPath != "materials/ice.physics.yaml" || !tp.Material.HasFriction || tp.Material.Friction != 0.05 {
		t.Fatalf("TilePhysics(2, world) = %+v, %v", tp, ok)
	}
	// Horizontally flipped conveyor reverses VelocityX!
	flipped, ok := m.TilePhysics(2|tilemap.FlipHorizontal, "world")
	if !ok || flipped.VelocityX != -60 {
		t.Fatalf("flipped TilePhysics VelocityX = %v, want -60", flipped.VelocityX)
	}
	// Check angular velocity flip under horizontal mirror, diagonal transpose, and 90-degree rotation.
	ts.TilePhysics[1]["world"] = tilemap.TilePhysics{
		Shapes:          tp.Shapes,
		VelocityX:       60,
		VelocityY:       10,
		AngularVelocity: 2.5,
	}
	flippedAng, _ := m.TilePhysics(2|tilemap.FlipHorizontal, "world")
	if flippedAng.VelocityX != -60 || flippedAng.VelocityY != 10 || flippedAng.AngularVelocity != -2.5 {
		t.Fatalf("flipped horizontal = (%v, %v, %v), want (-60, 10, -2.5)", flippedAng.VelocityX, flippedAng.VelocityY, flippedAng.AngularVelocity)
	}
	flippedDiag, _ := m.TilePhysics(2|tilemap.FlipDiagonal, "world")
	if flippedDiag.VelocityX != 10 || flippedDiag.VelocityY != 60 || flippedDiag.AngularVelocity != -2.5 {
		t.Fatalf("flipped diagonal = (%v, %v, %v), want (10, 60, -2.5)", flippedDiag.VelocityX, flippedDiag.VelocityY, flippedDiag.AngularVelocity)
	}
	// FlipDiagonal|FlipHorizontal is a proper 90-degree rotation (det=+1), preserving AngularVelocity sign.
	flippedRot90, _ := m.TilePhysics(2|tilemap.FlipDiagonal|tilemap.FlipHorizontal, "world")
	if flippedRot90.VelocityX != -10 || flippedRot90.VelocityY != 60 || flippedRot90.AngularVelocity != 2.5 {
		t.Fatalf("flipped rot90 = (%v, %v, %v), want (-10, 60, 2.5)", flippedRot90.VelocityX, flippedRot90.VelocityY, flippedRot90.AngularVelocity)
	}

	// Navigation layers and flipped polygon.
	nls := m.NavigationLayers()
	if len(nls) != 1 || nls[0].Name != "ground" || nls[0].Flags != 1 {
		t.Fatalf("NavigationLayers = %+v", nls)
	}
	tn, ok := m.TileNavigation(4, "ground") // tile 3 bridge
	if !ok || tn.Area != 1 || len(tn.Polygon) != 4 {
		t.Fatalf("TileNavigation(4, ground) = %+v, %v", tn, ok)
	}
	tnFlip, ok := m.TileNavigation(4|tilemap.FlipVertical, "ground")
	if !ok || tnFlip.Polygon[0] != (core.Point{X: 0, Y: 12}) {
		t.Fatalf("TileNavigation flipped = %+v", tnFlip.Polygon)
	}
}

func TestTilesetV2ValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "v1 refuses physicsLayers",
			yaml: "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nphysicsLayers:\n  - name: world\n",
			want: "version 2",
		},
		{
			name: "v1 refuses empty physicsLayers",
			yaml: "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nphysicsLayers: []\n",
			want: "version 2",
		},
		{
			name: "v1 refuses navigationLayers",
			yaml: "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nnavigationLayers:\n  - name: ground\n",
			want: "version 2",
		},
		{
			name: "v1 refuses empty tile physics",
			yaml: "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    physics: {}\n",
			want: "version 2",
		},
		{
			name: "v1 refuses empty tile navigation",
			yaml: "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    navigation: {}\n",
			want: "version 2",
		},
		{
			name: "unknown physics layer on tile",
			yaml: "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    physics:\n      missing: {}\n",
			want: "unknown physics layer",
		},
		{
			name: "unknown navigation layer on tile",
			yaml: "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    navigation:\n      missing:\n        polygon: [[0, 0], [16, 0], [16, 16]]\n",
			want: "unknown navigation layer",
		},
		{
			name: "nav polygon fewer than 3 points",
			yaml: "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nnavigationLayers:\n  - name: ground\ntiles:\n  - id: 0\n    navigation:\n      ground:\n        polygon: [[0, 0], [16, 0]]\n",
			want: "has 2 points",
		},
		{
			name: "duplicate physics layer name",
			yaml: "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nphysicsLayers:\n  - name: world\n  - name: world\n",
			want: "duplicate physics layer",
		},
		{
			name: "invalid material path",
			yaml: "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nphysicsLayers:\n  - name: world\n    material: ../bad.physics.yaml\n",
			want: "relative to the project root",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tilemap.ParseTileset([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseTileset error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestTiledImportMapsCollisionObjectTypesToPhysicsLayers(t *testing.T) {
	tmj := `{
		"width": 2, "height": 1, "tilewidth": 16, "tileheight": 16,
		"orientation": "orthogonal", "type": "map",
		"tilesets": [{
			"firstgid": 1, "name": "env", "tilewidth": 16, "tileheight": 16,
			"columns": 2, "tilecount": 2, "image": "env.png",
			"tiles": [
				{
					"id": 0,
					"objectgroup": {
						"draworder": "index", "type": "objectgroup",
						"objects": [
							{
								"id": 1, "type": "world", "x": 0, "y": 0, "width": 16, "height": 16,
								"properties": [
									{"name": "velocityX", "type": "float", "value": 45},
									{"name": "friction", "type": "float", "value": 0.15}
								]
							},
							{
								"id": 2, "class": "water", "x": 0, "y": 8, "width": 16, "height": 8
							},
							{
								"id": 3, "x": 0, "y": 0, "width": 16, "height": 4
							}
						]
					}
				},
				{
					"id": 1,
					"objectgroup": {
						"draworder": "index", "type": "objectgroup",
						"objects": [
							{
								"id": 4, "type": "fence", "x": 6, "y": 0, "width": 4, "height": 16,
								"properties": [{"name": "oneWay", "type": "bool", "value": true}]
							}
						]
					}
				}
			]
		}],
		"layers": [{
			"type": "tilelayer", "name": "ground", "width": 2, "height": 1, "data": [1, 2]
		}]
	}`

	m, err := tilemap.LoadTiled([]byte(tmj), tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMJ: %v", err)
	}
	checkMap := func(label string, m *tilemap.Tilemap) {
		t.Helper()
		pls := m.PhysicsLayers()
		if len(pls) != 3 || pls[0].Name != "world" || pls[1].Name != "water" || pls[2].Name != "fence" {
			t.Fatalf("%s: PhysicsLayers = %+v, want [world, water, fence]", label, pls)
		}
		w, ok := m.TilePhysics(1, "world")
		if !ok || len(w.Shapes) != 1 || w.VelocityX != 45 || !w.Material.HasFriction || !(math.Abs(float64(w.Material.Friction-0.15)) <= 1e-5) {
			t.Fatalf("%s: tile 0 world = %+v, %v", label, w, ok)
		}
		wt, ok := m.TilePhysics(1, "water")
		if !ok || len(wt.Shapes) != 1 {
			t.Fatalf("%s: tile 0 water = %+v, %v", label, wt, ok)
		}
		fn, ok := m.TilePhysics(2, "fence")
		if !ok || len(fn.Shapes) != 1 || !fn.OneWay {
			t.Fatalf("%s: tile 1 fence = %+v, %v", label, fn, ok)
		}
		// Default untyped shapes remain accessible on TileShapes for backward compatibility.
		if shapes := m.TileShapes(1); len(shapes) != 3 {
			t.Fatalf("%s: TileShapes(1) len = %d, want 3", label, len(shapes))
		}
	}
	checkMap("TMJ", m)

	tmx := `<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" width="2" height="1" tilewidth="16" tileheight="16">
  <tileset firstgid="1" name="env" tilewidth="16" tileheight="16" tilecount="2" columns="2">
    <image source="env.png" width="32" height="16"/>
    <tile id="0">
      <objectgroup draworder="index">
        <object id="1" type="world" x="0" y="0" width="16" height="16">
          <properties>
            <property name="velocityX" type="float" value="45"/>
            <property name="friction" type="float" value="0.15"/>
          </properties>
        </object>
        <object id="2" class="water" x="0" y="8" width="16" height="8"/>
        <object id="3" x="0" y="0" width="16" height="4"/>
      </objectgroup>
    </tile>
    <tile id="1">
      <objectgroup draworder="index">
        <object id="4" type="fence" x="6" y="0" width="4" height="16">
          <properties>
            <property name="oneWay" type="bool" value="true"/>
          </properties>
        </object>
      </objectgroup>
    </tile>
  </tileset>
  <layer name="ground" width="2" height="1">
    <data encoding="csv">1,2</data>
  </layer>
</map>`

	mXML, err := tilemap.LoadTiled([]byte(tmx), tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMX: %v", err)
	}
	checkMap("TMX", mXML)
}
