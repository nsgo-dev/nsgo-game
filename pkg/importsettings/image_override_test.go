package importsettings_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const imageOverridesYAML = importsettings.SchemaComment + `
version: 1
image:
  format: bc7
  maxSize: 1024
  targets:
    android:
      format: astc4x4
      maxSize: 512
    ios:
      format: astc4x4
      maxSize: 512
    web:
      filter: nearest
      format: uastc
`

const modelClipsYAML = importsettings.SchemaComment + `
version: 1
model:
  fps: 30
  clips:
    - from: mixamo.com
      slices:
        - name: idle
          start: 0
          end: 60
          loop: true
        - name: attack
          start: 61
          end: 92
          loop: false
    - from: Die
      name: die
      loop: false
  materials:
    Visor: materials/visor_gold.material.yaml
  skipNodes:
    - Camera
    - Light_Helper
`

func TestImageTargetOverrides(t *testing.T) {
	f, err := importsettings.Parse([]byte(imageOverridesYAML))
	if err != nil {
		t.Fatal(err)
	}
	if f.Image.MaxSize != 1024 || f.Image.Targets["ios"].Format != "astc4x4" || f.Image.Targets["web"].Filter != "nearest" {
		t.Fatalf("image = %+v", f.Image)
	}
	expectRoundTrip(t, f, imageOverridesYAML)

	// ForPlatform merges platform overrides over base fields and falls back cleanly.
	var nilImg *importsettings.Image
	if got := nilImg.ForPlatform("ios"); got != (importsettings.ImageOverride{}) {
		t.Fatalf("nil.ForPlatform(ios) = %+v, want zero", got)
	}
	if got := f.Image.ForPlatform("ios"); got.Format != "astc4x4" || got.MaxSize != 512 || got.Filter != "" {
		t.Fatalf("ForPlatform(ios) = %+v, want astc4x4 maxSize 512", got)
	}
	if got := f.Image.ForPlatform("web"); got.Format != "uastc" || got.MaxSize != 1024 || got.Filter != "nearest" {
		t.Fatalf("ForPlatform(web) = %+v, want uastc maxSize 1024 nearest", got)
	}
	if got := f.Image.ForPlatform("windows"); got.Format != "bc7" || got.MaxSize != 1024 || got.Filter != "" {
		t.Fatalf("ForPlatform(windows) = %+v, want base bc7 maxSize 1024", got)
	}
	if got := f.Image.ForPlatform(""); got.Format != "bc7" || got.MaxSize != 1024 {
		t.Fatalf("ForPlatform('') = %+v, want base bc7 maxSize 1024", got)
	}
}

func TestModelClipSettings(t *testing.T) {
	f, err := importsettings.Parse([]byte(modelClipsYAML))
	if err != nil {
		t.Fatal(err)
	}
	if f.Model.FPS != 30 || len(f.Model.Clips) != 2 || len(f.Model.Clips[0].Slices) != 2 || f.Model.Materials["Visor"] == "" || len(f.Model.SkipNodes) != 2 {
		t.Fatalf("model = %+v", f.Model)
	}
	expectRoundTrip(t, f, modelClipsYAML)
}

func expectRoundTrip(t *testing.T, f *importsettings.File, want string) {
	t.Helper()
	got, err := importsettings.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(got, []byte(want)) {
		t.Fatalf("round trip changed the sidecar:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestImportOverridesAndClipsRefused(t *testing.T) {
	for _, tc := range []struct {
		name, doc, from, to, field string
	}{
		{"negative maxSize", imageOverridesYAML, "  maxSize: 1024", "  maxSize: -1", "image.maxSize"},
		{"maxSize too large", imageOverridesYAML, "  maxSize: 1024", "  maxSize: 32768", "image.maxSize"},
		{"unknown platform", imageOverridesYAML, "    ios:", "    iphone:", "image.targets.iphone"},
		{"unknown target format", imageOverridesYAML, "      format: uastc", "      format: pvrtc", "image.targets.web.format"},
		{"unknown target filter", imageOverridesYAML, "      filter: nearest", "      filter: cubic", "image.targets.web.filter"},
		{"target maxSize out of range", imageOverridesYAML, "      maxSize: 512\n    ios:", "      maxSize: -4\n    ios:", "image.targets.android.maxSize"},
		{"negative fps", modelClipsYAML, "  fps: 30", "  fps: -1", "model.fps"},
		{"empty slice", modelClipsYAML, "          end: 60", "          end: 0", "model.clips[0].slices[0]"},
		{"overlapping slices", modelClipsYAML, "          start: 61", "          start: 60", "model.clips[0].slices[1].start"},
		{"duplicate clip name", modelClipsYAML, "      name: die", "      name: idle", "model.clips[1]"},
		{"duplicate source", modelClipsYAML, "    - from: Die", "    - from: mixamo.com", "model.clips[1].from"},
		{"name on a sliced clip", modelClipsYAML, "    - from: mixamo.com\n", "    - from: mixamo.com\n      name: all\n", "model.clips[0]"},
		{"material outside the project", modelClipsYAML, "materials/visor_gold.material.yaml", "../visor.material.yaml", "model.materials.Visor"},
		{"duplicate skipped node", modelClipsYAML, "    - Light_Helper", "    - Camera", "model.skipNodes[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(tc.doc, tc.from, tc.to, 1)
			if raw == tc.doc {
				t.Fatalf("replacement %q not found", tc.from)
			}
			_, err := importsettings.Parse([]byte(raw))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want a *loaderr.Error for field %s", err, tc.field)
			}
		})
	}
}
