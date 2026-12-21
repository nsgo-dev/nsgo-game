package particles

import (
	"bytes"
	"os"
	"reflect"
	"regexp"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
)

// fastDecoderSeeds are definitions the fast decoder reads, covering every key it handles, plus the inputs of nsgo-dev/nsgo-game#4569 it used to read differently from yaml.v3.
func fastDecoderSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	sparks, err := os.ReadFile("testdata/sparks.yaml")
	if err != nil {
		tb.Fatal(err)
	}
	return [][]byte{
		sparks,
		[]byte(`version: 1
rotation: 0.5
space: world
shape:
  kind: rect
  width: 12
  height: 4
rate: 10.25
bursts:
  - time: 0s
    count: 12
  - time: 500ms
    count: 3
    cycles: 2
    interval: 100ms
dampingMin: 0.1
dampingMax: 0.2
radialAccelMin: -1
radialAccelMax: 1
tangentialAccelMin: -2
tangentialAccelMax: 2
initialRotationMin: 0
initialRotationMax: 3.14
rotationSpeedMin: -1.5
rotationSpeedMax: 1.5
rotationCurve:
  - t: 0
    value: 0
  -   t: 1
      value: 6.28
gravityX: 4e1
z: -3
collision:
  enabled: false
  mode: kill
  friction: 0.25
  radius: 2
trail:
  maxPoints: 8
  minDistance: 1.5
  widthCurve:
    - t: 0
      value: 1
  colorGradient:
    - t: 0
      color: "#ffffff"
  textureURI: "asset:trail.png"
subEmitters:
  - trigger: birth
    config:
      rate: 2
      subEmitters:
        - trigger: collision
          burstCount: 1
          config:
            shape:
              kind: point
`),
		[]byte("version: 1\nmaxParticles: 010\nrate: 010\n"),
		[]byte("version: 1\nseed: 010\nz: -010\nx: 010.5\ny: 0_10\n"),
		[]byte("version: 1\nshape:\n  kind: circle\n    radius: 5\n"),
		[]byte("version: 1\ncollision:\n  enabled: true\n    mode: stop\n"),
		[]byte("version: 1\nsizeCurve:\n  - t: 0\n      value: 1\n"),
		[]byte("version: 1\nbursts:\n  - time: 0s\n      count: 1\n"),
		[]byte("version: 1\nsubEmitters:\n  - trigger: death\n      burstCount: 1\n"),
		[]byte("version: 1\nsubEmitters:\n  - config:\n      rate: 1\n     burstCount: 2\n"),
		[]byte("version: 1\nrate: 1 # comment \x01\n"),
		[]byte("version: 1\ntrail:\n  textureURI: \"a\x01\"\n"),
	}
}

// checkFastDecoderAgrees fails when the fast decoder reads data and yaml.v3, through unmarshalConfigYAML, refuses it or reads another Config.
func checkFastDecoderAgrees(t *testing.T, data []byte) {
	t.Helper()
	fast, ok := tryUnmarshalConfigYAMLFast(data)
	if !ok {
		return
	}
	slow, err := unmarshalConfigYAML(data)
	if err != nil {
		t.Fatalf("fast decoder read input that yaml.v3 refuses (%v):\n%s", err, data)
	}
	yamlzero.Normalize(&slow)
	if !reflect.DeepEqual(fast, slow) {
		t.Fatalf("fast decoder and yaml.v3 read different configs:\nfast: %+v\nyaml: %+v\ninput:\n%s", fast, slow, data)
	}
}

var fastSeedNumber = regexp.MustCompile(`(: |- )(-?)([0-9])`)

// fastDecoderVariants returns data with each line indented one and two columns deeper and one column shallower, and with its numbers written with a leading zero, which are the edits the fast decoder used to read differently from yaml.v3.
func fastDecoderVariants(data []byte) [][]byte {
	out := [][]byte{fastSeedNumber.ReplaceAll(data, []byte("${1}${2}0${3}"))}
	lines := bytes.SplitAfter(data, []byte("\n"))
	for i, line := range lines {
		for _, edit := range [][]byte{[]byte(" "), []byte("  "), nil} {
			var changed []byte
			switch {
			case edit != nil:
				changed = append(append([]byte(nil), edit...), line...)
			case bytes.HasPrefix(line, []byte(" ")):
				changed = line[1:]
			default:
				continue
			}
			variant := make([]byte, 0, len(data)+2)
			for j, l := range lines {
				if j == i {
					variant = append(variant, changed...)
				} else {
					variant = append(variant, l...)
				}
			}
			out = append(out, variant)
		}
	}
	return out
}

func TestConfigYAMLFastDecoderAgreesWithYAMLv3(t *testing.T) {
	read := 0
	for _, seed := range fastDecoderSeeds(t) {
		if _, ok := tryUnmarshalConfigYAMLFast(seed); ok {
			read++
		}
		checkFastDecoderAgrees(t, seed)
		for _, variant := range fastDecoderVariants(seed) {
			checkFastDecoderAgrees(t, variant)
		}
	}
	// The comparison means nothing if the fast decoder declines everything; the first two seeds are its common case.
	if read < 2 {
		t.Fatalf("fast decoder read %d seeds, want at least 2", read)
	}
}

func FuzzConfigYAMLFastDecoderAgreesWithYAMLv3(f *testing.F) {
	for _, seed := range fastDecoderSeeds(f) {
		f.Add(seed)
		for _, variant := range fastDecoderVariants(seed) {
			f.Add(variant)
		}
	}
	f.Fuzz(checkFastDecoderAgrees)
}
