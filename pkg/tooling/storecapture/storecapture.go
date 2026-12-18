// Package storecapture is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storecapture reads a store capture plan, the YAML file (store/capture.yaml by default) that says which scene, input recording and frame make each store screenshot and cover and at which store sizes, renders each shot deterministically through gamedebug.StartMovie, and checks the resulting PNGs against their target sizes and aspect ratios.
package storecapture

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"go.yaml.in/yaml/v3"
)

// Version is the plan format version this package reads and writes.
const Version = 1

// DefaultPlanPath is the default store capture plan path relative to a project root.
const DefaultPlanPath = "store/capture.yaml"

// DefaultMediaDir is the default media output directory relative to a project root.
const DefaultMediaDir = "store/media"

// GalleryShot is the name of the shot that captures a project template's gallery cover. It is held to the gallery rules: exactly one size, GalleryLandscape or GalleryPortrait, and a frame that is not blank.
const GalleryShot = "gallery"

// PreviewShot is the name of the shot that captures a project template's hover preview image sequence. It is held to the preview rules: a frames range, exactly one size at most PreviewMaxLandscape or PreviewMaxPortrait, and non-blank frames.
const PreviewShot = "preview"

// GalleryLandscape and GalleryPortrait are the sizes a gallery cover may have: 1280x720 for a landscape template, or one laid out for any orientation, and 720x1280 for a portrait one.
var (
	GalleryLandscape = Size{Width: 1280, Height: 720}
	GalleryPortrait  = Size{Width: 720, Height: 1280}
)

// PreviewMaxLandscape and PreviewMaxPortrait are the maximum pixel sizes a hover preview clip may have: 864x486 landscape or 486x864 portrait.
var (
	PreviewMaxLandscape = Size{Width: 864, Height: 486}
	PreviewMaxPortrait  = Size{Width: 486, Height: 864}
)

// Size is an image's pixel dimensions.
type Size struct {
	Width  int
	Height int
}

// FrameRange selects an inclusive range of fixed-step frames for an animated shot such as PreviewShot.
type FrameRange struct {
	// Start is the first fixed-step frame to capture, 0 or more.
	Start int `yaml:"start"`
	// End is the last fixed-step frame to capture, strictly greater than Start.
	End int `yaml:"end"`
	// FPS is the optional output frame rate in frames per second; zero defaults to 30 when it divides the simulation step rate, or the step rate itself.
	FPS int `yaml:"fps,omitempty"`
}

// Target is one size a shot is wanted at: a named preset, or an explicit width and height, never both.
type Target struct {
	// Preset names one of Presets.
	Preset string `yaml:"preset,omitempty"`
	// Width and Height are an explicit size in pixels.
	Width  int `yaml:"width,omitempty"`
	Height int `yaml:"height,omitempty"`
}

// Shot is one store image or frame sequence: what to capture and the sizes to deliver it at.
type Shot struct {
	// Name identifies the shot, unique within the plan.
	Name string `yaml:"name"`
	// Scene is the scene file to capture, relative to the project, in slash form. A shot without one is drawn by the game's own code: Render needs WithCapture for it, as capturetest.AssertGalleryCover passes.
	Scene string `yaml:"scene,omitempty"`
	// Recording is an optional .replay.yaml input recording played before the capture, relative to the project, in slash form. Mutually exclusive with Bot.
	Recording string `yaml:"recording,omitempty"`
	// Bot is an optional playtest bot profile (as declared in playtest.yaml) driving the run instead of Recording.
	Bot string `yaml:"bot,omitempty"`
	// Seed is the optional deterministic RNG seed used with Bot.
	Seed *uint64 `yaml:"seed,omitempty"`
	// Frame is the fixed-step frame to capture; at most one of Frame, Time and Frames is set, and none means the first frame.
	Frame *int `yaml:"frame,omitempty"`
	// Time is the fixed-step time in seconds to capture.
	Time *float64 `yaml:"time,omitempty"`
	// Frames selects an inclusive range of fixed-step frames to capture as an image sequence under <output>-<width>x<height>/.
	Frames *FrameRange `yaml:"frames,omitempty"`
	// Output is the image or sequence name relative to the media directory, in slash form and without the size suffix: each target is written to <output>-<width>x<height>.png (or <output>-<width>x<height>/ for a frame range).
	Output string `yaml:"output"`
	// Sizes are the sizes the shot is delivered at.
	Sizes []Target `yaml:"sizes"`
}

// Plan is a store capture plan.
type Plan struct {
	// Version is the format version, always Version.
	Version int `yaml:"version"`
	// Shots are the plan's images and sequences in the order they are captured.
	Shots []Shot `yaml:"shots"`
}

// Image is one still PNG file a plan describes: a single-frame shot at one of its sizes.
type Image struct {
	// Shot is the shot's name.
	Shot string
	// Path is the file's path relative to the media directory, in slash form.
	Path string
	// Size is the size the file must have.
	Size Size
}

// Sequence is one frame sequence a plan describes: a shot with Frames at one of its sizes.
type Sequence struct {
	// Shot is the shot's name.
	Shot string
	// Dir is the output directory relative to the media directory, in slash form.
	Dir string
	// Size is the pixel size each frame must have.
	Size Size
	// Range is the declared frame range.
	Range FrameRange
}

// presets are the named store sizes a target may use.
var presets = map[string]Size{
	// App Store iPhone 6.7" portrait screenshot, accepted for the 6.9" display slot.
	"app_store_iphone": {1290, 2796},
	// App Store iPad 13" portrait screenshot.
	"app_store_ipad": {2064, 2752},
	// Google Play 16:9 landscape phone screenshot.
	"google_play": {1920, 1080},
	// Google Play feature graphic.
	"google_play_feature": {1024, 500},
	// itch.io cover image.
	"itch_cover": {630, 500},
	// 16:9 mini game share image.
	"minigame_share": {1280, 720},
}

// Presets returns a copy of the named store sizes a target may use.
func Presets() map[string]Size {
	out := make(map[string]Size, len(presets))
	for k, v := range presets {
		out[k] = v
	}
	return out
}

// Resolve returns the target's size.
func (t Target) Resolve() (Size, error) {
	if t.Preset != "" {
		if t.Width != 0 || t.Height != 0 {
			return Size{}, fmt.Errorf("size preset %q also sets width or height", t.Preset)
		}
		s, ok := presets[t.Preset]
		if !ok {
			return Size{}, fmt.Errorf("unknown size preset %q", t.Preset)
		}
		return s, nil
	}
	if t.Width <= 0 || t.Height <= 0 {
		return Size{}, fmt.Errorf("size %dx%d must be a preset or a positive width and height", t.Width, t.Height)
	}
	return Size{t.Width, t.Height}, nil
}

// localPath reports whether p is a slash-separated path that stays inside the directory it is relative to.
func localPath(p string) bool {
	return p != "" && p != "." && !strings.ContainsAny(p, `\:`) && filepath.IsLocal(filepath.FromSlash(p)) && path.Clean(p) == p
}

// CheckPreviewSize reports whether size fits the hover preview clip bounds: positive dimensions and at most 864x486 landscape or 486x864 portrait.
func CheckPreviewSize(size Size) error {
	if size.Width <= 0 || size.Height <= 0 {
		return fmt.Errorf("preview size %dx%d must be positive", size.Width, size.Height)
	}
	if size.Width >= size.Height {
		if size.Width > PreviewMaxLandscape.Width || size.Height > PreviewMaxLandscape.Height {
			return fmt.Errorf("preview size %dx%d exceeds the landscape maximum %dx%d", size.Width, size.Height, PreviewMaxLandscape.Width, PreviewMaxLandscape.Height)
		}
		return nil
	}
	if size.Width > PreviewMaxPortrait.Width || size.Height > PreviewMaxPortrait.Height {
		return fmt.Errorf("preview size %dx%d exceeds the portrait maximum %dx%d", size.Width, size.Height, PreviewMaxPortrait.Width, PreviewMaxPortrait.Height)
	}
	return nil
}

// Validate reports the first problem with the plan as a *loaderr.Error naming its field: an unsupported version, no shots, or a shot with a missing or duplicate name, a scene (when set), recording or output outside the project, both a recording and a bot, a seed without a bot, more than one of frame, time and frames, a negative capture point or invalid frame range, no sizes or an invalid size, two outputs with the same path, a GalleryShot violating gallery rules, or a PreviewShot violating preview rules.
func (p *Plan) Validate() error {
	if p == nil {
		return loaderr.Errorf("", "provide a capture plan", "capture plan is nil")
	}
	if p.Version != Version {
		return &loaderr.Error{Field: "version", Problem: fmt.Sprintf("unsupported version %d", p.Version), Expected: fmt.Sprint(Version), Fix: fmt.Sprintf("set version to %d", Version)}
	}
	if len(p.Shots) == 0 {
		return loaderr.Errorf("shots", "list at least one shot", "plan has no shots")
	}
	names := map[string]bool{}
	files := map[string]string{}
	for i, s := range p.Shots {
		at := loaderr.Path("shots", i)
		if strings.TrimSpace(s.Name) == "" {
			return loaderr.Errorf(loaderr.Join(at, "name"), "give the shot a name", "name is required")
		}
		if names[s.Name] {
			return loaderr.Errorf(loaderr.Join(at, "name"), "give each shot a unique name", "duplicate shot %q", s.Name)
		}
		names[s.Name] = true
		if s.Scene != "" && !localPath(s.Scene) {
			return loaderr.Errorf(loaderr.Join(at, "scene"), "write the scene as a slash-separated path relative to the project, without ..", "scene %q is not a path inside the project", s.Scene)
		}
		if s.Recording != "" && (!localPath(s.Recording) || !strings.HasSuffix(s.Recording, ".replay.yaml")) {
			return loaderr.Errorf(loaderr.Join(at, "recording"), "name a .replay.yaml file by its slash-separated path relative to the project", "recording %q is not a .replay.yaml file inside the project", s.Recording)
		}
		if s.Bot != "" && strings.TrimSpace(s.Bot) == "" {
			return loaderr.Errorf(loaderr.Join(at, "bot"), "name a playtest bot profile from playtest.yaml", "bot name is blank")
		}
		if s.Recording != "" && s.Bot != "" {
			return loaderr.Errorf(loaderr.Join(at, "bot"), "keep either recording or bot", "shot %q sets both recording and bot", s.Name)
		}
		if s.Seed != nil && s.Bot == "" {
			return loaderr.Errorf(loaderr.Join(at, "seed"), "set seed only when bot is set", "shot %q sets seed without bot", s.Name)
		}
		if s.Frame != nil && s.Time != nil {
			return loaderr.Errorf(loaderr.Join(at, "time"), "keep at most one of frame, time and frames", "shot %q sets both frame and time", s.Name)
		}
		if s.Frames != nil && (s.Frame != nil || s.Time != nil) {
			return loaderr.Errorf(loaderr.Join(at, "frames"), "keep at most one of frame, time and frames", "shot %q combines frames with frame or time", s.Name)
		}
		if s.Frame != nil && *s.Frame < 0 {
			return loaderr.Errorf(loaderr.Join(at, "frame"), "set frame to 0 or more", "frame %d is negative", *s.Frame)
		}
		if s.Time != nil && (*s.Time < 0 || math.IsNaN(*s.Time) || math.IsInf(*s.Time, 0)) {
			return loaderr.Errorf(loaderr.Join(at, "time"), "set time to a non-negative number of seconds", "time %v is invalid", *s.Time)
		}
		if s.Frames != nil {
			if s.Frames.Start < 0 {
				return loaderr.Errorf(loaderr.Join(at, "frames", "start"), "set start to 0 or more", "frames.start %d is negative", s.Frames.Start)
			}
			if s.Frames.End <= s.Frames.Start {
				return loaderr.Errorf(loaderr.Join(at, "frames", "end"), "set end greater than start", "frames.end %d is not after frames.start %d", s.Frames.End, s.Frames.Start)
			}
			if s.Frames.FPS < 0 {
				return loaderr.Errorf(loaderr.Join(at, "frames", "fps"), "set fps to a positive integer", "frames.fps %d is negative", s.Frames.FPS)
			}
		}
		if !localPath(s.Output) {
			return loaderr.Errorf(loaderr.Join(at, "output"), "write the output as a slash-separated path relative to the media directory, without ..", "output %q is not a path inside the media directory", s.Output)
		}
		if len(s.Sizes) == 0 {
			return loaderr.Errorf(loaderr.Join(at, "sizes"), "list at least one size", "shot %q has no sizes", s.Name)
		}
		if s.Name == GalleryShot {
			if s.Frames != nil {
				return loaderr.Errorf(loaderr.Join(at, "frames"), "use frame or time on the gallery shot, and frames on the preview shot", "gallery shot must capture a single frame, not a range")
			}
			if len(s.Sizes) != 1 {
				return loaderr.Errorf(loaderr.Join(at, "sizes"), "give the gallery shot one size: 1280x720, or 720x1280 for a portrait template", "gallery shot has %d sizes", len(s.Sizes))
			}
		}
		if s.Name == PreviewShot {
			if s.Frames == nil {
				return loaderr.Errorf(loaderr.Join(at, "frames"), "give the preview shot a frames range with start and end", "preview shot has no frames range")
			}
			if len(s.Sizes) != 1 {
				return loaderr.Errorf(loaderr.Join(at, "sizes"), "give the preview shot one size: at most 864x486 landscape or 486x864 portrait", "preview shot has %d sizes", len(s.Sizes))
			}
		}
		for j, t := range s.Sizes {
			size, err := t.Resolve()
			if err != nil {
				return loaderr.Errorf(loaderr.Join(at, "sizes", j), "use one preset or a positive width and height", "%v", err)
			}
			if s.Name == GalleryShot && size != GalleryLandscape && size != GalleryPortrait {
				return loaderr.Errorf(loaderr.Join(at, "sizes", j), "give the gallery shot 1280x720, or 720x1280 for a portrait template", "gallery shot size %dx%d is not a gallery size", size.Width, size.Height)
			}
			if s.Name == PreviewShot {
				if err := CheckPreviewSize(size); err != nil {
					return loaderr.Errorf(loaderr.Join(at, "sizes", j), "give the preview shot a size of at most 864x486 landscape or 486x864 portrait", "%v", err)
				}
			}
			var outPath string
			if s.Frames != nil {
				outPath = sequenceDir(s.Output, size)
			} else {
				outPath = imagePath(s.Output, size)
			}
			if other, ok := files[outPath]; ok {
				return loaderr.Errorf(loaderr.Join(at, "sizes", j), "give the shots different outputs or sizes", "shots %q and %q both write %s", other, s.Name, outPath)
			}
			files[outPath] = s.Name
		}
	}
	return nil
}

// imagePath is the file a single-frame shot's output is written to at size.
func imagePath(output string, size Size) string {
	return fmt.Sprintf("%s-%dx%d.png", output, size.Width, size.Height)
}

// sequenceDir is the directory a frame-range shot's output is written to at size.
func sequenceDir(output string, size Size) string {
	return fmt.Sprintf("%s-%dx%d", output, size.Width, size.Height)
}

// Images returns the still PNG files the plan describes, shot by shot in plan order and each shot's sizes in order. Frame-range shots are returned by Sequences. The plan must be valid.
func (p *Plan) Images() []Image {
	var out []Image
	for _, s := range p.Shots {
		if s.Frames != nil {
			continue
		}
		for _, t := range s.Sizes {
			size, _ := t.Resolve()
			out = append(out, Image{Shot: s.Name, Path: imagePath(s.Output, size), Size: size})
		}
	}
	return out
}

// Sequences returns the frame sequences the plan describes, shot by shot in plan order and each shot's sizes in order. The plan must be valid.
func (p *Plan) Sequences() []Sequence {
	var out []Sequence
	for _, s := range p.Shots {
		if s.Frames == nil {
			continue
		}
		for _, t := range s.Sizes {
			size, _ := t.Resolve()
			out = append(out, Sequence{Shot: s.Name, Dir: sequenceDir(s.Output, size), Size: size, Range: *s.Frames})
		}
	}
	return out
}

// Decode parses and validates a plan, refusing unknown fields and more than one YAML document. Its errors are *loaderr.Error values naming the line and field.
func Decode(data []byte) (*Plan, error) {
	var p Plan
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, loaderr.Locate(loaderr.Errorf("", "write a versioned capture plan", "capture plan is empty"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("storecapture: decode: %w", err), "", data, "check the YAML syntax and field names of the capture plan")
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep one YAML document per capture plan", "unexpected trailing YAML document"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("storecapture: decode: %w", err), "", data, "remove the YAML content after the plan")
	}
	if err := p.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &p, nil
}

// LoadFile reads and decodes the plan at path, naming the file in its errors.
func LoadFile(path string) (*Plan, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p, err := Decode(b)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return p, nil
}

// Encode validates the plan and returns it as YAML with two-space indentation and fields in a fixed order, so a decoded plan encodes back to the same bytes.
func (p *Plan) Encode() ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// FilterShot returns a copy of p containing only the shot named name, or all shots when name is empty.
// It returns an error when name is non-empty and does not match any shot in p.
func (p Plan) FilterShot(name string) (Plan, error) {
	out := p
	out.Shots = slices.Clone(p.Shots)
	if name == "" {
		return out, nil
	}
	out.Shots = slices.DeleteFunc(out.Shots, func(s Shot) bool { return s.Name != name })
	if len(out.Shots) == 0 {
		return Plan{}, fmt.Errorf("shot %q not found in capture plan", name)
	}
	return out, nil
}

// ValidateCover reports whether size meets the 16:9 store cover minimum: at least 960x540 pixels and within 5% of a 16:9 aspect ratio.
func ValidateCover(size Size) error {
	if size.Width < 960 || size.Height < 540 {
		return fmt.Errorf("cover %dx%d is smaller than the minimum 960x540", size.Width, size.Height)
	}
	const targetAspect = 16.0 / 9.0
	gotAspect := float64(size.Width) / float64(size.Height)
	if math.Abs(gotAspect-targetAspect)/targetAspect > 0.05 {
		return fmt.Errorf("cover %dx%d aspect ratio %.3f is more than 5%% off 16:9", size.Width, size.Height, gotAspect)
	}
	return nil
}

// Check validates the plan and verifies its inputs, still images, and any present frame sequences: every shot's scene and recording exist under the project directory, every still image exists under the media directory as a PNG of its target size, the GalleryShot's image is not blank, and any frame sequence already written under the media directory matches its movie.yaml, dimensions, and preview non-blank rules. It returns every problem found, joined, or nil.
func Check(p Plan, project, media string) error {
	if err := p.Validate(); err != nil {
		return err
	}
	var errs []error
	for _, s := range p.Shots {
		for _, in := range []string{s.Scene, s.Recording} {
			if in == "" {
				continue
			}
			if _, err := os.Stat(filepath.Join(project, filepath.FromSlash(in))); err != nil {
				errs = append(errs, fmt.Errorf("shot %q: %w", s.Name, err))
			}
		}
	}
	for _, img := range p.Images() {
		name := filepath.Join(media, filepath.FromSlash(img.Path))
		err := checkImage(name, img.Size)
		if err == nil && img.Shot == GalleryShot {
			var data []byte
			if data, err = os.ReadFile(name); err == nil {
				err = CheckGalleryPNG(data, name)
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("shot %q: %w", img.Shot, err))
		}
	}
	for _, seq := range p.Sequences() {
		dir := filepath.Join(media, filepath.FromSlash(seq.Dir))
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := checkSequence(dir, seq); err != nil {
			errs = append(errs, fmt.Errorf("shot %q: %w", seq.Shot, err))
		}
	}
	return errors.Join(errs...)
}

// CheckSequences validates the plan and requires every frame sequence in p.Sequences() to exist under media with a valid movie.yaml, matching PNG frames, and non-blank start, middle and end frames for PreviewShot.
func CheckSequences(p Plan, media string) error {
	if err := p.Validate(); err != nil {
		return err
	}
	var errs []error
	for _, seq := range p.Sequences() {
		dir := filepath.Join(media, filepath.FromSlash(seq.Dir))
		if err := checkSequence(dir, seq); err != nil {
			errs = append(errs, fmt.Errorf("shot %q: %w", seq.Shot, err))
		}
	}
	return errors.Join(errs...)
}

func checkSequence(dir string, seq Sequence) error {
	m, err := gamedebug.LoadMovieManifest(dir)
	if err != nil {
		return err
	}
	if m.Frames <= 0 {
		return fmt.Errorf("%s: movie.yaml has %d frames, want at least 1", dir, m.Frames)
	}
	if m.Size.Width != seq.Size.Width || m.Size.Height != seq.Size.Height {
		return fmt.Errorf("%s: movie.yaml size is %dx%d, want %dx%d", dir, m.Size.Width, m.Size.Height, seq.Size.Width, seq.Size.Height)
	}
	if seq.Range.FPS > 0 && m.FPS != seq.Range.FPS {
		return fmt.Errorf("%s: movie.yaml fps is %d, want %d", dir, m.FPS, seq.Range.FPS)
	}
	var errs []error
	// For PreviewShot, verify every frame is a valid PNG of seq.Size and review start, middle and end frames are not blank.
	review := map[int]bool{
		1:                  true,
		(m.Frames + 1) / 2: true,
		m.Frames:           true,
	}
	for i := 1; i <= m.Frames; i++ {
		framePath := filepath.Join(dir, fmt.Sprintf("frame-%06d.png", i))
		if err := checkImage(framePath, seq.Size); err != nil {
			errs = append(errs, err)
			continue
		}
		if seq.Shot == PreviewShot && review[i] {
			data, err := os.ReadFile(framePath)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if err := CheckPreviewPNG(data, framePath); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// checkImage reports whether the file at name is a PNG of size.
func checkImage(name string, size Size) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return checkPNGReader(f, name, size)
}

// CheckGalleryPNG reports whether data, named name in its errors, is a gallery cover: a PNG of GalleryLandscape or GalleryPortrait that is not blank.
func CheckGalleryPNG(data []byte, name string) error {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s: not a PNG: %w", name, err)
	}
	b := img.Bounds()
	if got := (Size{b.Dx(), b.Dy()}); got != GalleryLandscape && got != GalleryPortrait {
		return fmt.Errorf("%s is %dx%d, want a gallery cover of 1280x720, or 720x1280 for a portrait template", name, got.Width, got.Height)
	}
	return checkNotBlank(img, name)
}

// CheckPreviewPNG reports whether data, named name in its errors, is a valid hover preview frame: a PNG within PreviewMaxLandscape or PreviewMaxPortrait that is not blank.
func CheckPreviewPNG(data []byte, name string) error {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s: not a PNG: %w", name, err)
	}
	b := img.Bounds()
	if err := CheckPreviewSize(Size{b.Dx(), b.Dy()}); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return checkNotBlank(img, name)
}

// checkNotBlank reports an error when every pixel of img has the same color, as a frame captured before anything is drawn has.
func checkNotBlank(img image.Image, name string) error {
	b := img.Bounds()
	if b.Empty() {
		return fmt.Errorf("%s is empty", name)
	}
	switch src := img.(type) {
	case *image.NRGBA:
		o0 := src.PixOffset(b.Min.X, b.Min.Y)
		r0, g0, b0, a0 := src.Pix[o0], src.Pix[o0+1], src.Pix[o0+2], src.Pix[o0+3]
		w := b.Dx()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			off := src.PixOffset(b.Min.X, y)
			row := src.Pix[off : off+w*4]
			for i := 0; i < len(row); i += 4 {
				if row[i] != r0 || row[i+1] != g0 || row[i+2] != b0 || row[i+3] != a0 {
					return nil
				}
			}
		}
		return fmt.Errorf("%s is blank: every pixel is #%02x%02x%02x%02x", name, r0, g0, b0, a0)
	case *image.RGBA:
		o0 := src.PixOffset(b.Min.X, b.Min.Y)
		r0, g0, b0, a0 := src.Pix[o0], src.Pix[o0+1], src.Pix[o0+2], src.Pix[o0+3]
		w := b.Dx()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			off := src.PixOffset(b.Min.X, y)
			row := src.Pix[off : off+w*4]
			for i := 0; i < len(row); i += 4 {
				if row[i] != r0 || row[i+1] != g0 || row[i+2] != b0 || row[i+3] != a0 {
					// Different premultiplied RGBA bytes can still map to the same NRGBA64 when both have alpha 0; confirm via NRGBA64Model.
					first := color.NRGBA64Model.Convert(src.RGBAAt(b.Min.X, b.Min.Y))
					if color.NRGBA64Model.Convert(color.RGBA{R: row[i], G: row[i+1], B: row[i+2], A: row[i+3]}) != first {
						return nil
					}
				}
			}
		}
		c := color.NRGBAModel.Convert(color.RGBA{R: r0, G: g0, B: b0, A: a0}).(color.NRGBA)
		return fmt.Errorf("%s is blank: every pixel is #%02x%02x%02x%02x", name, c.R, c.G, c.B, c.A)
	case *image.Paletted:
		o0 := src.PixOffset(b.Min.X, b.Min.Y)
		idx0 := src.Pix[o0]
		first := color.NRGBA64Model.Convert(src.Palette[idx0])
		w := b.Dx()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			off := src.PixOffset(b.Min.X, y)
			row := src.Pix[off : off+w]
			for _, idx := range row {
				if idx != idx0 && color.NRGBA64Model.Convert(src.Palette[idx]) != first {
					return nil
				}
			}
		}
		c := color.NRGBAModel.Convert(first).(color.NRGBA)
		return fmt.Errorf("%s is blank: every pixel is #%02x%02x%02x%02x", name, c.R, c.G, c.B, c.A)
	}
	first := color.NRGBA64Model.Convert(img.At(b.Min.X, b.Min.Y))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if color.NRGBA64Model.Convert(img.At(x, y)) != first {
				return nil
			}
		}
	}
	c := color.NRGBAModel.Convert(first).(color.NRGBA)
	return fmt.Errorf("%s is blank: every pixel is #%02x%02x%02x%02x", name, c.R, c.G, c.B, c.A)
}

func checkPNGBytes(data []byte, name string, size Size) error {
	return checkPNGReader(bytes.NewReader(data), name, size)
}

func checkPNGReader(r io.Reader, name string, size Size) error {
	cfg, err := png.DecodeConfig(r)
	if err != nil {
		return fmt.Errorf("%s: not a PNG: %w", name, err)
	}
	if cfg.Width != size.Width || cfg.Height != size.Height {
		gotAspect := float64(cfg.Width) / float64(max(cfg.Height, 1))
		wantAspect := float64(size.Width) / float64(max(size.Height, 1))
		if math.Abs(gotAspect-wantAspect)/wantAspect > 0.001 {
			return fmt.Errorf("%s is %dx%d, want %dx%d (aspect ratio %.3f vs %.3f)", name, cfg.Width, cfg.Height, size.Width, size.Height, gotAspect, wantAspect)
		}
		return fmt.Errorf("%s is %dx%d, want %dx%d", name, cfg.Width, cfg.Height, size.Width, size.Height)
	}
	return nil
}
