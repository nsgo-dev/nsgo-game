package resource_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMaterialOutlineRoundTripByteForByte(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantColor string
		wantWidth float32
		wantSpace string
		effSpace  string
	}{
		{
			name: "screen_explicit",
			yaml: resource.SchemaComment + `
type: material
version: 1
name: Ink
baseColor: '#e8c070'
roughness: 0.6
outline:
  color: '#101018'
  width: 2
  space: screen
`,
			wantColor: "#101018",
			wantWidth: 2,
			wantSpace: "screen",
			effSpace:  "screen",
		},
		{
			name: "world_explicit",
			yaml: resource.SchemaComment + `
type: material
version: 1
name: WorldInk
outline:
  color: '#203040'
  width: 0.05
  space: world
`,
			wantColor: "#203040",
			wantWidth: 0.05,
			wantSpace: "world",
			effSpace:  "world",
		},
		{
			name: "default_space_and_color",
			yaml: resource.SchemaComment + `
type: material
version: 1
outline:
  width: 1.5
`,
			wantColor: "",
			wantWidth: 1.5,
			wantSpace: "",
			effSpace:  "screen",
		},
		{
			name: "alpha_zero_disables",
			yaml: resource.SchemaComment + `
type: material
version: 1
outline:
  color: rgba(16, 16, 24, 0)
  width: 2
`,
			wantColor: "rgba(16, 16, 24, 0)",
			wantWidth: 2,
			wantSpace: "",
			effSpace:  "screen",
		},
		{
			name: "width_sources",
			yaml: resource.SchemaComment + `
type: material
version: 1
outline:
  color: '#101018'
  width: 2
  widthVertexChannel: a
  widthMap:
    texture: textures/outline_width.png
    channel: g
`,
			wantColor: "#101018",
			wantWidth: 2,
			wantSpace: "",
			effSpace:  "screen",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := resource.ParseAs[*resource.Material]([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("ParseAs: %v", err)
			}
			if m.Outline == nil {
				t.Fatal("Outline is nil")
			}
			if m.Outline.Color != tc.wantColor || m.Outline.Width != tc.wantWidth || m.Outline.Space != tc.wantSpace {
				t.Fatalf("Outline = %+v, want color=%q width=%v space=%q", m.Outline, tc.wantColor, tc.wantWidth, tc.wantSpace)
			}
			if got := m.Outline.EffectiveSpace(); got != tc.effSpace {
				t.Fatalf("EffectiveSpace = %q, want %q", got, tc.effSpace)
			}
			if tc.wantColor == "" {
				if got := m.Outline.EffectiveColor(); got != core.RGB(0x000000) {
					t.Fatalf("EffectiveColor() = %v, want opaque black", got)
				}
			}
			encoded, err := resource.Encode(m)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if !bytes.Equal(encoded, []byte(tc.yaml)) {
				t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, tc.yaml)
			}
		})
	}
}

func TestMaterialOutlineValidationErrors(t *testing.T) {
	cases := []struct {
		name  string
		extra string
		field string
	}{
		{"width_zero", "outline:\n  color: '#101018'\n  width: 0\n", "outline.width"},
		{"width_negative", "outline:\n  color: '#101018'\n  width: -1\n", "outline.width"},
		{"width_missing", "outline:\n  color: '#101018'\n", "outline.width"},
		{"width_empty_block", "outline: {}\n", "outline.width"},
		{"width_nan", "outline:\n  width: .nan\n", "outline.width"},
		{"width_inf", "outline:\n  width: .inf\n", "outline.width"},
		{"bad_space", "outline:\n  color: '#101018'\n  width: 2\n  space: foo\n", "outline.space"},
		{"bad_color", "outline:\n  color: not-a-color\n  width: 2\n", "outline.color"},
		{"bad_width_vertex_channel", "outline:\n  width: 2\n  widthVertexChannel: alpha\n", "outline.widthVertexChannel"},
		{"bad_width_map_channel", "outline:\n  width: 2\n  widthMap:\n    texture: w.png\n    channel: x\n", "outline.widthMap.channel"},
		{"width_map_channel_without_texture", "outline:\n  width: 2\n  widthMap:\n    channel: g\n", "outline.widthMap.texture"},
		{"outline_with_shader", "shader: shaders/custom.wgsl\noutline:\n  color: '#101018'\n  width: 2\n", "outline"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.extra))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want *loaderr.Error with field %q", err, tc.field)
			}
		})
	}

	t.Run("unknown_outline_field", func(t *testing.T) {
		_, err := resource.Parse([]byte("type: material\nversion: 1\noutline:\n  width: 2\n  bogus: 1\n"))
		if err == nil {
			t.Fatal("expected unknown field inside outline to fail")
		}
	})
}

func TestMaterialOutlineWidthMapDefaultChannel(t *testing.T) {
	m, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\noutline:\n  width: 2\n  widthMap:\n    texture: w.png\n"))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	if got := m.Outline.WidthMap.EffectiveChannel(); got != "r" {
		t.Fatalf("EffectiveChannel() = %q, want r", got)
	}
}
