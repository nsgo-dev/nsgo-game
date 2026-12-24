package vehicle3d_test

import (
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
)

func sampleTrack() *vehicle3d.Track {
	rot45 := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/4))
	return &vehicle3d.Track{
		Version: vehicle3d.TrackVersion,
		Name:    "test-circuit",
		Laps:    3,
		Checkpoints: []vehicle3d.CheckpointGate{
			{
				Name:        "start-finish",
				Center:      [3]float32{0, 1, 10},
				HalfExtents: [3]float32{7, 2, 0.5},
			},
			{
				Name:        "angled-gate",
				Center:      [3]float32{15.25, 1, -20.5},
				HalfExtents: [3]float32{6, 2, 0.5},
				Rotation:    [4]float32{rot45.X, rot45.Y, rot45.Z, rot45.W},
			},
			{
				Name:        "identity-explicit",
				Center:      [3]float32{30, 1, 0},
				HalfExtents: [3]float32{7, 2, 0.5},
				Rotation:    [4]float32{0, 0, 0, 1},
			},
		},
		RacingLine: []vehicle3d.Waypoint{
			{Position: [3]float32{0, 0, 14}, TargetSpeed: 22},
			{Position: [3]float32{15, 0, -20}, TargetSpeed: 13.5},
			{Position: [3]float32{30, 0, 0}},
		},
	}
}

func TestTrackFixtureRoundTrip(t *testing.T) {
	data, err := os.ReadFile("testdata/stadium.track.yaml")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := vehicle3d.ParseTrack(data)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Version != vehicle3d.TrackVersion || tr.Name != "stadium" || tr.Laps != 2 {
		t.Fatalf("unexpected header: %+v", tr)
	}
	if len(tr.Checkpoints) != 4 || len(tr.RacingLine) != 6 {
		t.Fatalf("unexpected counts: %d checkpoints, %d waypoints", len(tr.Checkpoints), len(tr.RacingLine))
	}
	out, err := tr.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != string(data) {
		t.Fatalf("Encode changed testdata/stadium.track.yaml:\n%s", out)
	}
}

func TestTrackRoundTrip(t *testing.T) {
	tr := sampleTrack()
	a, err := tr.Encode()
	if err != nil {
		t.Fatal(err)
	}
	encFn, err := vehicle3d.EncodeTrack(tr)
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(encFn) {
		t.Fatal("(*Track).Encode and EncodeTrack produced different bytes")
	}
	if !strings.HasPrefix(string(a), vehicle3d.TrackSchemaComment+"\n") {
		t.Fatalf("encoded track missing schema comment header:\n%s", a)
	}
	if !strings.Contains(string(a), "center: [0, 1, 10]") {
		t.Fatalf("checkpoint center is not flow-style:\n%s", a)
	}
	got, err := vehicle3d.ParseTrack(a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, tr) {
		t.Fatalf("round trip changed track:\n got %+v\nwant %+v", got, tr)
	}
	b, err := got.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Fatal("EncodeTrack is not deterministic")
	}

	// Minimal track without name, laps, rotations, or racingLine also round-trips cleanly.
	minimal := &vehicle3d.Track{
		Version: vehicle3d.TrackVersion,
		Checkpoints: []vehicle3d.CheckpointGate{
			{Center: [3]float32{0, 1, 0}, HalfExtents: [3]float32{5, 2, 0.5}},
			{Center: [3]float32{0, 1, -20}, HalfExtents: [3]float32{5, 2, 0.5}},
		},
	}
	minBytes, err := minimal.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(minBytes), "laps:") || strings.Contains(string(minBytes), "rotation:") || strings.Contains(string(minBytes), "racingLine:") {
		t.Fatalf("minimal track wrote omitted optional fields:\n%s", minBytes)
	}
	minGot, err := vehicle3d.ParseTrack(minBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(minGot, minimal) {
		t.Fatalf("minimal round trip mismatch:\n got %+v\nwant %+v", minGot, minimal)
	}

	// Unnormalized finite rotation round-trips losslessly.
	unnorm := &vehicle3d.Track{
		Version: vehicle3d.TrackVersion,
		Checkpoints: []vehicle3d.CheckpointGate{
			{Center: [3]float32{0, 1, 0}, HalfExtents: [3]float32{5, 2, 0.5}, Rotation: [4]float32{0, 2, 0, 2}},
			{Center: [3]float32{0, 1, -20}, HalfExtents: [3]float32{5, 2, 0.5}},
		},
	}
	unnormBytes, err := unnorm.Encode()
	if err != nil {
		t.Fatal(err)
	}
	unnormGot, err := vehicle3d.ParseTrack(unnormBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(unnormGot, unnorm) {
		t.Fatalf("unnormalized rotation round trip mismatch:\n got %+v\nwant %+v", unnormGot, unnorm)
	}

	// Negative zero (-0.0) normalizes to +0.0 on center, rotation, position, and targetSpeed.
	negZero := float32(math.Copysign(0, -1))
	nzTrack := &vehicle3d.Track{
		Version: vehicle3d.TrackVersion,
		Checkpoints: []vehicle3d.CheckpointGate{
			{
				Center:      [3]float32{negZero, 1, negZero},
				HalfExtents: [3]float32{5, 2, 0.5},
				Rotation:    [4]float32{negZero, 0, negZero, 1},
			},
			{
				Center:      [3]float32{0, 1, -20},
				HalfExtents: [3]float32{5, 2, 0.5},
			},
		},
		RacingLine: []vehicle3d.Waypoint{
			{Position: [3]float32{negZero, negZero, 10}, TargetSpeed: negZero},
		},
	}
	nzBytes, err := nzTrack.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(nzBytes), "-0") {
		t.Fatalf("encoded track kept negative zero:\n%s", nzBytes)
	}
	nzParsed, err := vehicle3d.ParseTrack([]byte("version: 1\ncheckpoints:\n  - center: [-0.0, 1, -0.0]\n    halfExtents: [5, 2, 0.5]\n    rotation: [-0.0, 0, -0.0, 1]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\nracingLine:\n  - position: [-0.0, -0.0, 10]\n    targetSpeed: -0.0\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []float32{
		nzParsed.Checkpoints[0].Center[0],
		nzParsed.Checkpoints[0].Center[2],
		nzParsed.Checkpoints[0].Rotation[0],
		nzParsed.Checkpoints[0].Rotation[2],
		nzParsed.RacingLine[0].Position[0],
		nzParsed.RacingLine[0].Position[1],
		nzParsed.RacingLine[0].TargetSpeed,
	} {
		if math.Signbit(float64(f)) {
			t.Fatalf("parsed track preserved negative zero: %v", f)
		}
	}
	nzReencoded, err := nzParsed.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if string(nzReencoded) != string(nzBytes) {
		t.Fatalf("-0.0 normalization round-trip mismatch:\ngot:\n%s\nwant:\n%s", nzReencoded, nzBytes)
	}
}

func TestCheckpointGateQuat(t *testing.T) {
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	wantNorm := (physics3d.Quat{Y: 2, W: 2}).Norm()

	for _, tc := range []struct {
		name string
		rot  [4]float32
		want physics3d.Quat
	}{
		{"zero", [4]float32{0, 0, 0, 0}, physics3d.QuatIdentity()},
		{"identity", [4]float32{0, 0, 0, 1}, physics3d.QuatIdentity()},
		{"neg-identity", [4]float32{0, 0, 0, -1}, physics3d.QuatIdentity()},
		{"unnormalized", [4]float32{0, 2, 0, 2}, wantNorm},
		{"tiny", [4]float32{0, 1e-10, 0, 0}, physics3d.QuatIdentity()},
		{"overflow", [4]float32{1e30, 0, 0, 1e30}, physics3d.QuatIdentity()},
		{"nan-x", [4]float32{nan, 0, 0, 1}, physics3d.QuatIdentity()},
		{"nan-w", [4]float32{0, 0, 0, nan}, physics3d.QuatIdentity()},
		{"pos-inf", [4]float32{0, posInf, 0, 1}, physics3d.QuatIdentity()},
		{"neg-inf", [4]float32{0, 0, negInf, 1}, physics3d.QuatIdentity()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := vehicle3d.CheckpointGate{Rotation: tc.rot}
			got := g.Quat()
			if got != tc.want {
				t.Fatalf("Quat(%v) = %v, want %v", tc.rot, got, tc.want)
			}
		})
	}
}

func TestParseTrackRejects(t *testing.T) {
	base := "version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n"
	cases := []struct {
		name      string
		doc       string
		wantField string
		wantLine  int
	}{
		{"empty", "  \n", "", 0},
		{"comments only", "# just a comment\n# another\n", "", 0},
		{"top-level null", "null\n", "", 1},
		{"top-level tilde", "~\n", "", 1},
		{"not yaml", "{", "", 0},
		{"trailing doc", base + "---\nversion: 1\n", "", 0},
		{"duplicate key", base + "laps: 2\nlaps: 3\n", "", 0},
		{"no version", "checkpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "version", 0},
		{"bad version", strings.Replace(base, "version: 1", "version: 2", 1), "version", 1},
		{"fractional version 1.5", strings.Replace(base, "version: 1", "version: 1.5", 1), "version", 1},
		{"fractional version 0.5", strings.Replace(base, "version: 1", "version: 0.5", 1), "version", 1},
		{"string version", strings.Replace(base, "version: 1", `version: "1"`, 1), "version", 1},
		{"unknown top field", base + "surface: asphalt\n", "", 7},
		{"unknown checkpoint field", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    width: 10", 1), "", 5},
		{"unknown waypoint field", base + "racingLine:\n  - position: [0, 0, 0]\n    banking: 5\n", "", 9},
		{"zero laps", "version: 1\nlaps: 0\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 2},
		{"negative laps", "version: 1\nlaps: -2\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 2},
		{"fractional laps 2.7", "version: 1\nlaps: 2.7\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 2},
		{"fractional laps -0.5", "version: 1\nlaps: -0.5\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 2},
		{"null laps", "version: 1\nlaps: null\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 2},
		{"full-uri null laps", "version: 1\nlaps: !<tag:yaml.org,2002:null> \"\"\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 2},
		{"string laps", "version: 1\nlaps: \"two\"\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 2},
		{"no checkpoints", "version: 1\ncheckpoints: []\n", "checkpoints", 2},
		{"one checkpoint", "version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n", "checkpoints", 2},
		{"null checkpoint item", "version: 1\ncheckpoints:\n  - null\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "checkpoints[0]", 3},
		{"omitted center", "version: 1\ncheckpoints:\n  - halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "checkpoints[0].center", 3},
		{"null center", "version: 1\ncheckpoints:\n  - center: null\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "checkpoints[0].center", 3},
		{"omitted halfExtents", "version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "checkpoints[0].halfExtents", 3},
		{"null halfExtents", "version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: null\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "checkpoints[0].halfExtents", 4},
		{"short center", strings.Replace(base, "center: [0, 1, 0]", "center: [0, 1]", 1), "checkpoints[0].center", 3},
		{"short halfExtents", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2]", 1), "checkpoints[0].halfExtents", 4},
		{"nan center", strings.Replace(base, "center: [0, 1, 0]", "center: [.nan, 1, 0]", 1), "checkpoints[0].center[0]", 3},
		{"inf center", strings.Replace(base, "center: [0, 1, -20]", "center: [0, .inf, -20]", 1), "checkpoints[1].center[1]", 5},
		{"float32 overflow center", strings.Replace(base, "center: [0, 1, 0]", "center: [1e39, 1, 1]", 1), "", 0},
		{"float32 overflow halfExtents", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [1e39, 1, 1]", 1), "", 0},
		{"zero halfExtent", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 0, 0.5]", 1), "checkpoints[0].halfExtents[1]", 4},
		{"neg halfExtent", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [-5, 2, 0.5]", 1), "checkpoints[0].halfExtents[0]", 4},
		{"short rotation", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    rotation: [0, 0, 1]", 1), "checkpoints[0].rotation", 5},
		{"5-element rotation", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    rotation: [0, 0, 0, 1, 0]", 1), "checkpoints[0].rotation", 5},
		{"null rotation", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    rotation: null", 1), "checkpoints[0].rotation", 5},
		{"full-uri null rotation", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    rotation: !<tag:yaml.org,2002:null> \"\"", 1), "checkpoints[0].rotation", 5},
		{"explicit zero rotation", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    rotation: [0, 0, 0, 0]", 1), "checkpoints[0].rotation", 5},
		{"tiny rotation", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    rotation: [0, 1e-6, 0, 0]", 1), "checkpoints[0].rotation", 5},
		{"overflow rotation", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    rotation: [1e30, 0, 0, 1e30]", 1), "checkpoints[0].rotation", 5},
		{"nan rotation", strings.Replace(base, "halfExtents: [5, 2, 0.5]", "halfExtents: [5, 2, 0.5]\n    rotation: [0, .nan, 0, 1]", 1), "checkpoints[0].rotation[1]", 5},
		{"null racingLine", base + "racingLine: null\n", "racingLine", 7},
		{"empty waypoint mapping", base + "racingLine:\n  - {}\n", "racingLine[0].position", 8},
		{"null waypoint item", base + "racingLine:\n  - null\n", "racingLine[0]", 8},
		{"omitted waypoint position", base + "racingLine:\n  - targetSpeed: 10\n", "racingLine[0].position", 8},
		{"null waypoint position", base + "racingLine:\n  - position: null\n", "racingLine[0].position", 8},
		{"short waypoint position", base + "racingLine:\n  - position: [0, 0]\n", "racingLine[0].position", 8},
		{"nan waypoint position", base + "racingLine:\n  - position: [0, 0, .nan]\n", "racingLine[0].position[2]", 8},
		{"negative targetSpeed", base + "racingLine:\n  - position: [0, 0, 0]\n    targetSpeed: -1\n", "racingLine[0].targetSpeed", 9},
		{"inf targetSpeed", base + "racingLine:\n  - position: [0, 0, 0]\n    targetSpeed: .inf\n", "racingLine[0].targetSpeed", 9},
		{"float32 overflow targetSpeed", base + "racingLine:\n  - position: [0, 0, 0]\n    targetSpeed: 1e39\n", "", 0},
		{"merge zero rotation", "version: 1\ncheckpoints:\n  - &g0\n    center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n    rotation: [0, 0, 0, 0]\n  - <<: *g0\n    center: [0, 1, -20]\n", "checkpoints[0].rotation", 6},
		{"merge inherited zero rotation", "version: 1\ncheckpoints:\n  - &g0\n    center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n    rotation: [0, 0, 0, 1]\n  - &g1\n    center: [0, 1, -10]\n    halfExtents: [5, 2, 0.5]\n    rotation: [0, 0, 0, 0]\n  - <<: *g1\n    center: [0, 1, -20]\n", "checkpoints[1].rotation", 10},
		{"merge root zero laps", "<<: {laps: 0}\nversion: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 1},
		{"merge sequence zero laps", "<<: [{name: oval}, {laps: 0}]\nversion: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n", "laps", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := vehicle3d.ParseTrack([]byte(tc.doc))
			if err == nil {
				t.Fatalf("ParseTrack accepted invalid document:\n%s", tc.doc)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.Fix == "" {
				t.Fatalf("expected non-empty Fix on error: %v", err)
			}
			if tc.wantField != "" && le.Field != tc.wantField {
				t.Fatalf("Field = %q, want %q (err: %v)", le.Field, tc.wantField, err)
			}
			if tc.wantLine > 0 && le.Line != tc.wantLine {
				t.Fatalf("Line = %d, want %d (err: %v)", le.Line, tc.wantLine, err)
			}
		})
	}

	// Merge precedence: direct key overrides merged zero; earlier merge source overrides later merge source.
	t.Run("merge precedence valid override", func(t *testing.T) {
		doc := `version: 1
<<: [{laps: 3}, {laps: 0}]
checkpoints:
  - &base
    center: [0, 1, 0]
    halfExtents: [5, 2, 0.5]
  - <<: *base
    center: [0, 1, -20]
`
		tr, err := vehicle3d.ParseTrack([]byte(doc))
		if err != nil {
			t.Fatalf("expected valid merge precedence track, got: %v", err)
		}
		if tr.Laps != 3 || len(tr.Checkpoints) != 2 || tr.Checkpoints[1].HalfExtents != [3]float32{5, 2, 0.5} {
			t.Fatalf("unexpected merged track: %+v", tr)
		}
	})
}

func TestTrackValidateBoundsAndNil(t *testing.T) {
	var nilTrack *vehicle3d.Track
	if nilTrack.Validate() == nil {
		t.Fatal("nil Track validated")
	}
	if _, err := nilTrack.Encode(); err == nil {
		t.Fatal("nil Track encoded")
	}

	tooManyCP := &vehicle3d.Track{
		Version:     vehicle3d.TrackVersion,
		Checkpoints: make([]vehicle3d.CheckpointGate, 257),
	}
	for i := range tooManyCP.Checkpoints {
		tooManyCP.Checkpoints[i] = vehicle3d.CheckpointGate{HalfExtents: [3]float32{1, 1, 1}}
	}
	if err := tooManyCP.Validate(); err == nil {
		t.Fatal("Validate accepted 257 checkpoints")
	}

	tooManyWP := sampleTrack()
	tooManyWP.RacingLine = make([]vehicle3d.Waypoint, 16385)
	if err := tooManyWP.Validate(); err == nil {
		t.Fatal("Validate accepted 16385 waypoints")
	}

	// Null/empty racingLine normalizes to nil for round-trip stability.
	tr, err := vehicle3d.ParseTrack([]byte("version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\nracingLine: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if tr.RacingLine != nil {
		t.Fatalf("empty racingLine was not normalized to nil: %#v", tr.RacingLine)
	}
}

func TestTrackAddToWorldAndNewRaceFromTrack(t *testing.T) {
	tr := sampleTrack()

	if got := (*vehicle3d.Track)(nil).AddToWorld(physics3d.NewWorld()); got != nil {
		t.Fatalf("nil Track AddToWorld = %v, want nil", got)
	}
	if got := tr.AddToWorld(nil); got != nil {
		t.Fatalf("AddToWorld(nil) = %v, want nil", got)
	}
	if got := (&vehicle3d.Track{}).AddToWorld(physics3d.NewWorld()); got != nil {
		t.Fatalf("empty Track AddToWorld = %v, want nil", got)
	}

	// NewRaceFromTrack rejects nil world and invalid track without mutating world.
	if _, err := vehicle3d.NewRaceFromTrack(nil, tr); err == nil {
		t.Fatal("NewRaceFromTrack(nil, tr) succeeded")
	}
	wErr := physics3d.NewWorld()
	bad := sampleTrack()
	bad.Checkpoints[1].HalfExtents[0] = 0
	if _, err := vehicle3d.NewRaceFromTrack(wErr, bad); err == nil {
		t.Fatal("NewRaceFromTrack accepted invalid track")
	}
	if len(wErr.Bodies()) != 0 {
		t.Fatalf("failed NewRaceFromTrack leaked %d bodies into world", len(wErr.Bodies()))
	}

	// AddToWorld creates static trigger box bodies with matching center, halfExtents, and orientation.
	w := physics3d.NewWorld()
	cps := tr.AddToWorld(w)
	if len(cps) != len(tr.Checkpoints) {
		t.Fatalf("AddToWorld returned %d bodies, want %d", len(cps), len(tr.Checkpoints))
	}
	for i, cp := range cps {
		g := tr.Checkpoints[i]
		if cp == nil || !cp.Static || !cp.IsTrigger || cp.Tag != "checkpoint" {
			t.Fatalf("checkpoint %d body flags invalid: %+v", i, cp)
		}
		wantPos := physics3d.Vec3{X: g.Center[0], Y: g.Center[1], Z: g.Center[2]}
		if cp.Pos != wantPos {
			t.Fatalf("checkpoint %d Pos = %v, want %v", i, cp.Pos, wantPos)
		}
		if cp.Shape.Kind != physics3d.ShapeBox || cp.Shape.Box.HalfExtents != (physics3d.Vec3{X: g.HalfExtents[0], Y: g.HalfExtents[1], Z: g.HalfExtents[2]}) {
			t.Fatalf("checkpoint %d Shape = %+v", i, cp.Shape)
		}
		if !(cp.Rot.AngleTo(g.Quat()) <= 1e-5) {
			t.Fatalf("checkpoint %d Rot = %v, want %v", i, cp.Rot, g.Quat())
		}
	}

	// NewRaceFromTrack uses track.Laps when set and defaults to 1 when track.Laps == 0.
	wRace := physics3d.NewWorld()
	race, err := vehicle3d.NewRaceFromTrack(wRace, tr)
	if err != nil {
		t.Fatal(err)
	}
	if race.Laps != 3 || len(race.Checkpoints) != len(tr.Checkpoints) {
		t.Fatalf("race = (Laps=%d, Checkpoints=%d), want (3, %d)", race.Laps, len(race.Checkpoints), len(tr.Checkpoints))
	}

	trDefault := sampleTrack()
	trDefault.Laps = 0
	wDefault := physics3d.NewWorld()
	raceDefault, err := vehicle3d.NewRaceFromTrack(wDefault, trDefault)
	if err != nil {
		t.Fatal(err)
	}
	if raceDefault.Laps != 1 {
		t.Fatalf("default laps = %d, want 1", raceDefault.Laps)
	}
}

// trackLineDriver drives a car along a parsed Track.RacingLine using each waypoint's
// Position and TargetSpeed.
type trackLineDriver struct {
	car  *vehicle3d.Vehicle
	line []vehicle3d.Waypoint
	next int
	axes map[string]float64
}

var _ replay.ActionSource = (*trackLineDriver)(nil)

func newTrackLineDriver(car *vehicle3d.Vehicle, line []vehicle3d.Waypoint) *trackLineDriver {
	return &trackLineDriver{car: car, line: line, axes: map[string]float64{}}
}

func (d *trackLineDriver) Step() {
	pos := d.car.Body.Pos
	flat := func(v physics3d.Vec3) physics3d.Vec3 { return physics3d.Vec3{X: v.X, Z: v.Z} }
	wpVec := func(wp vehicle3d.Waypoint) physics3d.Vec3 {
		return physics3d.Vec3{X: wp.Position[0], Y: wp.Position[1], Z: wp.Position[2]}
	}
	for range d.line {
		if flat(wpVec(d.line[d.next]).Sub(pos)).Len() > 7 {
			break
		}
		d.next = (d.next + 1) % len(d.line)
	}
	to := flat(wpVec(d.line[d.next]).Sub(pos)).Norm()
	fwd := flat(d.car.Forward()).Norm()
	cross := fwd.Cross(to).Y
	dot := fwd.Dot(to)
	angle := float32(math.Atan2(float64(cross), float64(dot)))
	steer := max(-1, min(1, -angle*2))

	target := d.line[d.next].TargetSpeed
	if target == 0 {
		target = 18
	}
	speed := d.car.Speed()
	throttle := max(0, min(1, (target-speed)*0.5))
	brake := max(0, min(1, (speed-target-1)*0.3))
	d.axes["throttle"] = float64(throttle)
	d.axes["brake"] = float64(brake)
	d.axes["steer"] = float64(steer)
}

func (d *trackLineDriver) Pressed(string) bool      { return false }
func (d *trackLineDriver) JustPressed(string) bool  { return false }
func (d *trackLineDriver) JustReleased(string) bool { return false }
func (d *trackLineDriver) Axis(name string) float64 { return d.axes[name] }

// TestTrackParsedRaceWithRotatedGatesAndRacingLine is the issue #4457 acceptance test:
// a 45-degree rotated track with rotated checkpoint gates and a racing line round-trips
// through Encode / ParseTrack, builds a Race via NewRaceFromTrack, and counts laps for
// a car driving the parsed racing line identically to one built directly in code.
func TestTrackParsedRaceWithRotatedGatesAndRacingLine(t *testing.T) {
	rot45 := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/4))
	rot90 := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/2))
	rot135 := rot45.Mul(rot90)

	vec3Arr := func(v physics3d.Vec3) [3]float32 { return [3]float32{v.X, v.Y, v.Z} }
	quatArr := func(q physics3d.Quat) [4]float32 { return [4]float32{q.X, q.Y, q.Z, q.W} }

	basePts := stadium()
	line := make([]vehicle3d.Waypoint, len(basePts))
	for i, p := range basePts {
		speed := float32(22)
		if p.Z <= -trackHalf || p.Z >= trackHalf {
			speed = 13
		}
		line[i] = vehicle3d.Waypoint{
			Position:    vec3Arr(rot45.RotateVec(p)),
			TargetSpeed: speed,
		}
	}

	authored := &vehicle3d.Track{
		Version: vehicle3d.TrackVersion,
		Name:    "rotated-stadium",
		Laps:    2,
		Checkpoints: []vehicle3d.CheckpointGate{
			{
				Name:        "start-finish",
				Center:      vec3Arr(rot45.RotateVec(physics3d.Vec3{Y: 1, Z: 17})),
				HalfExtents: [3]float32{7, 2, 0.5},
				Rotation:    quatArr(rot45),
			},
			{
				Name:        "straight-1",
				Center:      vec3Arr(rot45.RotateVec(physics3d.Vec3{Y: 1, Z: 0})),
				HalfExtents: [3]float32{7, 2, 0.5},
				Rotation:    quatArr(rot45),
			},
			{
				Name:        "far-hairpin",
				Center:      vec3Arr(rot45.RotateVec(physics3d.Vec3{X: trackRadius, Y: 1, Z: -trackHalf - trackRadius})),
				HalfExtents: [3]float32{7, 2, 0.5},
				Rotation:    quatArr(rot135),
			},
			{
				Name:        "back-straight",
				Center:      vec3Arr(rot45.RotateVec(physics3d.Vec3{X: 2 * trackRadius, Y: 1, Z: 0})),
				HalfExtents: [3]float32{7, 2, 0.5},
				Rotation:    quatArr(rot45),
			},
		},
		RacingLine: line,
	}

	raw, err := authored.Encode()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := vehicle3d.ParseTrack(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parsed, authored) {
		t.Fatalf("parsed track differs from authored track")
	}

	run := func(tr *vehicle3d.Track) (pose, []int) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(120, 1, 120), physics3d.Vec3{Y: -1}))

		race, err := vehicle3d.NewRaceFromTrack(w, tr)
		if err != nil {
			t.Fatal(err)
		}
		car, err := vehicle3d.New(w, vehicle3d.ReferenceConfig(), rot45.RotateVec(physics3d.Vec3{Y: 0.62, Z: 14}), rot45)
		if err != nil {
			t.Fatal(err)
		}
		enterCounts := make([]int, len(race.Checkpoints))
		w.OnTrigger = func(ev physics3d.ContactEvent) {
			if ev.Kind == physics3d.ContactEnter && ev.IsTrigger {
				for i, cp := range race.Checkpoints {
					if (ev.BodyA == car.Body && ev.BodyB == cp) || (ev.BodyB == car.Body && ev.BodyA == cp) {
						enterCounts[i]++
					}
				}
			}
			race.Observe(ev)
		}
		racer := race.AddRacer(car.Body, "ai")
		d := newTrackLineDriver(car, tr.RacingLine)
		controls := vehicle3d.DefaultControls()

		for i := 0; i < 40*rate && !racer.Finished; i++ {
			d.Step()
			car.SetInput(controls.Read(d))
			race.Tick()
			car.Step(w, dt)
			w.Step(dt)
		}
		if !racer.Finished || racer.Laps != 2 {
			t.Fatalf("car did not finish 2 laps in 40 s: %+v (enterCounts=%v)", racer, enterCounts)
		}
		b := car.Body
		return pose{
			Pos: b.Pos, Rot: b.Rot, Vel: b.Vel, AngVel: b.AngVel,
			Laps: racer.Laps, Best: racer.BestLap, Last: racer.LastLap, Finish: racer.FinishStep,
		}, enterCounts
	}

	parsedPose, parsedCounts := run(parsed)
	directPose, directCounts := run(authored)
	if parsedPose != directPose {
		t.Fatalf("parsed track race differs from direct race:\nparsed: %+v\ndirect: %+v", parsedPose, directPose)
	}
	for i, c := range parsedCounts {
		if c != 2 || directCounts[i] != 2 {
			t.Fatalf("checkpoint %d enter counts: parsed=%d direct=%d, want 2", i, c, directCounts[i])
		}
	}
}

func FuzzParseTrack(f *testing.F) {
	if data, err := os.ReadFile("testdata/stadium.track.yaml"); err == nil {
		f.Add(data)
	}
	f.Add([]byte("version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n"))
	f.Add([]byte("version: 1\nlaps: 0\ncheckpoints: []\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		tr, err := vehicle3d.ParseTrack(data)
		if err != nil {
			return
		}
		out, err := tr.Encode()
		if err != nil {
			t.Fatalf("parsed track does not encode: %v", err)
		}
		again, err := vehicle3d.ParseTrack(out)
		if err != nil {
			t.Fatalf("encoded track does not parse: %v\n%s", err, out)
		}
		if !reflect.DeepEqual(again, tr) {
			t.Fatalf("round trip changed track:\n%+v\n%+v", again, tr)
		}
		w := physics3d.NewWorld()
		if _, err := vehicle3d.NewRaceFromTrack(w, again); err != nil {
			t.Fatalf("valid track failed NewRaceFromTrack: %v", err)
		}
	})
}
