package detmath_test

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"hash/fnv"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/spatial"
	spatialindex "github.com/nsgo-dev/nsgo-game/pkg/spatial/index"
	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
	"github.com/nsgo-dev/nsgo/core"
)

// TestSimulationHelpersGolden keeps the deterministic gameplay helpers stable
// across amd64 and arm64. The same inputs and seed must produce the same bits
// on both CI architectures.
func TestSimulationHelpersGolden(t *testing.T) {
	h := fnv.New64a()
	put64 := func(v uint64) { var b [8]byte; binary.LittleEndian.PutUint64(b[:], v); _, _ = h.Write(b[:]) }
	putFloat := func(v float64) { put64(math.Float64bits(v)) }
	putString := func(s string) {
		put64(uint64(len(s)))
		for i := range s {
			put64(uint64(s[i]))
		}
	}

	s := random.New(0x2732)
	for range 8 {
		putFloat(s.Range(-17.25, 91.5))
		putFloat(float64(s.Range32(-3.5, 7.25)))
	}
	for range 4 {
		p := spawn.RingPosition(s, spawn.Vec2{X: 3.25, Y: -8.5}, spawn.Rect{Min: spawn.Vec2{X: -20, Y: -10}, Max: spawn.Vec2{X: 40, Y: 30}}, 1.75)
		putFloat(p.X)
		putFloat(p.Y)
	}

	doc, err := loot.Parse([]byte(`version: 1
tables:
  - name: pity
    entries:
      - item: prize
        weight: 1
      - item: filler
        weight: 99
    pity:
      - name: prize
        item: prize
        softFrom: 2
        softStep: 0.125
`))
	if err != nil {
		t.Fatal(err)
	}
	lib, err := loot.New(doc)
	if err != nil {
		t.Fatal(err)
	}
	r := loot.NewRoller(lib, s.Fork("pity"))
	for range 12 {
		drops, err := r.Roll("pity")
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range drops {
			putString(d.Item)
			put64(uint64(d.Count))
		}
	}

	hash := spatial.NewHash[string](8)
	qt := spatial.NewQuadtree[string](core.Bounds{Origin: core.Point{X: -32, Y: -32}, Size: core.Size{Width: 64, Height: 64}}, 1, 4)
	for _, item := range []struct {
		id string
		b  core.Bounds
	}{
		{"a", core.Bounds{Origin: core.Point{X: -2, Y: -1}, Size: core.Size{Width: 3, Height: 4}}},
		{"b", core.Bounds{Origin: core.Point{X: 5, Y: 2}, Size: core.Size{Width: 2, Height: 2}}},
		{"c", core.Bounds{Origin: core.Point{X: 12, Y: -4}, Size: core.Size{Width: 3, Height: 3}}},
	} {
		hash.Insert(item.id, item.b)
		qt.Insert(item.id, item.b)
	}
	for _, id := range hash.QueryCircle(core.Point{X: 1, Y: 1}, 7, nil) {
		putString(id)
	}
	for _, id := range qt.QueryCircle(core.Point{X: 1, Y: 1}, 7, nil) {
		putString(id)
	}
	if id, dist, ok := hash.Nearest(core.Point{X: 4, Y: 0}, 20, nil); ok {
		putString(id)
		putFloat(float64(dist))
	}

	fhash := spatialindex.NewHash[string](8)
	fqt := spatialindex.NewQuadtree[string](spatialindex.Bounds{Origin: spatialindex.Point{X: -32, Y: -32}, Size: spatialindex.Size{Width: 64, Height: 64}}, 1, 4)
	for _, item := range []struct {
		id string
		b  spatialindex.Bounds
	}{
		{"a", spatialindex.Bounds{Origin: spatialindex.Point{X: -2, Y: -1}, Size: spatialindex.Size{Width: 3, Height: 4}}},
		{"b", spatialindex.Bounds{Origin: spatialindex.Point{X: 5, Y: 2}, Size: spatialindex.Size{Width: 2, Height: 2}}},
		{"c", spatialindex.Bounds{Origin: spatialindex.Point{X: 12, Y: -4}, Size: spatialindex.Size{Width: 3, Height: 3}}},
	} {
		fhash.Insert(item.id, item.b)
		fqt.Insert(item.id, item.b)
	}
	for _, id := range fhash.QueryCircle(spatialindex.Point{X: 1, Y: 1}, 7, nil) {
		putString(id)
	}
	for _, id := range fqt.QueryCircle(spatialindex.Point{X: 1, Y: 1}, 7, nil) {
		putString(id)
	}
	if id, dist, ok := fhash.Nearest(spatialindex.Point{X: 4, Y: 0}, 20, nil); ok {
		putString(id)
		putFloat(dist)
	}

	const want = uint64(0xbc800a01bb427834)
	if h.Sum64() != want {
		t.Fatalf("golden=%x, want %x", h.Sum64(), want)
	}
}

var fmaInstruction = regexp.MustCompile(`\sFN?M(ADD|SUB)[DS]\s`)
var objdumpHeader = regexp.MustCompile(`^TEXT (.+)\(SB\) (.+\.go)$`)
var objdumpLine = regexp.MustCompile(`^\s+\S+\.go:\d+\s`)

// TestNoFusedMultiplyAddOnArm64 disassembles the gameplay helper packages, the 2D vector math, RTS crowd, fog of war, 3D vehicle, Loop subdivision and gameui packages, and internal/detmath on arm64, where the compiler may contract multiply-add expressions into FMADD/FMSUB instructions, and fails on any contraction in non-test code or in this golden driver. A check's drawOnly files hold drawing code that never feeds simulation state, so they are not checked.
func TestNoFusedMultiplyAddOnArm64(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skipf("FMA contraction is checked on arm64, not %s", runtime.GOARCH)
	}
	goTool := testGoTool(t)
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Dir(filepath.Dir(root))
	if gomod, err := exec.Command(goTool, "env", "GOMOD").Output(); err == nil {
		if trimmed := strings.TrimSpace(string(gomod)); trimmed != "" && trimmed != os.DevNull {
			root = filepath.Dir(trimmed)
		}
	}
	checks := []struct {
		pkg      string
		symbols  string
		sentinel string
		drawOnly []string
	}{
		{"internal/detmath", `^github\.com/nsgo-dev/nsgo-game/internal/detmath(_test)?\.`, "detmath.Sincos(SB)", nil},
		{"pkg/random", `^github\.com/nsgo-dev/nsgo-game/pkg/random\.`, "random.(*Stream).Range(SB)", nil},
		{"pkg/spawn", `^github\.com/nsgo-dev/nsgo-game/pkg/spawn\.`, "spawn.RingPosition(SB)", nil},
		{"pkg/loot", `^github\.com/nsgo-dev/nsgo-game/pkg/loot\.`, "loot.(*Roller).pick(SB)", nil},
		{"pkg/spatial", `^github\.com/nsgo-dev/nsgo-game/pkg/spatial\.`, "spatial.circleIntersectsBounds(SB)", nil},
		{"pkg/spatial/index", `^github\.com/nsgo-dev/nsgo-game/pkg/spatial/index\.`, "index.circleIntersectsBounds(SB)", nil},
		{"pkg/math2d", `^github\.com/nsgo-dev/nsgo-game/pkg/math2d\.`, "math2d.Affine.Invert(SB)", nil},
		{"pkg/rts", `^github\.com/nsgo-dev/nsgo-game/pkg/rts\.`, "rts.(*Crowd).steer(SB)", []string{"draw.go"}},
		{"pkg/fog", `^github\.com/nsgo-dev/nsgo-game/pkg/fog\.`, "fog.(*Fog).cellAt(SB)", []string{"draw.go"}},
		{"pkg/vehicle3d", `^github\.com/nsgo-dev/nsgo-game/pkg/vehicle3d(_test)?\.`, "vehicle3d.(*Vehicle).Step(SB)", nil},
		{"internal/loopsubdiv", `^github\.com/nsgo-dev/nsgo-game/internal/loopsubdiv\.`, "loopsubdiv.loopSurface.subdivideTopology(SB)", nil},
		{"pkg/gameui", `^github\.com/nsgo-dev/nsgo-game/pkg/gameui\.`, "gameui.GuardQuit(SB)", nil},
		{"pkg/gameui/gamewidget", `^github\.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget\.`, "gamewidget.Viewport.Rect(SB)", nil},
	}
	for _, check := range checks {
		t.Run(check.pkg, func(t *testing.T) {
			pkg := check.pkg
			exe := filepath.Join(t.TempDir(), strings.ReplaceAll(pkg, "/", "_")+".test")
			build := exec.Command(goTool, "test", "-c", "-o", exe, "./"+pkg)
			build.Dir = root
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("go test -c %s: %v\n%s", pkg, err, out)
			}
			cmd := exec.Command(goTool, "tool", "objdump", "-s", check.symbols, exe)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("go tool objdump %s: %v\n%s", pkg, err, stderr.String())
			}

			instructions := 0
			var fn string
			checked := false
			var found []string
			sc := bufio.NewScanner(bytes.NewReader(out))
			sc.Buffer(make([]byte, 0, 1<<16), 1<<20)
			for sc.Scan() {
				line := sc.Text()
				if m := objdumpHeader.FindStringSubmatch(line); m != nil {
					fn = m[1]
					file := filepath.Base(m[2])
					checked = (!strings.HasSuffix(file, "_test.go") || file == "determinism_test.go") && !slices.Contains(check.drawOnly, file)
					continue
				}
				if !objdumpLine.MatchString(line) {
					continue
				}
				if !checked {
					continue
				}
				instructions++
				if fmaInstruction.MatchString(line) {
					found = append(found, fn+": "+strings.Join(strings.Fields(line), " "))
				}
			}
			if err := sc.Err(); err != nil {
				t.Fatalf("reading go tool objdump output for %s: %v", pkg, err)
			}
			if instructions == 0 || !bytes.Contains(out, []byte(check.sentinel)) {
				t.Fatalf("go tool objdump %s listed %d instructions without %s; the symbol filter no longer matches", pkg, instructions, check.sentinel)
			}
			if len(found) > 0 {
				t.Fatalf("fused multiply-add instructions found in %s:\n%s", pkg, strings.Join(found, "\n"))
			}
		})
	}
}

func testGoTool(t *testing.T) string {
	t.Helper()
	goTool := ""
	if root := os.Getenv("GOROOT"); root != "" {
		if p := filepath.Join(root, "bin", "go"); fileExists(p) {
			goTool = p
		}
	}
	if goTool == "" {
		p, err := exec.LookPath("go")
		if err != nil {
			t.Fatalf("go command not found, so the arm64 fused multiply-add check cannot run: %v", err)
		}
		goTool = p
	}
	out, err := exec.Command(goTool, "env", "GOVERSION").Output()
	if err != nil {
		t.Fatalf("%s env GOVERSION: %v", goTool, err)
	}
	if v := strings.TrimSpace(string(out)); !strings.HasPrefix(runtime.Version(), v) {
		t.Fatalf("%s is %s but this test was built with %s; run it with the toolchain that builds it", goTool, v, runtime.Version())
	}
	return goTool
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}
