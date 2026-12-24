package animclip_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
)

// bobClip is the repro from issue #3253: a short pingPong bob and a linear drift inside a longer clip, plus a cycleOffset track whose first key comes after 0.
const bobClip = `type: animation
version: 1
length: 4
tracks:
  - property: "y"
    extrapolate: pingPong
    keys:
      - time: 0
        value: 0.5
        interp: smooth
      - time: 0.25
        value: 1.0
  - property: x
    extrapolate: linear
    keys:
      - time: 0
        value: -2
      - time: 1
        value: -1
  - property: rotation
    extrapolate: cycleOffset
    keys:
      - time: 1
        value: 0
      - time: 2
        value: 1
`

func sampleInto(t *testing.T, src string, at time.Duration) map[string]float64 {
	t.Helper()
	want := map[string]float64{}
	parseClip(t, src).Sample(float32(at.Seconds()), func(target, property string, v float32) {
		want[target+"/"+property] = float64(v)
	})
	return want
}

func assertMatches(t *testing.T, label string, got, want map[string]float64) {
	t.Helper()
	for k, w := range want {
		if g, ok := got[k]; !ok || !(math.Abs(g-w) <= 1e-4) {
			t.Fatalf("%s: %s = %v (set %t), want %v", label, k, g, ok, w)
		}
	}
}

func TestPlayerSeekExtrapolatesLikeSample(t *testing.T) {
	for _, loop := range []bool{false, true} {
		src := bobClip
		if loop {
			src += "loop: true\n"
		}
		got := map[string]float64{}
		p, err := animclip.NewPlayer(parseClip(t, src), bodyRegistry(t), recorder(got))
		if err != nil {
			t.Fatal(err)
		}
		for _, at := range []time.Duration{-500 * time.Millisecond, 0, 300 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second, 3900 * time.Millisecond, 4 * time.Second, 10500 * time.Millisecond} {
			p.Seek(at)
			// A looping player poses its end at exactly Length where Sample wraps to 0, so that one time compares against the clip's end pose.
			wantSrc := src
			if at == 4*time.Second {
				wantSrc = bobClip
			}
			assertMatches(t, "loop "+map[bool]string{false: "off", true: "on"}[loop]+" Seek("+at.String()+")", got, sampleInto(t, wantSrc, at))
		}
	}
	// The issue's expected pose at 3s: x drifted to 1, y back at 0.5.
	got := map[string]float64{}
	p, err := animclip.NewPlayer(parseClip(t, bobClip), bodyRegistry(t), recorder(got))
	if err != nil {
		t.Fatal(err)
	}
	p.Seek(3 * time.Second)
	if !(math.Abs(got["/x"]-1) <= 1e-4) || !(math.Abs(got["/y"]-0.5) <= 1e-4) {
		t.Fatalf("Seek(3s) x, y = %v, %v, want 1, 0.5", got["/x"], got["/y"])
	}
}

func TestPlayerUpdateExtrapolatesLikeSeek(t *testing.T) {
	played := map[string]float64{}
	p, err := animclip.NewPlayer(parseClip(t, bobClip), bodyRegistry(t), recorder(played))
	if err != nil {
		t.Fatal(err)
	}
	sought := map[string]float64{}
	ref, err := animclip.NewPlayer(parseClip(t, bobClip), bodyRegistry(t), recorder(sought))
	if err != nil {
		t.Fatal(err)
	}
	p.Play()
	for !p.Done() {
		p.Update(time.Second / 60)
		ref.Seek(p.Time())
		assertMatches(t, "Update at "+p.Time().String(), played, sought)
	}
	// Restart writes the start pose, including a cycleOffset track that extrapolates back before its first key.
	p.Restart()
	if !(math.Abs(played["/rotation"]+1) <= 1e-4) {
		t.Fatalf("rotation after Restart = %v, want -1", played["/rotation"])
	}
}

func TestPlayerQueuedClipExtrapolatesOnlyWhilePlaying(t *testing.T) {
	const first = `type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - time: 0
        value: 0
      - time: 1
        value: 10
`
	const second = `type: animation
version: 1
length: 2
tracks:
  - property: x
    extrapolate: cycle
    keys:
      - time: 0
        value: 100
      - time: 0.5
        value: 200
`
	got := map[string]float64{}
	p, err := animclip.NewPlayer(parseClip(t, first), bodyRegistry(t), recorder(got))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Queue(parseClip(t, second)); err != nil {
		t.Fatal(err)
	}
	// The queued clip's cycle track must not write x while the first clip plays.
	p.Seek(800 * time.Millisecond)
	if !(math.Abs(got["/x"]-8) <= 1e-4) {
		t.Fatalf("x at 0.8s of the first clip = %v, want 8", got["/x"])
	}
	p.Play()
	for p.Clip().Length == 1 {
		p.Update(100 * time.Millisecond)
	}
	// Now on the queued clip: its cycle track repeats past its last key.
	p.Seek(750 * time.Millisecond)
	if !(math.Abs(got["/x"]-150) <= 1e-4) {
		t.Fatalf("x at 0.75s of the queued clip = %v, want 150", got["/x"])
	}

	// Going the other way, the first clip's extrapolated track stops writing once the queue advances.
	got = map[string]float64{}
	p, err = animclip.NewPlayer(parseClip(t, second), bodyRegistry(t), recorder(got))
	if err != nil {
		t.Fatal(err)
	}
	const yOnly = `type: animation
version: 1
length: 1
tracks:
  - property: "y"
    keys:
      - time: 0
        value: 0
      - time: 1
        value: 1
`
	if err := p.Queue(parseClip(t, yOnly)); err != nil {
		t.Fatal(err)
	}
	p.Play()
	for p.Clip().Length == 2 {
		p.Update(100 * time.Millisecond)
	}
	x := got["/x"]
	p.Seek(300 * time.Millisecond)
	if got["/x"] != x {
		t.Fatalf("x changed from %v to %v after the queue moved past the clip that animates it", x, got["/x"])
	}
}

func TestPlayerExtrapolatesEachSideWithCycleLimit(t *testing.T) {
	// Only the after side cycles, twice, so the track holds its first key before 1s and its last key from 3s.
	const clip = `type: animation
version: 1
length: 5
tracks:
  - property: x
    extrapolateAfter: cycle
    cyclesAfter: 2
    keys:
      - time: 1
        value: 0
      - time: 2
        value: 10
`
	got := map[string]float64{}
	p, err := animclip.NewPlayer(parseClip(t, clip), bodyRegistry(t), recorder(got))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		at   time.Duration
		want float64
	}{
		{500 * time.Millisecond, 0}, {1500 * time.Millisecond, 5}, {2250 * time.Millisecond, 2.5}, {3500 * time.Millisecond, 5}, {4500 * time.Millisecond, 10},
	} {
		p.Seek(tc.at)
		if !(math.Abs(got["/x"]-tc.want) <= 1e-4) {
			t.Errorf("Seek(%v) x = %v, want %v", tc.at, got["/x"], tc.want)
		}
		assertMatches(t, "Seek("+tc.at.String()+")", got, sampleInto(t, clip, tc.at))
	}
}

func TestRootMotionExtrapolatesOneSide(t *testing.T) {
	// Only the before side is linear: x runs at 20/s from -10 at 0s up to the first key at 0.5s, so root motion over the first 0.25s moves 5.
	const clip = `type: animation
version: 1
length: 1
tracks:
  - property: x
    extrapolateBefore: linear
    keys:
      - time: 0.5
        value: 0
      - time: 1
        value: 10
`
	p, err := animclip.NewPlayer(parseClip(t, clip), nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithRootMotion("")
	p.Play()
	p.Update(250 * time.Millisecond)
	if dx, _, _ := p.ConsumeRootMotion(); !(math.Abs(dx-5) <= 1e-4) {
		t.Fatalf("root motion dx over the extrapolated first 0.25s = %v, want 5", dx)
	}
}
