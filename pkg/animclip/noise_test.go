package animclip_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
)

const noisyClip = `type: animation
version: 1
length: 2
loop: true
tracks:
  - property: x
    keys:
      - time: 0.5
        value: 10
      - time: 1.5
        value: 30
    noise:
      amplitude: 4
      frequency: 3
      seed: 11
      octaves: 2
  - property: y
    keys:
      - time: 0
        value: 5
`

func TestPlayerAddsTrackNoiseLikeSample(t *testing.T) {
	clip := parseClip(t, noisyClip)
	got := map[string]float64{}
	p, err := animclip.NewPlayer(clip, bodyRegistry(t), recorder(got))
	if err != nil {
		t.Fatal(err)
	}
	varied := false
	for ms := 0; ms < 2000; ms += 25 {
		at := time.Duration(ms) * time.Millisecond
		p.Seek(at)
		want := map[string]float64{}
		clip.Sample(float32(at.Seconds()), func(target, property string, v float32) {
			want[target+"/"+property] = float64(v)
		})
		for key, w := range want {
			if g, ok := got[key]; !ok || !(math.Abs(g-w) <= 1e-4) {
				t.Fatalf("at %v %s = %v (set %t), Sample gives %v", at, key, g, ok, w)
			}
		}
		if base := float64(clip.Tracks[0].Keys[0].Value); ms < 500 && math.Abs(got["/x"]-base) > 1e-6 {
			varied = true
		}
	}
	if !varied {
		t.Fatal("noise never moved x off its held first key")
	}
}
