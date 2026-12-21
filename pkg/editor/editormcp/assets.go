package editormcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"  // asset_read decodes GIF project images.
	_ "image/jpeg" // asset_read decodes JPEG project images.
	"image/png"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
)

// ToolAssetRead is the tool that shows an agent up to assetReadMaxItems project images as one labeled contact sheet.
const ToolAssetRead = "asset_read"

const (
	assetReadMaxItems       = 12
	assetReadMinEdge        = 128
	assetReadMaxEdge        = 1024
	assetReadDefaultEdge    = 512
	assetReadMaxFileBytes   = 32 << 20
	assetReadMaxSourcePixel = 64 << 20
	assetReadMaxAudio       = 15 * time.Second
	assetReadPad            = 2
)

// assetReadMatte is the neutral gray every cell is drawn on, so transparent pixels and cutout edges stand out.
var assetReadMatte = color.RGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}

func assetTools() []Tool {
	return append([]Tool{{
		Name:        ToolAssetRead,
		Title:       "Read project images",
		Description: "Read 1 to 12 project images as one PNG contact sheet, or one WAV or Ogg Vorbis file as a mono 16 kHz WAV preview of at most 15 seconds. Paths are project-relative and each source is hashed from one snapshot. Refused while art and audio files may not leave this computer.",
		InputSchema: []byte(`{"type":"object","additionalProperties":false,"required":["paths"],"properties":{"paths":{"type":"array","minItems":1,"maxItems":12,"items":{"type":"string"},"description":"Image files, or one WAV or Ogg Vorbis file, by paths from the project root."},"maxEdge":{"type":"integer","minimum":128,"maximum":1024,"description":"The longest side of an image sheet; default 512."},"start":{"type":"number","minimum":0,"description":"Audio preview start offset in seconds; default 0."}}}`),
		Action:      ActionRead,
		Handler:     assetRead,
	}}, assetGenerationTools()...)
}

// assetReadItem is one cell of an asset_read contact sheet.
type assetReadItem struct {
	Label  string `json:"label"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// assetReadResult is asset_read's structured result.
type assetReadResult struct {
	Items  []assetReadItem `json:"items"`
	Width  int             `json:"width"`
	Height int             `json:"height"`
}

func assetRead(ctx context.Context, c *Call) (*Result, error) {
	var a struct {
		Paths   []string `json:"paths"`
		MaxEdge *int     `json:"maxEdge"`
		Start   float64  `json:"start"`
	}
	if err := c.Decode(&a); err != nil {
		return nil, err
	}
	if len(a.Paths) == 0 || len(a.Paths) > assetReadMaxItems {
		return nil, fmt.Errorf("asset_read: paths has %d items; pass 1 to %d", len(a.Paths), assetReadMaxItems)
	}
	maxEdge := assetReadDefaultEdge
	if a.MaxEdge != nil {
		maxEdge = *a.MaxEdge
		if maxEdge < assetReadMinEdge || maxEdge > assetReadMaxEdge {
			return nil, fmt.Errorf("asset_read: maxEdge %d is outside %d to %d", maxEdge, assetReadMinEdge, assetReadMaxEdge)
		}
	}
	var root string
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		root = projectRoot(ed)
		return nil
	}); err != nil {
		return nil, err
	}
	if root == "" {
		return nil, errors.New("asset_read: no project is open")
	}
	if len(a.Paths) == 1 && (strings.EqualFold(path.Ext(a.Paths[0]), ".wav") || strings.EqualFold(path.Ext(a.Paths[0]), ".ogg")) {
		return assetReadAudio(ctx, root, a.Paths[0], a.Start)
	}
	if a.Start != 0 {
		return nil, errors.New("asset_read: start is only valid for one WAV or Ogg Vorbis file")
	}
	imgs := make([]image.Image, 0, len(a.Paths))
	items := make([]assetReadItem, 0, len(a.Paths))
	for i, raw := range a.Paths {
		rel, err := cleanProjectPath(raw)
		if err != nil {
			return nil, fmt.Errorf("asset_read: %w", err)
		}
		// Each file is read once and hashed and decoded from that one snapshot, so the hash always describes the pixels shown.
		data, err := readAssetSnapshot(root, rel)
		if err != nil {
			return nil, fmt.Errorf("asset_read: %s: %w", rel, err)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("asset_read: %s is not a PNG, JPEG or GIF image: %w", rel, err)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > assetReadMaxSourcePixel {
			return nil, fmt.Errorf("asset_read: %s is %dx%d; images up to %d pixels are read", rel, cfg.Width, cfg.Height, assetReadMaxSourcePixel)
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("asset_read: %s: %w", rel, err)
		}
		sum := sha256.Sum256(data)
		imgs = append(imgs, img)
		items = append(items, assetReadItem{
			Label:  strconv.Itoa(i+1) + " " + path.Base(rel),
			Path:   rel,
			SHA256: hex.EncodeToString(sum[:]),
			Width:  img.Bounds().Dx(),
			Height: img.Bounds().Dy(),
		})
	}
	sheet := contactSheet(imgs, items, maxEdge)
	var buf bytes.Buffer
	if err := png.Encode(&buf, sheet); err != nil {
		return nil, fmt.Errorf("asset_read: encode the contact sheet: %w", err)
	}
	res := assetReadResult{Items: items, Width: sheet.Bounds().Dx(), Height: sheet.Bounds().Dy()}
	return &Result{
		Text:       fmt.Sprintf("A %dx%d contact sheet of %d project image(s), labeled in order 1 to %d.", res.Width, res.Height, len(items), len(items)),
		Structured: res,
		PNG:        buf.Bytes(),
	}, nil
}

type assetReadAudioResult struct {
	Path       string  `json:"path"`
	SHA256     string  `json:"sha256"`
	SampleRate int     `json:"sampleRate"`
	Frames     int     `json:"frames"`
	Duration   float64 `json:"durationSeconds"`
}

func assetReadAudio(ctx context.Context, root, raw string, start float64) (*Result, error) {
	if start < 0 || math.IsNaN(start) || math.IsInf(start, 0) {
		return nil, errors.New("asset_read: start must be finite and non-negative")
	}
	rel, err := cleanProjectPath(raw)
	if err != nil {
		return nil, fmt.Errorf("asset_read: %w", err)
	}
	data, err := readAssetSnapshot(root, rel)
	if err != nil {
		return nil, fmt.Errorf("asset_read: %s: %w", rel, err)
	}
	buf, err := audioconv.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("asset_read: %s: decode audio: %w", rel, err)
	}
	processed, err := audioconv.Process(buf, audioconv.Options{SampleRate: 16000, Channels: 1})
	if err != nil {
		return nil, fmt.Errorf("asset_read: %s: process audio: %w", rel, err)
	}
	startFrame := int(start * float64(processed.SampleRate))
	if startFrame > processed.Frames() {
		return nil, fmt.Errorf("asset_read: %s: start %.3f is beyond the %.3f-second audio", rel, start, processed.Duration().Seconds())
	}
	maxFrames := int(assetReadMaxAudio.Seconds() * float64(processed.SampleRate))
	endFrame := min(processed.Frames(), startFrame+maxFrames)
	processed.Samples = processed.Samples[startFrame*processed.Channels : endFrame*processed.Channels]
	var out bytes.Buffer
	if err := audioconv.EncodeWAV(&out, processed); err != nil {
		return nil, fmt.Errorf("asset_read: %s: encode preview: %w", rel, err)
	}
	sum := sha256.Sum256(data)
	meta := assetReadAudioResult{Path: rel, SHA256: hex.EncodeToString(sum[:]), SampleRate: processed.SampleRate, Frames: processed.Frames(), Duration: processed.Duration().Seconds()}
	return &Result{Text: fmt.Sprintf("A %.3f-second mono 16 kHz WAV preview of %s.", meta.Duration, rel), Structured: meta, Audio: out.Bytes(), AudioMIME: "audio/wav"}, nil
}

// readAssetSnapshot reads the regular file rel inside root, refusing one reached through a symlink or larger than assetReadMaxFileBytes.
func readAssetSnapshot(root, rel string) ([]byte, error) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	// root is symlink-free (projectRoot), so any difference after resolving means some part of rel is a symlink.
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	if real != abs {
		return nil, errors.New("the path goes through a symlink; name the file itself")
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, assetReadMaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > assetReadMaxFileBytes {
		return nil, fmt.Errorf("the file is larger than %d bytes", assetReadMaxFileBytes)
	}
	return data, nil
}

// contactSheet lays imgs out row-major in square cells on a gray matte, no side longer than maxEdge, each image scaled down to fit its cell under its label and never up.
func contactSheet(imgs []image.Image, items []assetReadItem, maxEdge int) *image.RGBA {
	n := len(imgs)
	cols := int(math.Ceil(math.Sqrt(float64(n))))
	rows := (n + cols - 1) / cols
	cell := maxEdge / max(cols, rows)
	face := basicfont.Face7x13
	labelH := face.Height + assetReadPad
	out := image.NewRGBA(image.Rect(0, 0, cols*cell, rows*cell))
	draw.Draw(out, out.Bounds(), &image.Uniform{C: assetReadMatte}, image.Point{}, draw.Src)
	for i, img := range imgs {
		x0, y0 := (i%cols)*cell, (i/cols)*cell
		// A darker frame separates neighboring cells, whose images may themselves be gray.
		frame := image.Rect(x0, y0, x0+cell, y0+cell)
		drawFrame(out, frame, color.RGBA{R: 0x50, G: 0x50, B: 0x50, A: 0xff})
		areaW, areaH := cell-2*assetReadPad, cell-labelH-2*assetReadPad
		b := img.Bounds()
		scale := min(1, float64(areaW)/float64(b.Dx()), float64(areaH)/float64(b.Dy()))
		w, h := max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))
		x := x0 + (cell-w)/2
		y := y0 + labelH + assetReadPad + (areaH-h)/2
		dst := image.Rect(x, y, x+w, y+h)
		if w == b.Dx() && h == b.Dy() {
			draw.Draw(out, dst, img, b.Min, draw.Over)
		} else {
			xdraw.CatmullRom.Scale(out, dst, img, b, xdraw.Over, nil)
		}
		drawLabel(out, face, items[i].Label, x0+assetReadPad, y0+assetReadPad, cell-2*assetReadPad)
	}
	return out
}

func drawFrame(dst *image.RGBA, r image.Rectangle, c color.RGBA) {
	u := &image.Uniform{C: c}
	draw.Draw(dst, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+1), u, image.Point{}, draw.Src)
	draw.Draw(dst, image.Rect(r.Min.X, r.Max.Y-1, r.Max.X, r.Max.Y), u, image.Point{}, draw.Src)
	draw.Draw(dst, image.Rect(r.Min.X, r.Min.Y, r.Min.X+1, r.Max.Y), u, image.Point{}, draw.Src)
	draw.Draw(dst, image.Rect(r.Max.X-1, r.Min.Y, r.Max.X, r.Max.Y), u, image.Point{}, draw.Src)
}

// drawLabel writes label in white on a black strip at (x, y), cut to the characters that fit in width.
func drawLabel(dst *image.RGBA, face *basicfont.Face, label string, x, y, width int) {
	fits := width / face.Advance
	runes := []rune(label)
	if len(runes) > fits {
		runes = runes[:max(0, fits)]
	}
	if len(runes) == 0 {
		return
	}
	strip := image.Rect(x, y, x+len(runes)*face.Advance, y+face.Height)
	draw.Draw(dst, strip, &image.Uniform{C: color.Black}, image.Point{}, draw.Src)
	d := font.Drawer{Dst: dst, Src: image.White, Face: face, Dot: fixed.P(x, y+face.Ascent)}
	d.DrawString(string(runes))
}
