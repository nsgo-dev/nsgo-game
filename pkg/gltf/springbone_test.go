package gltf_test

import (
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func buildSpringBoneGLTF(t *testing.T, ext map[string]any, required []string) []byte {
	t.Helper()
	raw := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"nodes": []map[string]any{
			{"name": "Root", "children": []int{1}},
			{"name": "Head", "translation": []float32{0, 1.5, 0}, "children": []int{2}},
			{"name": "Hair1", "translation": []float32{0, 0.1, -0.1}, "children": []int{3}},
			{"name": "Hair2", "translation": []float32{0, -0.15, 0}, "children": []int{4}},
			{"name": "Hair3", "translation": []float32{0, -0.15, 0}},
		},
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
	}
	if ext != nil {
		raw["extensions"] = ext
		used := make([]string, 0, len(ext))
		for k := range ext {
			used = append(used, k)
		}
		raw["extensionsUsed"] = used
	}
	if len(required) > 0 {
		raw["extensionsRequired"] = required
	}
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal gltf: %v", err)
	}
	return data
}

func wrapJSONAsGLB(jsonBytes []byte) []byte {
	pad := (4 - len(jsonBytes)%4) % 4
	chunkLen := len(jsonBytes) + pad
	totalLen := 12 + 8 + chunkLen
	out := make([]byte, totalLen)
	binary.LittleEndian.PutUint32(out[0:4], 0x46546C67) // "glTF"
	binary.LittleEndian.PutUint32(out[4:8], 2)
	binary.LittleEndian.PutUint32(out[8:12], uint32(totalLen))
	binary.LittleEndian.PutUint32(out[12:16], uint32(chunkLen))
	binary.LittleEndian.PutUint32(out[16:20], 0x4E4F534A) // "JSON"
	copy(out[20:], jsonBytes)
	for i := range pad {
		out[20+len(jsonBytes)+i] = 0x20
	}
	return out
}

func TestVRMCSpringBoneParseJSONAndGLB(t *testing.T) {
	ext := map[string]any{
		gltf.ExtVRMCSpringBone: map[string]any{
			"specVersion": "1.0",
			"colliders": []map[string]any{
				{
					"node": 1,
					"shape": map[string]any{
						"sphere": map[string]any{
							"offset": []float32{0, 0.08, 0},
							"radius": 0.11,
						},
					},
				},
				{
					"node": 0,
					"shape": map[string]any{
						"capsule": map[string]any{
							"offset": []float32{0, 0.5, 0},
							"tail":   []float32{0, 1.2, 0},
							"radius": 0.18,
						},
					},
				},
				{
					"node": 0,
					"shape": map[string]any{
						"sphere": map[string]any{"offset": []float32{0, 0, 0}, "radius": 0.01},
					},
					"extensions": map[string]any{
						gltf.ExtVRMCSpringBoneExtendedCollider: map[string]any{
							"specVersion": "1.0",
							"shape": map[string]any{
								"plane": map[string]any{
									"offset": []float32{0, 0.2, 0},
									"normal": []float32{0, 2, 0},
								},
							},
						},
					},
				},
				{
					"node": 1,
					"shape": map[string]any{
						"sphere": map[string]any{"offset": []float32{0, 0, 0}, "radius": 0.2},
					},
					"extensions": map[string]any{
						gltf.ExtVRMCSpringBoneExtendedCollider: map[string]any{
							"specVersion": "1.0",
							"shape": map[string]any{
								"sphere": map[string]any{
									"offset": []float32{0, 0.1, 0},
									"radius": 0.25,
									"inside": true,
								},
							},
						},
					},
				},
			},
			"colliderGroups": []map[string]any{
				{"name": "head", "colliders": []int{0, 3}},
				{"name": "body", "colliders": []int{1, 2}},
			},
			"springs": []map[string]any{
				{
					"name":   "ponytail",
					"center": 0,
					"joints": []map[string]any{
						{
							"node":         2,
							"hitRadius":    0.02,
							"stiffness":    0.8,
							"gravityPower": 1.5,
							"gravityDir":   []float32{0, -2, 0},
							"dragForce":    0.4,
						},
						{
							"node": 3, // defaults: hitRadius=0, stiffness=1, gravityPower=0, gravityDir=(0,-1,0), dragForce=0.5
						},
						{
							"node": 4,
						},
					},
					"colliderGroups": []int{0, 1},
				},
			},
		},
	}

	jsonData := buildSpringBoneGLTF(t, ext, []string{gltf.ExtVRMCSpringBone})
	glbData := wrapJSONAsGLB(jsonData)

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"gltf-json", jsonData},
		{"glb-binary", glbData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := gltf.Load(tc.data, nil)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			sb, err := doc.SpringBone()
			if err != nil {
				t.Fatalf("SpringBone: %v", err)
			}
			if sb == nil {
				t.Fatal("SpringBone returned nil")
			}
			if sb.SpecVersion != "1.0" {
				t.Fatalf("SpecVersion = %q, want 1.0", sb.SpecVersion)
			}
			if len(sb.Colliders) != 4 {
				t.Fatalf("len(Colliders) = %d, want 4", len(sb.Colliders))
			}
			if sb.Colliders[0].Node != 1 || sb.Colliders[0].Shape.Kind != gltf.VRMCColliderSphere ||
				!sb.Colliders[0].Shape.Offset.ApproxEqual(math3d.Vec3{Y: 0.08}, 1e-6) ||
				sb.Colliders[0].Shape.Radius != 0.11 {
				t.Fatalf("collider[0] = %+v", sb.Colliders[0])
			}
			if sb.Colliders[1].Node != 0 || sb.Colliders[1].Shape.Kind != gltf.VRMCColliderCapsule ||
				!sb.Colliders[1].Shape.Tail.ApproxEqual(math3d.Vec3{Y: 1.2}, 1e-6) ||
				sb.Colliders[1].Shape.Radius != 0.18 {
				t.Fatalf("collider[1] = %+v", sb.Colliders[1])
			}
			if sb.Colliders[2].Shape.Kind != gltf.VRMCColliderPlane ||
				!sb.Colliders[2].Shape.Normal.ApproxEqual(math3d.Vec3{Y: 1}, 1e-6) {
				t.Fatalf("collider[2] = %+v", sb.Colliders[2])
			}
			if sb.Colliders[3].Shape.Kind != gltf.VRMCColliderSphere || !sb.Colliders[3].Shape.Inside || sb.Colliders[3].Shape.Radius != 0.25 {
				t.Fatalf("collider[3] = %+v", sb.Colliders[3])
			}
			if len(sb.ColliderGroups) != 2 || sb.ColliderGroups[0].Name != "head" || len(sb.ColliderGroups[0].Colliders) != 2 {
				t.Fatalf("ColliderGroups = %+v", sb.ColliderGroups)
			}
			if len(sb.Springs) != 1 {
				t.Fatalf("len(Springs) = %d, want 1", len(sb.Springs))
			}
			sp := sb.Springs[0]
			if sp.Name != "ponytail" || sp.Center != 0 || len(sp.Joints) != 3 || len(sp.ColliderGroups) != 2 {
				t.Fatalf("spring[0] = %+v", sp)
			}
			if sp.Joints[0].HitRadius != 0.02 || sp.Joints[0].Stiffness != 0.8 || sp.Joints[0].GravityPower != 1.5 ||
				!sp.Joints[0].GravityDir.ApproxEqual(math3d.Vec3{Y: -1}, 1e-6) || sp.Joints[0].DragForce != 0.4 {
				t.Fatalf("joint[0] = %+v", sp.Joints[0])
			}
			if sp.Joints[1].Stiffness != 1 || sp.Joints[1].DragForce != 0.5 ||
				!sp.Joints[1].GravityDir.ApproxEqual(math3d.Vec3{Y: -1}, 1e-6) {
				t.Fatalf("joint[1] defaults = %+v", sp.Joints[1])
			}
		})
	}
}

func TestVRMCSpringBoneAbsent(t *testing.T) {
	data := buildSpringBoneGLTF(t, nil, nil)
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sb, err := doc.SpringBone()
	if err != nil {
		t.Fatalf("SpringBone: %v", err)
	}
	if sb != nil {
		t.Fatalf("expected nil SpringBone, got %+v", sb)
	}
}

func TestVRMCSpringBoneValidationErrors(t *testing.T) {
	cases := []struct {
		name     string
		ext      map[string]any
		required []string
		wantSub  string
		onLoad   bool
	}{
		{
			name: "unsupported specVersion 2.0",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{"specVersion": "2.0"},
			},
			wantSub: "specVersion",
		},
		{
			name: "unsupported specVersion required fails Load",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{"specVersion": "2.0"},
			},
			required: []string{gltf.ExtVRMCSpringBone},
			wantSub:  "specVersion",
			onLoad:   true,
		},
		{
			name: "missing specVersion",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{},
			},
			wantSub: "specVersion",
		},
		{
			name: "unsupported extended collider specVersion",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"colliders": []map[string]any{{
						"node":  1,
						"shape": map[string]any{"sphere": map[string]any{"radius": 0.1}},
						"extensions": map[string]any{
							gltf.ExtVRMCSpringBoneExtendedCollider: map[string]any{
								"specVersion": "2.0",
								"shape":       map[string]any{"plane": map[string]any{}},
							},
						},
					}},
				},
			},
			wantSub: "specVersion",
		},
		{
			name: "collider node out of range",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"colliders": []map[string]any{{
						"node":  99,
						"shape": map[string]any{"sphere": map[string]any{"radius": 0.1}},
					}},
				},
			},
			wantSub: "out of range",
		},
		{
			name: "collider negative radius",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"colliders": []map[string]any{{
						"node":  1,
						"shape": map[string]any{"sphere": map[string]any{"radius": -0.1}},
					}},
				},
			},
			wantSub: "non-negative",
		},
		{
			name: "collider multiple shapes",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"colliders": []map[string]any{{
						"node": 1,
						"shape": map[string]any{
							"sphere":  map[string]any{"radius": 0.1},
							"capsule": map[string]any{"radius": 0.1},
						},
					}},
				},
			},
			wantSub: "exactly one",
		},
		{
			name: "plane zero normal",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"colliders": []map[string]any{{
						"node":  0,
						"shape": map[string]any{"plane": map[string]any{"normal": []float32{0, 0, 0}}},
					}},
				},
			},
			wantSub: "non-zero",
		},
		{
			name: "colliderGroup index out of range",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion":    "1.0",
					"colliderGroups": []map[string]any{{"colliders": []int{0}}},
				},
			},
			wantSub: "out of range",
		},
		{
			name: "spring empty joints",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"springs":     []map[string]any{{"joints": []map[string]any{}}},
				},
			},
			wantSub: "non-empty joints",
		},
		{
			name: "spring joint dragForce out of range",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"springs": []map[string]any{{
						"joints": []map[string]any{{"node": 2, "dragForce": 1.5}},
					}},
				},
			},
			wantSub: "dragForce",
		},
		{
			name: "spring center out of range",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"springs": []map[string]any{{
						"center": 99,
						"joints": []map[string]any{{"node": 2}},
					}},
				},
			},
			wantSub: "center",
		},
		{
			name: "spring colliderGroup out of range",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"springs": []map[string]any{{
						"joints":         []map[string]any{{"node": 2}},
						"colliderGroups": []int{3},
					}},
				},
			},
			wantSub: "colliderGroup",
		},
		{
			name: "extended collider required fails Load on bad specVersion",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"colliders": []map[string]any{{
						"node":  1,
						"shape": map[string]any{"sphere": map[string]any{"radius": 0.1}},
						"extensions": map[string]any{
							gltf.ExtVRMCSpringBoneExtendedCollider: map[string]any{
								"specVersion": "2.0",
								"shape":       map[string]any{"plane": map[string]any{}},
							},
						},
					}},
				},
			},
			required: []string{gltf.ExtVRMCSpringBoneExtendedCollider},
			wantSub:  "specVersion",
			onLoad:   true,
		},
		{
			name: "vec3 array with null element rejected",
			ext: map[string]any{
				gltf.ExtVRMCSpringBone: map[string]any{
					"specVersion": "1.0",
					"colliders": []map[string]any{{
						"node": 1,
						"shape": map[string]any{
							"sphere": map[string]any{
								"offset": []any{0, nil, 0},
								"radius": 0.1,
							},
						},
					}},
				},
			},
			wantSub: "not null",
		},
		{
			name: "legacy VRM 0.x secondaryAnimation rejected",
			ext: map[string]any{
				"VRM": map[string]any{
					"specVersion":        "0.0",
					"secondaryAnimation": map[string]any{"boneGroups": []any{}},
				},
			},
			wantSub: "VRM 0.x",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := buildSpringBoneGLTF(t, tc.ext, tc.required)
			doc, err := gltf.Load(data, nil)
			if tc.onLoad {
				if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
					t.Fatalf("Load err = %v, want substring %q", err, tc.wantSub)
				}
				if _, ok := loaderr.As(err); !ok {
					t.Fatalf("Load err = %T, want *loaderr.Error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected Load error: %v", err)
			}
			_, err = doc.SpringBone()
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("SpringBone err = %v, want substring %q", err, tc.wantSub)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("SpringBone err = %T, want *loaderr.Error", err)
			}
		})
	}
}
