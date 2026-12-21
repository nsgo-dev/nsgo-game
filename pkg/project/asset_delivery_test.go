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

func TestParseByteSizeUnits(t *testing.T) {
	for in, want := range map[string]int64{
		"4MiB":     4 << 20,
		"512KiB":   512 << 10,
		"4MB":      4_000_000,
		"1024B":    1024,
		"2GiB":     2 << 30,
		"3GB":      3_000_000_000,
		"4 MiB":    4 << 20,
		" 30MiB\t": 30 << 20,
		"4194304":  4 << 20,
		"0":        0,
		"":         0,
	} {
		got, err := project.ParseByteSize(in)
		if err != nil || got != want {
			t.Errorf("ParseByteSize(%q) = %d, %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"-1", "-4MiB", "4XB", "4mib", "MiB", "1.5", "1.5MiB", "true", "9223372036854775807KiB", "9223372036854775808"} {
		if got, err := project.ParseByteSize(in); err == nil {
			t.Errorf("ParseByteSize(%q) = %d, want an error", in, got)
		}
	}
}

// TestParseByteSizeAcceptsWhatDeliveryCapsAccept writes each value as caps.main and caps.total in game.yaml and checks that ParseByteSize accepts the same values with the same results and refuses the rest.
func TestParseByteSizeAcceptsWhatDeliveryCapsAccept(t *testing.T) {
	head := assetsHead + "export:\n  presets:\n    - platform: minigame\n      delivery:\n        caps:\n"
	for _, in := range []string{
		"4MiB", "512KiB", "4MB", "1024B", "1024", "0", "8GiB", "3GB", "4 MiB", "", "~", "null",
		"0x10", "0o17", "1_000", "+5", "9223372036854775807",
		"-1", "-4MiB", "4XB", "4mib", "MiB", "1.5", "1.5MiB", "true", "no", ".inf", "9223372036854775808", "9223372036854775807KiB", "4MiB4", "four",
	} {
		for _, field := range []string{"main", "total"} {
			f, yamlErr := project.Parse([]byte(head + "          " + field + ": " + in + "\n"))
			got, err := project.ParseByteSize(in)
			if (yamlErr == nil) != (err == nil) {
				t.Errorf("caps.%s %q: game.yaml error %v, ParseByteSize error %v", field, in, yamlErr, err)
				continue
			}
			if yamlErr != nil {
				continue
			}
			caps := f.Export.Presets[0].Delivery.Caps
			want := caps.Main
			if field == "total" {
				want = caps.Total
			}
			if got != want {
				t.Errorf("caps.%s %q: game.yaml decodes %d, ParseByteSize %d", field, in, want, got)
			}
		}
	}
}
