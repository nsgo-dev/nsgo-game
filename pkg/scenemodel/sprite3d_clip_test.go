package scenemodel_test

import (
	"fmt"
	"image/color"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// spriteFrames returns the cell s draws for direction 0 at each of times.
func spriteFrames(s *scenemodel.Sprite3D, times ...time.Duration) []int {
	out := make([]int, len(times))
	for i, t := range times {
		s.Time = t
		out[i] = s.Frame()
	}
	return out
}

// tenthsFrom returns n times a tenth of a second apart, the first 50ms after start, so each falls inside a frame at 10 fps.
func tenthsFrom(start time.Duration, n int) []time.Duration {
	out := make([]time.Duration, n)
	for i := range out {
		out[i] = start + time.Duration(i)*100*time.Millisecond + 50*time.Millisecond
	}
	return out
}

// TestSprite3DRangeAndOneShot checks that a 4x2 sheet with range [4, 4] plays cells 4 to 7 only, looping by default and holding cell 7 with loop false, and that a sheet without a range still loops through every cell.
func TestSprite3DRangeAndOneShot(t *testing.T) {
	doc := sceneformat.Sprite3DDoc{Texture: "sheet.png", Frames: [2]int{4, 2}, FPS: 10, Range: &[2]int{4, 4}}
	looping := &scenemodel.Sprite3D{Doc: doc}
	if got, want := spriteFrames(looping, tenthsFrom(0, 9)...), []int{4, 5, 6, 7, 4, 5, 6, 7, 4}; !slices.Equal(got, want) {
		t.Errorf("looping range frames = %v, want %v", got, want)
	}
	once := false
	doc.Loop = &once
	oneShot := &scenemodel.Sprite3D{Doc: doc}
	if got, want := spriteFrames(oneShot, tenthsFrom(0, 9)...), []int{4, 5, 6, 7, 7, 7, 7, 7, 7}; !slices.Equal(got, want) {
		t.Errorf("one-shot range frames = %v, want %v", got, want)
	}
	if got := spriteFrames(oneShot, time.Hour); got[0] != 7 {
		t.Errorf("one-shot frame after an hour = %d, want 7", got[0])
	}

	whole := &scenemodel.Sprite3D{Doc: sceneformat.Sprite3DDoc{Texture: "sheet.png", Frames: [2]int{4, 2}, FPS: 10}}
	if got, want := spriteFrames(whole, tenthsFrom(0, 10)...), []int{0, 1, 2, 3, 4, 5, 6, 7, 0, 1}; !slices.Equal(got, want) {
		t.Errorf("whole-sheet frames = %v, want %v", got, want)
	}
}

// TestSprite3DPlay checks that Play switches the clip at run time, restarting it at the current Time, and clamps a clip that runs past the sheet.
func TestSprite3DPlay(t *testing.T) {
	s := &scenemodel.Sprite3D{Doc: sceneformat.Sprite3DDoc{Texture: "sheet.png", Frames: [2]int{4, 2}, FPS: 10}}
	s.Time = 2*time.Second + 30*time.Millisecond
	s.Play(1, 2, false)
	if got, want := spriteFrames(s, tenthsFrom(2*time.Second, 4)...), []int{1, 2, 2, 2}; !slices.Equal(got, want) {
		t.Errorf("frames after Play(1, 2, false) = %v, want %v", got, want)
	}
	if got := spriteFrames(s, time.Second); got[0] != 1 {
		t.Errorf("frame before the clip started = %d, want its first cell 1", got[0])
	}

	s.Time = 3 * time.Second
	s.Play(6, 0, true)
	if got, want := spriteFrames(s, tenthsFrom(3*time.Second, 4)...), []int{6, 7, 6, 7}; !slices.Equal(got, want) {
		t.Errorf("frames after Play(6, 0, true) = %v, want %v", got, want)
	}
	s.Time = 3 * time.Second
	s.Play(10, 5, true)
	if got := spriteFrames(s, tenthsFrom(3*time.Second, 3)...); !slices.Equal(got, []int{7, 7, 7}) {
		t.Errorf("frames after Play(10, 5, true) = %v, want the last cell 7", got)
	}
	s.Time = 3 * time.Second
	s.Play(-3, 100, true)
	if got, want := spriteFrames(s, tenthsFrom(3*time.Second, 9)...), []int{0, 1, 2, 3, 4, 5, 6, 7, 0}; !slices.Equal(got, want) {
		t.Errorf("frames after Play(-3, 100, true) = %v, want %v", got, want)
	}

	// Play numbers cells within a view direction's band: cell 1 of direction 1 in a 3x2 sheet of two direction rows is grid cell 4.
	d := &scenemodel.Sprite3D{Doc: sceneformat.Sprite3DDoc{Texture: "sheet.png", Frames: [2]int{3, 2}, FPS: 10, Directions: 2}}
	d.Play(1, 5, true)
	d.Time = 50 * time.Millisecond
	if got := d.Cell(1); got != 4 {
		t.Errorf("Cell(1) after Play(1, 5, true) = %d, want 4", got)
	}
	if got := d.Cell(0); got != 1 {
		t.Errorf("Cell(0) after Play(1, 5, true) = %d, want 1", got)
	}
}

// orbitCamera returns a camera dist away from the origin at yaw (radians about +Y, measured from +Z toward +X), slightly above it, looking at the origin.
func orbitCamera(yaw, dist float32, ortho bool) *scene3d.Camera {
	s, c := math.Sincos(float64(yaw))
	pos := math3d.Vec3{X: dist * float32(s), Y: 0.5, Z: dist * float32(c)}
	var cam *scene3d.Camera
	if ortho {
		cam = scene3d.NewOrthographicCamera(pos, 4, 1, 0.1, 30)
	} else {
		cam = scene3d.NewPerspectiveCamera(pos, math3d.DegToRad(45), 1, 0.1, 30)
	}
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return cam
}

// TestSprite3DDirectionsOrbit checks that an 8-direction sheet shows the row facing the camera: orbiting the camera 360° about the sprite visits rows 0 to 7 in order, for perspective and orthographic cameras, turned with the object, shifted by directionOffset, and laid out in columns.
func TestSprite3DDirectionsOrbit(t *testing.T) {
	scene := scene3d.NewScene()
	node := scene3d.NewNode("guard")
	if err := scene.Root().AddChild(node); err != nil {
		t.Fatal(err)
	}
	s := &scenemodel.Sprite3D{Node: node, Doc: sceneformat.Sprite3DDoc{Texture: "sheet.png", Frames: [2]int{3, 8}, FPS: 10, Directions: 8}}
	s.Time = 150 * time.Millisecond // frame 1 of each row
	const step = 2 * math.Pi / 8
	for _, ortho := range []bool{false, true} {
		for k := range 16 {
			// Half a step off a direction's center still rounds to it.
			yaw := float32(k)*step + 0.45*step
			if k >= 8 {
				yaw = float32(k)*step - 0.45*step
			}
			cam := orbitCamera(yaw, 6, ortho)
			want := k % 8
			if got := s.Direction(cam); got != want {
				t.Errorf("ortho=%v yaw %.3f: Direction = %d, want %d", ortho, yaw, got, want)
			}
			if got := s.Cell(s.Direction(cam)); got != want*3+1 {
				t.Errorf("ortho=%v yaw %.3f: cell = %d, want %d (row %d)", ortho, yaw, got, want*3+1, want)
			}
		}
	}

	// Turning the object a quarter turn counterclockwise seen from above moves the camera two directions back in its frame.
	node.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2)
	if got := s.Direction(orbitCamera(0, 6, false)); got != 6 {
		t.Errorf("Direction with the object turned a quarter = %d, want 6", got)
	}
	node.Local.Rot = math3d.QuatIdentity()

	s.Doc.DirectionOffset = step
	if got := s.Direction(orbitCamera(step, 6, false)); got != 0 {
		t.Errorf("Direction at yaw %v with directionOffset %v = %d, want 0", step, step, got)
	}
	if got := s.Direction(orbitCamera(0, 6, false)); got != 7 {
		t.Errorf("Direction at yaw 0 with directionOffset %v = %d, want 7", step, got)
	}
	s.Doc.DirectionOffset = 0

	// Straight above, the camera's up vector, pointing away from the +Z side, decides.
	above := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 6}, math3d.DegToRad(45), 1, 0.1, 30)
	above.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	if got := s.Direction(above); got != 0 {
		t.Errorf("Direction from straight above = %d, want 0", got)
	}
	if got := s.Direction(nil); got != 0 {
		t.Errorf("Direction(nil) = %d, want 0", got)
	}

	cols := &scenemodel.Sprite3D{Node: node, Doc: sceneformat.Sprite3DDoc{Texture: "sheet.png", Frames: [2]int{8, 3}, FPS: 10, Directions: 8, DirectionAxis: "columns"}}
	cols.Time = 250 * time.Millisecond // frame 2 of each column
	for k := range 8 {
		if got := cols.Cell(cols.Direction(orbitCamera(float32(k)*step, 6, false))); got != 2*8+k {
			t.Errorf("columns layout at direction %d: cell = %d, want %d", k, got, 2*8+k)
		}
	}
}

// TestSprite3DDirectionsMirror checks that mirror stores directions 0 to 4 of 8 in five rows and draws directions 5 to 7 as rows 3 to 1 flipped horizontally, combined with the object's own flipX.
func TestSprite3DDirectionsMirror(t *testing.T) {
	s := &scenemodel.Sprite3D{Texture: &scenemodel.Texture{}, Doc: sceneformat.Sprite3DDoc{Texture: "sheet.png", Frames: [2]int{2, 5}, Directions: 8, Mirror: true}}
	const step = 2 * math.Pi / 8
	wantRow := []int{0, 1, 2, 3, 4, 3, 2, 1}
	for k := range 8 {
		cam := orbitCamera(float32(k)*step, 6, false)
		spr, ok := s.ValueFor(cam)
		if !ok {
			t.Fatalf("direction %d: ValueFor reported nothing to draw", k)
		}
		if spr.FrameIndex != wantRow[k]*2 {
			t.Errorf("direction %d: FrameIndex = %d, want %d (row %d)", k, spr.FrameIndex, wantRow[k]*2, wantRow[k])
		}
		if want := k > 4; spr.FlipH != want {
			t.Errorf("direction %d: FlipH = %v, want %v", k, spr.FlipH, want)
		}
	}
	if spr, _ := s.Value(); spr.FrameIndex != 0 || spr.FlipH {
		t.Errorf("Value = frame %d flipped %v, want direction 0's frame 0 unflipped", spr.FrameIndex, spr.FlipH)
	}
}

// TestSprite3DDirectionRender renders a 2x2 sheet holding two view directions in rows, played once: from the front the sprite shows its top row and from behind its bottom row, ending on the last cell of each.
func TestSprite3DDirectionRender(t *testing.T) {
	const src = `version: 4
name: Directions
layers:
  - name: level
    objects:
      - id: sprite
        rotY: %s
        sprite3d: {texture: sprites/sheet.png, frames: [2, 2], fps: 4, loop: false, directions: 2, pixelSize: 0.05}
`
	for _, tc := range []struct {
		name string
		rotY string
		at   time.Duration
		want color.NRGBA
	}{
		{"front_start", "0", 0, billboardSheetColors[0]},
		{"front_end", "0", 10 * time.Second, billboardSheetColors[1]},
		{"back_start", "3.1415927", 0, billboardSheetColors[2]},
		{"back_end", "3.1415927", 10 * time.Second, billboardSheetColors[3]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildBillboardScene(t, fmt.Sprintf(src, tc.rotY))
			built.SeekTime(tc.at)
			c := centerPixel(renderBillboards(t, built, 0))
			if d := max(absDiff(c.R, tc.want.R), absDiff(c.G, tc.want.G), absDiff(c.B, tc.want.B)); d > 3 {
				t.Errorf("sprite center = %v, want %v", c, tc.want)
			}
		})
	}
}
