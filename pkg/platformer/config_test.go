package platformer_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
)

const defaultYAML = `version: 1
coyote_time: 100ms
jump_buffer: 100ms
jump_speed: 284
jump_cut: 0.55
jump_cut_min_speed: 110
gravity: 720
max_fall_speed: 320
run_speed: 98
ground_accel: 960
ground_decel: 1150
air_accel: 680
wall_slide_speed: 60
wall_coyote_time: 80ms
wall_jump_speed_x: 150
wall_jump_speed_y: 260
wall_jump_lock: 150ms
`

func TestEncodeDefaultConfig(t *testing.T) {
	data, err := platformer.EncodeConfig(platformer.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != defaultYAML {
		t.Fatalf("EncodeConfig(DefaultConfig()) =\n%s\nwant\n%s", data, defaultYAML)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	c, err := platformer.ParseConfig([]byte(defaultYAML))
	if err != nil {
		t.Fatal(err)
	}
	if c != platformer.DefaultConfig() {
		t.Fatalf("ParseConfig = %+v, want DefaultConfig", c)
	}
	data, err := platformer.EncodeConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != defaultYAML {
		t.Fatalf("round trip changed the file:\n%s", data)
	}
}

func TestParseConfigRefuses(t *testing.T) {
	for name, doc := range map[string]string{
		"empty":               "  \n",
		"unknown field":       defaultYAML + "double_jump: true\n",
		"missing version":     strings.Replace(defaultYAML, "version: 1\n", "", 1),
		"future version":      strings.Replace(defaultYAML, "version: 1", "version: 2", 1),
		"integer duration":    strings.Replace(defaultYAML, "coyote_time: 100ms", "coyote_time: 100", 1),
		"bad duration":        strings.Replace(defaultYAML, "coyote_time: 100ms", "coyote_time: soon", 1),
		"negative time":       strings.Replace(defaultYAML, "jump_buffer: 100ms", "jump_buffer: -1ms", 1),
		"negative speed":      strings.Replace(defaultYAML, "gravity: 720", "gravity: -720", 1),
		"nan":                 strings.Replace(defaultYAML, "jump_speed: 284", "jump_speed: .nan", 1),
		"infinity":            strings.Replace(defaultYAML, "max_fall_speed: 320", "max_fall_speed: .inf", 1),
		"cut above one":       strings.Replace(defaultYAML, "jump_cut: 0.55", "jump_cut: 1.5", 1),
		"negative air jumps":  defaultYAML + "air_jumps: -1\n",
		"negative air speed":  defaultYAML + "air_jump_speed: -10\n",
		"nan air speed":       defaultYAML + "air_jump_speed: .nan\n",
		"negative dash speed": defaultYAML + "dash_speed: -100\n",
		"inf dash speed":      defaultYAML + "dash_speed: .inf\n",
		"negative dash time":  defaultYAML + "dash_time: -10ms\n",
		"negative dash cool":  defaultYAML + "dash_cooldown: -50ms\n",
		"unknown dash dirs":   defaultYAML + "dash_directions: six\n",
		"named default dir":   defaultYAML + "dash_directions: horizontal\n",
		"unknown drop input":  defaultYAML + "drop_through: crouch\n",
		"named default drop":  defaultYAML + "drop_through: down_jump\n",
		"trailing doc":        defaultYAML + "---\nversion: 1\n",
		"not a mapping":       "- 1\n",
	} {
		if _, err := platformer.ParseConfig([]byte(doc)); err == nil {
			t.Errorf("%s: ParseConfig accepted\n%s", name, doc)
		}
	}
}

func TestConfigAirJumpsAndDashRoundTrip(t *testing.T) {
	wantYAML := defaultYAML + "air_jumps: 2\nair_jump_speed: 270\ndash_speed: 340\ndash_time: 180ms\ndash_cooldown: 450ms\n"
	c, err := platformer.ParseConfig([]byte(wantYAML))
	if err != nil {
		t.Fatal(err)
	}
	if c.AirJumps != 2 || c.AirJumpSpeed != 270 || c.DashSpeed != 340 || c.DashTime != 180e6 || c.DashCooldown != 450e6 {
		t.Fatalf("ParseConfig = %+v", c)
	}
	out, err := platformer.EncodeConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != wantYAML {
		t.Fatalf("EncodeConfig =\n%s\nwant\n%s", out, wantYAML)
	}
}

func TestConfigDashDirectionsAndDropThroughRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		yaml string
		dirs platformer.DashDirections
		drop platformer.DropInput
	}{
		{"", platformer.DashHorizontal, platformer.DropDownJump},
		{"dash_directions: four\n", platformer.DashFour, platformer.DropDownJump},
		{"dash_directions: eight\ndrop_through: down\n", platformer.DashEight, platformer.DropDown},
		{"drop_through: none\n", platformer.DashHorizontal, platformer.DropNone},
	} {
		wantYAML := defaultYAML + tc.yaml
		c, err := platformer.ParseConfig([]byte(wantYAML))
		if err != nil {
			t.Fatalf("%q: %v", tc.yaml, err)
		}
		if c.DashDirections != tc.dirs || c.DropThrough != tc.drop {
			t.Fatalf("%q: ParseConfig = %q, %q", tc.yaml, c.DashDirections, c.DropThrough)
		}
		out, err := platformer.EncodeConfig(c)
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != wantYAML {
			t.Fatalf("EncodeConfig =\n%s\nwant\n%s", out, wantYAML)
		}
	}
}

func TestEncodeConfigRefusesInvalid(t *testing.T) {
	c := platformer.DefaultConfig()
	c.WallJumpLock = -1
	if _, err := platformer.EncodeConfig(c); err == nil {
		t.Fatal("EncodeConfig accepted a negative wall_jump_lock")
	}
}

func FuzzParseConfig(f *testing.F) {
	f.Add([]byte(defaultYAML))
	f.Add([]byte("version: 1\ncoyote_time: 1.5s\njump_cut: 1\n"))
	f.Add([]byte("version: 1\njump_speed: 1e-7\nwall_jump_lock: 0s\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := platformer.ParseConfig(data)
		if err != nil {
			return
		}
		out, err := platformer.EncodeConfig(c)
		if err != nil {
			t.Fatalf("EncodeConfig of a parsed config: %v", err)
		}
		back, err := platformer.ParseConfig(out)
		if err != nil {
			t.Fatalf("ParseConfig of encoded config: %v\n%s", err, out)
		}
		if back != c {
			t.Fatalf("round trip changed the config: %+v != %+v", back, c)
		}
		again, err := platformer.EncodeConfig(back)
		if err != nil || !bytes.Equal(again, out) {
			t.Fatalf("encoding is not deterministic:\n%s\n%s", out, again)
		}
	})
}
