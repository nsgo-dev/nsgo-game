package project_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

const deliveryYAML = assetsHead + `export:
  presets:
    - platform: miniprogram
      targets: [miniprogram_wechat]
      delivery:
        main: [boot, ui]
        subpackages:
          chapter1: [level1, level2]
          chapter2: [level3]
        remote: [music]
        caps:
          main: 4194304
          total: 31457280
`

func TestAssetDeliveryRoundTripsAndClonesDeep(t *testing.T) {
	f, err := project.Parse([]byte(deliveryYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	d := f.Export.Presets[0].Delivery
	want := &project.AssetDelivery{
		Main:        []string{"boot", "ui"},
		Subpackages: map[string][]string{"chapter1": {"level1", "level2"}, "chapter2": {"level3"}},
		Remote:      []string{"music"},
		Caps:        &project.AssetCaps{Main: 4 << 20, Total: 30 << 20},
	}
	if !reflect.DeepEqual(d, want) {
		t.Fatalf("Delivery = %+v, want %+v", d, want)
	}
	out, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := project.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	if !reflect.DeepEqual(again, f) {
		t.Fatalf("Parse(Encode(f)) = %+v, want %+v", again, f)
	}
	if out2, err := project.Encode(again); err != nil || !bytes.Equal(out2, out) {
		t.Fatalf("Encode is not stable (%v):\n%s\nwant:\n%s", err, out2, out)
	}

	c := f.Clone()
	if !reflect.DeepEqual(c, f) {
		t.Fatal("Clone differs from the original")
	}
	cd := c.Export.Presets[0].Delivery
	cd.Main[0] = "other"
	cd.Subpackages["chapter1"][0] = "other"
	cd.Subpackages["chapter3"] = []string{"x"}
	cd.Remote[0] = "other"
	cd.Caps.Main = 1
	if !reflect.DeepEqual(f, project.MustParse([]byte(deliveryYAML))) {
		t.Fatal("changing the clone's delivery changed the original")
	}
}

func TestAssetDeliveryOmittedStaysNil(t *testing.T) {
	f := project.MustParse([]byte(assetsHead + "export:\n  presets:\n    - platform: web\n"))
	if f.Export.Presets[0].Delivery != nil {
		t.Fatalf("Delivery = %+v, want nil", f.Export.Presets[0].Delivery)
	}
}

func TestAssetDeliveryCapsByteSizeStrings(t *testing.T) {
	raw := assetsHead + `export:
  presets:
    - name: wechat
      platform: miniprogram
      targets: [miniprogram_wechat]
      delivery:
        main: [boot, ui]
        subpackages:
          chapter1: [level1, level2]
        remote: [music]
        caps: { main: 4MiB, total: 30MiB }
`
	f, err := project.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	caps := f.Export.Presets[0].Delivery.Caps
	if caps == nil || caps.Main != 4<<20 || caps.Total != 30<<20 {
		t.Fatalf("Caps = %+v, want {Main:%d Total:%d}", caps, 4<<20, 30<<20)
	}
	out, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := project.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	if !reflect.DeepEqual(again, f) {
		t.Fatalf("round trip changed: got %+v, want %+v", again, f)
	}
}

func TestAssetDeliveryRejectsInvalidPlacement(t *testing.T) {
	head := assetsHead + "export:\n  presets:\n    - platform: miniprogram\n      delivery:\n"
	for _, tc := range []struct {
		name, body, want string
	}{
		{"group in main and remote", "        main: [ui]\n        remote: [ui]\n", `asset group "ui" appears in both main and remote`},
		{"group in two subpackages", "        subpackages:\n          b: [lvl]\n          a: [lvl]\n", `asset group "lvl" appears in both subpackage a and subpackage b`},
		{"group twice in main", "        main: [ui, ui]\n", `asset group "ui" appears in both main and main`},
		{"empty group", "        remote: ['']\n", "empty asset group in remote"},
		{"subpackage name with a space", "        subpackages:\n          'chapter one': [lvl]\n", "must have no spaces"},
		{"subpackage named main", "        subpackages:\n          main: [lvl]\n", `subpackage name "main" is reserved`},
		{"subpackage with slash", "        subpackages:\n          a/b: [lvl]\n", "single path segment"},
		{"subpackage dotdot", "        subpackages:\n          '..': [lvl]\n", "single path segment"},
		{"negative main cap", "        caps: {main: -1}\n", "caps must be non-negative"},
		{"negative total cap", "        caps: {total: -1}\n", "caps must be non-negative"},
		{"negative string cap", "        caps: {main: -4MiB}\n", "must be non-negative"},
		{"unknown cap unit", "        caps: {main: 4XB}\n", "unknown byte-size unit"},
		{"duplicate cap key", "        caps: {main: 4MiB, main: 8MiB}\n", "duplicate key"},
		{"float cap value", "        caps: {main: 1.5}\n", "invalid byte size"},
		{"bool cap value", "        caps: {main: true}\n", "invalid byte size"},
		{"unknown cap field", "        caps: {extra: 4MiB}\n", "extra"},
		{"unknown field", "        cdn: [music]\n", "cdn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := project.Parse([]byte(head + tc.body))
			if err == nil {
				t.Fatal("Parse accepted the file")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
