package render3d

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultSprite3DPixelSize is the default world-unit size of one source texture pixel (0.01 m/px).
const DefaultSprite3DPixelSize float32 = 0.01

// Sprite3D places a 2D texture, sprite-sheet cell, sub-region, or [sprite.Atlas] frame in 3D space
// and emits a [BillboardInstance] for depth-tested instanced GPU drawing.
//
// Its zero value is centered, depth-tested, view-plane camera-facing, opaque-white modulated,
// at 1× scale and [DefaultSprite3DPixelSize] world units per pixel.
type Sprite3D struct {
	// Texture is the GPU texture supplying source dimensions when TextureWidth/TextureHeight are zero.
	Texture *GPUTexture
	// TextureWidth and TextureHeight optionally specify the source texture dimensions in pixels
	// (useful for CPU batching or when Texture is nil).
	TextureWidth, TextureHeight int

	// Atlas optionally supplies named frames (including trimmed frame offsets and untrimmed boxes). A billboard samples one upright rectangle of its texture, so a frame that is Rotated or has a Mesh, whichever field selects it, makes Instance report false rather than draw the frame turned or with its neighbours' pixels.
	Atlas *sprite.Atlas
	// FrameName selects a named frame from Atlas. When non-empty and Atlas is non-nil, it takes precedence over Frame, Region, and HFrames/VFrames.
	FrameName string
	// Frame optionally supplies a direct [sprite.Frame] when FrameName is empty and Frame.W > 0 && Frame.H > 0.
	Frame sprite.Frame

	// HFrames and VFrames split the texture into a uniform frame grid (columns × rows) when FrameName, Frame, and Region are unset. Values <= 0 default to 1.
	HFrames, VFrames int
	// FrameIndex selects the zero-based cell (left-to-right, top-to-bottom) in the HFrames × VFrames grid.
	FrameIndex int
	// Region optionally selects a pixel sub-rectangle in the texture when Region.W > 0 && Region.H > 0 (and FrameName/Frame are unset).
	Region math2d.Rect

	// Position is the sprite's world-space anchor.
	Position math3d.Vec3
	// Orientation is the world-space rotation when Billboard is [BillboardFixed]; zero means identity (+Z facing).
	Orientation math3d.Quat
	// Rotation rolls the sprite counter-clockwise in radians about its normal (ignored for [BillboardAxial]).
	Rotation float32
	// Scale multiplies width and height; zero components default to 1, and negative components mirror the sprite.
	Scale math3d.Vec2
	// PixelSize is the world-unit (or screen-height-unit when FixedSize is true) span of one source pixel; zero defaults to [DefaultSprite3DPixelSize].
	PixelSize float32
	// Uncentered places the sprite's bottom-left corner at Position instead of its center (zero value = centered).
	Uncentered bool
	// Offset shifts the sprite in pixels (+X right, +Y up) relative to its anchor.
	Offset math3d.Vec2
	// FlipH and FlipV mirror the sprite horizontally and vertically inside its frame box.
	FlipH, FlipV bool

	// Billboard selects how the sprite faces the camera; zero is [BillboardViewPlane].
	Billboard BillboardMode
	// Axis is the world-space axis for [BillboardAxial]; zero means +Y.
	Axis math3d.Vec3

	// AlphaMode selects [BillboardBlend], [BillboardCutout], or [BillboardHash].
	AlphaMode BillboardAlphaMode
	// AlphaCutoff sets the discard threshold for [BillboardCutout] or [OpaquePrePass]. Zero defaults to 0.5 for [BillboardCutout] (or 0.95 when OpaquePrePass is true).
	AlphaCutoff float32
	// OpaquePrePass enables two-pass alpha pre-pass drawing.
	OpaquePrePass bool
	// Shaded enables lighting with the scene's [LightRig].
	Shaded bool
	// NoDepthTest opts out of depth testing; zero value keeps depth testing enabled.
	NoDepthTest bool
	// DoubleSided disables back-face culling.
	DoubleSided bool
	// FixedSize keeps constant screen size regardless of camera distance.
	FixedSize bool
	// Color modulates the sprite; zero means opaque white.
	Color core.Color
	// Priority biases back-to-front draw order (higher draws on top).
	Priority int32
}

func (s *Sprite3D) textureDims() (float32, float32, bool) {
	w, h := s.TextureWidth, s.TextureHeight
	if (w <= 0 || h <= 0) && s.Texture != nil && s.Texture.Valid() {
		w, h = int(s.Texture.Width()), int(s.Texture.Height())
	}
	if (w <= 0 || h <= 0) && s.Atlas != nil {
		if s.Atlas.PageWidth > 0 && s.Atlas.PageHeight > 0 {
			w, h = s.Atlas.PageWidth, s.Atlas.PageHeight
		} else if s.Atlas.Image.Pixels != nil {
			b := s.Atlas.Image.Pixels.Bounds()
			w, h = b.Dx(), b.Dy()
		}
	}
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return float32(w), float32(h), true
}

func (s *Sprite3D) resolveRect(texW, texH float32) (rx, ry, rw, rh, fullW, fullH, trimX, trimY float32, ok bool) {
	if s.FrameName != "" && s.Atlas != nil {
		fr, found := s.Atlas.Frames[s.FrameName]
		if !found || !(fr.W > 0) || !(fr.H > 0) || fr.Rotated || fr.Mesh != nil {
			return 0, 0, 0, 0, 0, 0, 0, 0, false
		}
		fw, fh := fr.Width, fr.Height
		if !(fw > 0) {
			fw = fr.W
		}
		if !(fh > 0) {
			fh = fr.H
		}
		return fr.X, fr.Y, fr.W, fr.H, fw, fh, fr.OffsetX, fr.OffsetY, true
	}
	if s.Frame.W > 0 && s.Frame.H > 0 {
		fr := s.Frame
		if fr.Rotated || fr.Mesh != nil {
			return 0, 0, 0, 0, 0, 0, 0, 0, false
		}
		fw, fh := fr.Width, fr.Height
		if !(fw > 0) {
			fw = fr.W
		}
		if !(fh > 0) {
			fh = fr.H
		}
		return fr.X, fr.Y, fr.W, fr.H, fw, fh, fr.OffsetX, fr.OffsetY, true
	}
	if s.Region.W > 0 && s.Region.H > 0 {
		return s.Region.X, s.Region.Y, s.Region.W, s.Region.H, s.Region.W, s.Region.H, 0, 0, true
	}
	hf := s.HFrames
	if hf <= 0 {
		hf = 1
	}
	vf := s.VFrames
	if vf <= 0 {
		vf = 1
	}
	if s.FrameIndex < 0 || s.FrameIndex/hf >= vf {
		return 0, 0, 0, 0, 0, 0, 0, 0, false
	}
	col := s.FrameIndex % hf
	row := s.FrameIndex / hf
	cw := texW / float32(hf)
	ch := texH / float32(vf)
	return float32(col) * cw, float32(row) * ch, cw, ch, cw, ch, 0, 0, true
}

// Instance converts s into a [BillboardInstance]. It returns (zero, false) when the source
// texture dimensions, frame selection, scale, pixel size, or position are invalid.
func (s Sprite3D) Instance() (BillboardInstance, bool) {
	if !s.Position.IsFinite() || !finite(s.Rotation) || !s.Axis.IsFinite() ||
		!finite(s.Offset.X) || !finite(s.Offset.Y) ||
		!finite(s.Orientation.X) || !finite(s.Orientation.Y) || !finite(s.Orientation.Z) || !finite(s.Orientation.W) ||
		s.Billboard > BillboardFixed || s.AlphaMode > BillboardHash {
		return BillboardInstance{}, false
	}
	pxSize := s.PixelSize
	if pxSize == 0 {
		pxSize = DefaultSprite3DPixelSize
	}
	if !(pxSize > 0) || !finite(pxSize) {
		return BillboardInstance{}, false
	}
	sx, sy := s.Scale.X, s.Scale.Y
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if !finite(sx) || !finite(sy) {
		return BillboardInstance{}, false
	}
	flipH, flipV := s.FlipH, s.FlipV
	if sx < 0 {
		sx = -sx
		flipH = !flipH
	}
	if sy < 0 {
		sy = -sy
		flipV = !flipV
	}
	texW, texH, ok := s.textureDims()
	if !ok {
		return BillboardInstance{}, false
	}
	rx, ry, rw, rh, fullW, fullH, trimX, trimY, ok := s.resolveRect(texW, texH)
	if !ok || !(rw > 0) || !(rh > 0) ||
		!finite(rx) || !finite(ry) || !finite(rw) || !finite(rh) ||
		!finite(fullW) || !finite(fullH) || !finite(trimX) || !finite(trimY) {
		return BillboardInstance{}, false
	}

	u0 := clamp01(rx / texW)
	v0 := clamp01(ry / texH)
	u1 := clamp01((rx + rw) / texW)
	v1 := clamp01((ry + rh) / texH)
	if u1 < u0 || v1 < v0 {
		return BillboardInstance{}, false
	}

	// Compute the trimmed quad's center inside the untrimmed frame (top-left origin, Y down),
	// mirroring inside the untrimmed box when flipped so the visual anchor never shifts.
	cx := trimX + rw*0.5
	cy := trimY + rh*0.5
	if flipH {
		cx = fullW - cx
	}
	if flipV {
		cy = fullH - cy
	}
	var dxPx, dyPx float32
	if !s.Uncentered {
		dxPx = (cx - fullW*0.5) + s.Offset.X
		dyPx = (fullH*0.5 - cy) + s.Offset.Y
	} else {
		dxPx = cx + s.Offset.X
		dyPx = (fullH - cy) + s.Offset.Y
	}

	sizeX := rw * pxSize * sx
	sizeY := rh * pxSize * sy
	pivotX := -dxPx / rw
	pivotY := -dyPx / rh
	if !finite(sizeX) || !finite(sizeY) || !finite(pivotX) || !finite(pivotY) {
		return BillboardInstance{}, false
	}

	cutoff := s.AlphaCutoff
	if cutoff == 0 {
		if s.OpaquePrePass {
			cutoff = 0.95
		} else if s.AlphaMode == BillboardCutout {
			cutoff = 0.5
		}
	}
	if !finite(cutoff) || cutoff < 0 || cutoff > 1 {
		return BillboardInstance{}, false
	}

	return BillboardInstance{
		Center:        s.Position,
		Size:          math3d.Vec2{X: sizeX, Y: sizeY},
		Pivot:         math3d.Vec2{X: pivotX, Y: pivotY},
		Rotation:      s.Rotation,
		UVRect:        [4]float32{u0, v0, u1, v1},
		Color:         s.Color,
		AlphaMode:     s.AlphaMode,
		AlphaCutoff:   cutoff,
		Shaded:        s.Shaded,
		DepthTest:     !s.NoDepthTest,
		DoubleSided:   s.DoubleSided,
		FixedSize:     s.FixedSize,
		Mode:          s.Billboard,
		Axis:          s.Axis,
		Orientation:   s.Orientation,
		FlipH:         flipH,
		FlipV:         flipV,
		OpaquePrePass: s.OpaquePrePass,
		Priority:      s.Priority,
	}, true
}

// AppendInstance appends s's [BillboardInstance] to dst when valid and returns the extended slice.
func (s Sprite3D) AppendInstance(dst []BillboardInstance) []BillboardInstance {
	if inst, ok := s.Instance(); ok {
		dst = append(dst, inst)
	}
	return dst
}

// Bounds returns a conservative world-space AABB enclosing s at any camera orientation.
func (s Sprite3D) Bounds() math3d.AABB {
	inst, ok := s.Instance()
	if !ok {
		return math3d.AABBEmpty()
	}
	return inst.Bounds()
}

// DrawItem populates template for [Queue.Build] using s's conservative bounds and alpha bucket.
func (s Sprite3D) DrawItem(template DrawItem) DrawItem {
	inst, ok := s.Instance()
	if !ok {
		template.WorldBounds = math3d.AABBEmpty()
		template.Triangles, template.Vertices = 0, 0
		return template
	}
	return inst.DrawItem(template)
}

// AnimatedSprite3D drives a [Sprite3D] with [animclip] flipbook clips (such as those built by
// [animclip.FromFrames], [animclip.FromAsepriteTag], or [animclip.FromSpriteAnimation])
// and emits [BillboardInstance] records for GPU instanced rendering.
type AnimatedSprite3D struct {
	// Sprite holds the rendering properties and active frame updated by playback.
	Sprite Sprite3D
	// Clips maps clip names to flipbook animations played by [AnimatedSprite3D.Play].
	Clips map[string]*resource.Animation
	// OnEvent is called when playback crosses a clip event.
	OnEvent func(name string)

	player       *animclip.Player
	currentClip  string
	currentFrame string
	frameNumber  int
}

// NewAnimatedSprite3D creates an [AnimatedSprite3D] initialized with sprite and an empty clip table.
func NewAnimatedSprite3D(sprite Sprite3D) *AnimatedSprite3D {
	return &AnimatedSprite3D{
		Sprite: sprite,
		Clips:  make(map[string]*resource.Animation),
	}
}

// AddClip registers clip under name (defaulting to clip.Name when name is empty).
func (a *AnimatedSprite3D) AddClip(name string, clip *resource.Animation) {
	if a == nil || clip == nil {
		return
	}
	if name == "" {
		name = clip.Name
	}
	if a.Clips == nil {
		a.Clips = make(map[string]*resource.Animation)
	}
	a.Clips[name] = clip
}

// Play starts playing the named clip from a.Clips from time 0.
func (a *AnimatedSprite3D) Play(name string) error {
	if a == nil {
		return errors.New("render3d: nil AnimatedSprite3D")
	}
	clip, ok := a.Clips[name]
	if !ok || clip == nil {
		return fmt.Errorf("render3d: AnimatedSprite3D has no clip %q", name)
	}
	if err := a.PlayClip(clip); err != nil {
		return err
	}
	a.currentClip = name
	return nil
}

// PlayClip binds clip's sprite.frame track to a.Sprite and starts playback at time 0.
// When a.Sprite.Atlas is set, every frame key must name a frame present in the atlas.
// When a.Sprite.Atlas is nil, frame names are parsed as zero-based grid indices into HFrames × VFrames.
func (a *AnimatedSprite3D) PlayClip(clip *resource.Animation) error {
	if a == nil {
		return errors.New("render3d: nil AnimatedSprite3D")
	}
	if clip == nil {
		return errors.New("render3d: nil animation clip")
	}
	player, err := animclip.NewPlayer(clip, nil, func(_ string, p animclip.Property) (func(float64), error) {
		if p.Kind != animclip.KindFrame {
			return nil, fmt.Errorf("AnimatedSprite3D supports only sprite.frame tracks (got %q)", p.Name)
		}
		if a.Sprite.Atlas != nil {
			frames := make([]sprite.Frame, len(p.Frames))
			for i, name := range p.Frames {
				fr, ok := a.Sprite.Atlas.Frames[name]
				if !ok {
					return nil, fmt.Errorf("atlas has no frame %q", name)
				}
				frames[i] = fr
			}
			names := p.Frames
			return func(v float64) {
				idx := int(v)
				if idx < 0 || idx >= len(frames) {
					return
				}
				a.frameNumber = idx
				a.currentFrame = names[idx]
				a.Sprite.FrameName = names[idx]
				a.Sprite.Frame = frames[idx]
			}, nil
		}
		hf := max(a.Sprite.HFrames, 1)
		vf := max(a.Sprite.VFrames, 1)
		total := hf * vf
		indices := make([]int, len(p.Frames))
		for i, name := range p.Frames {
			idx, err := strconv.Atoi(name)
			if err != nil || idx < 0 || idx >= total {
				return nil, fmt.Errorf("frame %q is not a valid grid index in [0, %d)", name, total)
			}
			indices[i] = idx
		}
		names := p.Frames
		return func(v float64) {
			idx := int(v)
			if idx < 0 || idx >= len(indices) {
				return
			}
			a.frameNumber = idx
			a.currentFrame = names[idx]
			a.Sprite.FrameName = ""
			a.Sprite.Frame = sprite.Frame{}
			a.Sprite.FrameIndex = indices[idx]
		}, nil
	})
	if err != nil {
		return err
	}
	player.SetOnEvent(func(name string) {
		if a.OnEvent != nil {
			a.OnEvent(name)
		}
	})
	a.player = player
	a.currentClip = clip.Name
	a.player.Restart()
	return nil
}

// Pause pauses playback at the current time.
func (a *AnimatedSprite3D) Pause() {
	if a != nil && a.player != nil {
		a.player.Pause()
	}
}

// Resume resumes playback from the current time.
func (a *AnimatedSprite3D) Resume() {
	if a != nil && a.player != nil {
		a.player.Play()
	}
}

// Stop pauses playback and rewinds to time 0.
func (a *AnimatedSprite3D) Stop() {
	if a != nil && a.player != nil {
		a.player.Pause()
		a.player.Seek(0)
	}
}

// Seek moves playback to at and updates a.Sprite to that frame without firing OnEvent.
func (a *AnimatedSprite3D) Seek(at time.Duration) {
	if a != nil && a.player != nil {
		a.player.Seek(at)
	}
}

// Update advances playback by dt and updates a.Sprite to the active frame.
func (a *AnimatedSprite3D) Update(dt time.Duration) {
	if a != nil && a.player != nil {
		a.player.Update(dt)
	}
}

// CurrentClip returns the active clip's name.
func (a *AnimatedSprite3D) CurrentClip() string {
	if a == nil {
		return ""
	}
	return a.currentClip
}

// CurrentFrame returns the active frame key name.
func (a *AnimatedSprite3D) CurrentFrame() string {
	if a == nil {
		return ""
	}
	return a.currentFrame
}

// FrameNumber returns the zero-based key index of the active frame in the current clip.
func (a *AnimatedSprite3D) FrameNumber() int {
	if a == nil {
		return 0
	}
	return a.frameNumber
}

// Time returns the active clip's playback time.
func (a *AnimatedSprite3D) Time() time.Duration {
	if a == nil || a.player == nil {
		return 0
	}
	return a.player.Time()
}

// Playing reports whether playback is currently advancing.
func (a *AnimatedSprite3D) Playing() bool {
	if a == nil || a.player == nil {
		return false
	}
	return a.player.Playing()
}

// Instance returns the [BillboardInstance] for the sprite's active frame.
func (a *AnimatedSprite3D) Instance() (BillboardInstance, bool) {
	if a == nil {
		return BillboardInstance{}, false
	}
	return a.Sprite.Instance()
}

// AppendInstance appends the active frame's [BillboardInstance] to dst when valid.
func (a *AnimatedSprite3D) AppendInstance(dst []BillboardInstance) []BillboardInstance {
	if a == nil {
		return dst
	}
	return a.Sprite.AppendInstance(dst)
}
