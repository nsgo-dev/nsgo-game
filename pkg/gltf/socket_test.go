package gltf

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestParseNodeSocketNamingAndExtras(t *testing.T) {
	tests := []struct {
		name      string
		node      Node
		wantOK    bool
		wantErr   bool
		wantName  string
		wantBone  string
		wantTags  []string
		wantOff   math3d.Vec3
		wantScale math3d.Vec3
	}{
		{
			name:   "plain mesh node",
			node:   Node{Name: "Body", Mesh: 0, Parent: -1},
			wantOK: false,
		},
		{
			name:      "Socket_ prefix",
			node:      Node{Name: "Socket_HandR", Mesh: -1, Parent: -1, Translation: math3d.Vec3{X: 1, Y: 2, Z: 3}},
			wantOK:    true,
			wantName:  "HandR",
			wantOff:   math3d.Vec3{X: 1, Y: 2, Z: 3},
			wantScale: math3d.Vec3One(),
		},
		{
			name:      "Socket_ prefix case-insensitive with Blender .001",
			node:      Node{Name: "socket_weapon_r.001", Mesh: -1, Parent: -1},
			wantOK:    true,
			wantName:  "weapon_r",
			wantScale: math3d.Vec3One(),
		},
		{
			name:      "-socket suffix with Blender .002",
			node:      Node{Name: "Muzzle-Socket.002", Mesh: -1, Parent: -1},
			wantOK:    true,
			wantName:  "Muzzle",
			wantScale: math3d.Vec3One(),
		},
		{
			name:      "extras.socket true",
			node:      Node{Name: "HeadMount", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": true}`)},
			wantOK:    true,
			wantName:  "HeadMount",
			wantScale: math3d.Vec3One(),
		},
		{
			name:   "extras.socket false overrides prefix",
			node:   Node{Name: "Socket_Disabled", Mesh: 0, Parent: -1, Extras: json.RawMessage(`{"socket": false}`)},
			wantOK: false,
		},
		{
			name:      "extras.socket string shorthand",
			node:      Node{Name: "Empty01", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": "BackHolster"}`)},
			wantOK:    true,
			wantName:  "BackHolster",
			wantScale: math3d.Vec3One(),
		},
		{
			name: "extras.socket object overrides name and parses tags/bone/TRS",
			node: Node{
				Name:   "Socket_Raw",
				Mesh:   -1,
				Parent: -1,
				Extras: json.RawMessage(`{"socket":{"name":"RightHand","bone":"Hand.R","tags":["weapon"," right_hand ","weapon",""],"offset":[0.1,0.2,0.3],"rotation":[0,0,0,1],"scale":[2,2,2]}}`),
			},
			wantOK:    true,
			wantName:  "RightHand",
			wantBone:  "Hand.R",
			wantTags:  []string{"right_hand", "weapon"},
			wantOff:   math3d.Vec3{X: 0.1, Y: 0.2, Z: 0.3},
			wantScale: math3d.Vec3{X: 2, Y: 2, Z: 2},
		},
		{
			name: "extras.socket comma-separated tags (Blender IDProperty format)",
			node: Node{
				Name:   "Socket_CSV",
				Mesh:   -1,
				Parent: -1,
				Extras: json.RawMessage(`{"socket":{"name":"HandCSV","tags":"weapon, right_hand, weapon, "}}`),
			},
			wantOK:    true,
			wantName:  "HandCSV",
			wantTags:  []string{"right_hand", "weapon"},
			wantScale: math3d.Vec3One(),
		},
		{
			name: "partial extras.socket offset preserves node rotation and scale",
			node: Node{
				Name:        "Socket_Partial",
				Mesh:        -1,
				Parent:      -1,
				Translation: math3d.Vec3{X: 1, Y: 0, Z: 0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3{X: 2, Y: 3, Z: 4},
				Extras:      json.RawMessage(`{"socket":{"offset":[0,0.5,0]}}`),
			},
			wantOK:    true,
			wantName:  "Partial",
			wantOff:   math3d.Vec3{X: 0, Y: 0.5, Z: 0},
			wantScale: math3d.Vec3{X: 2, Y: 3, Z: 4},
		},
		{
			name:    "malformed extras.socket number",
			node:    Node{Name: "Bad", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": 123}`)},
			wantErr: true,
		},
		{
			name:    "malformed extras.socket empty offset array",
			node:    Node{Name: "BadEmptyOff", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": {"offset": []}}`)},
			wantErr: true,
		},
		{
			name:    "malformed extras.socket empty rotation array",
			node:    Node{Name: "BadEmptyRot", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": {"rotation": []}}`)},
			wantErr: true,
		},
		{
			name:    "malformed extras.socket empty scale array",
			node:    Node{Name: "BadEmptyScale", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": {"scale": []}}`)},
			wantErr: true,
		},
		{
			name:    "malformed extras.socket tags number",
			node:    Node{Name: "BadTags", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": {"tags": 42}}`)},
			wantErr: true,
		},
		{
			name:    "malformed extras.socket empty string",
			node:    Node{Name: "BadStr", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": "   "}`)},
			wantErr: true,
		},
		{
			name:    "malformed extras.socket offset length",
			node:    Node{Name: "BadOff", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": {"offset": [1, 2]}}`)},
			wantErr: true,
		},
		{
			name:    "malformed extras.socket zero quaternion",
			node:    Node{Name: "BadRot", Mesh: -1, Parent: -1, Extras: json.RawMessage(`{"socket": {"rotation": [0, 0, 0, 0]}}`)},
			wantErr: true,
		},
		{
			name:    "non-finite node translation",
			node:    Node{Name: "Socket_NaN", Mesh: -1, Parent: -1, Translation: math3d.Vec3{X: float32(math.NaN())}},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, err := ParseNodeSocket(tc.node)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (ok=%v, got=%+v)", ok, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.Name != tc.wantName {
				t.Fatalf("Name = %q, want %q", got.Name, tc.wantName)
			}
			if got.BoneName != tc.wantBone {
				t.Fatalf("BoneName = %q, want %q", got.BoneName, tc.wantBone)
			}
			if !slices.Equal(got.Tags, tc.wantTags) {
				t.Fatalf("Tags = %v, want %v", got.Tags, tc.wantTags)
			}
			if got.Offset != tc.wantOff {
				t.Fatalf("Offset = %v, want %v", got.Offset, tc.wantOff)
			}
			if got.Scale != tc.wantScale {
				t.Fatalf("Scale = %v, want %v", got.Scale, tc.wantScale)
			}
		})
	}
}

func TestDocumentSocketNodesHierarchySkinAndCycles(t *testing.T) {
	doc := &Document{
		Scene:  0,
		Scenes: []Scene{{Roots: []int{0}}},
		Nodes: []Node{
			{
				Name:        "Root",
				Parent:      -1,
				Children:    []int{1, 2, 4},
				Translation: math3d.Vec3{X: 1, Y: 0, Z: 0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
			},
			{
				Name:        "UpperArm",
				Parent:      0,
				Children:    []int{3},
				Translation: math3d.Vec3{X: 0, Y: 1, Z: 0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
			},
			{
				Name:        "Muzzle-socket",
				Parent:      0,
				Translation: math3d.Vec3{X: 0, Y: 0, Z: -2},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        0, // Debug gizmo mesh on socket node must not be drawable
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
				Extras:      json.RawMessage(`{"socket":{"tags":["vfx","muzzle"]}}`),
			},
			{
				Name:        "Socket_HandR",
				Parent:      1,
				Translation: math3d.Vec3{X: 0, Y: 0.5, Z: 0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
				Extras:      json.RawMessage(`{"socket":{"tags":["weapon","right_hand"],"offset":[0,0.25,0]}}`),
			},
			{
				Name:        "ExternalSocket",
				Parent:      0,
				Translation: math3d.Vec3{X: 0, Y: 0.1, Z: 0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
				Extras:      json.RawMessage(`{"socket":{"name":"ArmMount","bone":"UpperArm","tags":["armor"]}}`),
			},
		},
		Meshes: []Mesh{{Name: "Gizmo"}},
		Skins:  []Skin{{Name: "ArmSkin", Joints: []int{1}, Skeleton: 1}},
	}
	if err := doc.ComputeWorldMatrices(); err != nil {
		t.Fatalf("ComputeWorldMatrices: %v", err)
	}

	if !doc.IsSocketNode(2) || !doc.IsSocketNode(3) || !doc.IsSocketNode(4) {
		t.Fatalf("expected nodes 2, 3, 4 to be sockets")
	}
	if doc.IsSocketNode(0) || doc.IsSocketNode(1) || doc.IsSocketNode(-1) || doc.IsSocketNode(99) {
		t.Fatalf("unexpected IsSocketNode true for non-socket or out-of-range index")
	}
	if doc.Nodes[2].IsDrawable() {
		t.Fatalf("socket node with debug mesh must not report IsDrawable() == true")
	}
	if got := doc.DrawableNodes(); len(got) != 0 {
		t.Fatalf("DrawableNodes() = %v, want empty (socket debug mesh excluded)", got)
	}

	sockets := doc.SocketNodes()
	if len(sockets) != 3 {
		t.Fatalf("len(SocketNodes()) = %d, want 3", len(sockets))
	}
	// Deterministic order by NodeIndex: 2, 3, 4.
	if sockets[0].NodeIndex != 2 || sockets[0].Name != "Muzzle" || sockets[0].BoneIndex != -1 || sockets[0].SkinIndex != -1 {
		t.Fatalf("socket[0] = %+v", sockets[0])
	}
	if pos := sockets[0].WorldMatrix.TransformPoint(math3d.Vec3{}); pos != (math3d.Vec3{X: 1, Y: 0, Z: -2}) {
		t.Fatalf("socket[0] world pos = %v, want (1, 0, -2)", pos)
	}

	if sockets[1].NodeIndex != 3 || sockets[1].Name != "HandR" || sockets[1].BoneIndex != 1 || sockets[1].BoneName != "UpperArm" || sockets[1].SkinIndex != 0 {
		t.Fatalf("socket[1] = %+v", sockets[1])
	}
	if pos := sockets[1].WorldMatrix.TransformPoint(math3d.Vec3{}); pos != (math3d.Vec3{X: 1, Y: 1.75, Z: 0}) {
		t.Fatalf("socket[1] world pos = %v, want (1, 1.75, 0)", pos)
	}
	if !slices.Equal(sockets[1].Tags, []string{"right_hand", "weapon"}) {
		t.Fatalf("socket[1].Tags = %v, want [right_hand weapon]", sockets[1].Tags)
	}

	if sockets[2].NodeIndex != 4 || sockets[2].Name != "ArmMount" || sockets[2].BoneIndex != 1 || sockets[2].BoneName != "UpperArm" || sockets[2].SkinIndex != 0 {
		t.Fatalf("socket[2] = %+v", sockets[2])
	}
	// Unparented extras.socket.bone socket WorldMatrix must match boneWorld * socketLocal:
	// UpperArm world pos is (1, 1, 0), ExternalSocket local translation is (0, 0.1, 0) -> (1, 1.1, 0).
	if pos := sockets[2].WorldMatrix.TransformPoint(math3d.Vec3{}); !(math.Abs(float64(pos.X-1)) <= 1e-4) || !(math.Abs(float64(pos.Y-1.1)) <= 1e-4) || !(math.Abs(float64(pos.Z)) <= 1e-4) {
		t.Fatalf("socket[2] world pos = %v, want (1, 1.1, 0)", pos)
	}

	// Verify joint-as-socket binds directly to itself, and child helper meshes under sockets are excluded from DrawableNodes.
	jointDoc := &Document{
		Scene:  0,
		Scenes: []Scene{{Roots: []int{0}}},
		Nodes: []Node{
			{Name: "Hips", Parent: -1, Children: []int{1}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1},
			{Name: "HandJoint", Parent: 0, Children: []int{2}, Translation: math3d.Vec3{Y: 2}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1, Extras: json.RawMessage(`{"socket": true}`)},
			{Name: "HelperGizmo", Parent: 1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: 0, Skin: -1, Camera: -1, Light: -1},
		},
		Meshes: []Mesh{{Name: "Gizmo"}},
		Skins:  []Skin{{Name: "Rig", Joints: []int{0, 1}}},
	}
	if err := jointDoc.ComputeWorldMatrices(); err != nil {
		t.Fatalf("jointDoc.ComputeWorldMatrices: %v", err)
	}
	jSocks := jointDoc.SocketNodes()
	if len(jSocks) != 1 || jSocks[0].BoneIndex != 1 || jSocks[0].BoneName != "HandJoint" || jSocks[0].SkinIndex != 0 {
		t.Fatalf("joint-as-socket = %+v, want BoneIndex=1 HandJoint", jSocks)
	}
	if got := jointDoc.DrawableNodes(); len(got) != 0 {
		t.Fatalf("DrawableNodes() = %v, want empty (child helper mesh under socket excluded)", got)
	}

	// Verify cyclic parent chains do not infinite-loop.
	cyclic := &Document{
		Nodes: []Node{
			{Name: "A", Parent: 1, Children: []int{1}, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "Socket_Loop", Parent: 0, Children: []int{0}, Translation: math3d.Vec3{X: 2}, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
		},
	}
	gotCyclic := cyclic.SocketNodes()
	if len(gotCyclic) != 1 || gotCyclic[0].Name != "Loop" {
		t.Fatalf("cyclic SocketNodes() = %+v, want 1 socket named Loop", gotCyclic)
	}
}
