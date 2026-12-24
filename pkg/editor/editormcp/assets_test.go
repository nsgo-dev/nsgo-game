package editormcp_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
)

type assetReadReply struct {
	Items []struct {
		Label  string `json:"label"`
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	} `json:"items"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

func writeTestWAV(t *testing.T, dir, rel string) {
	t.Helper()
	samples := make([]float64, 22050*2*2)
	for i := 0; i < len(samples); i += 2 {
		samples[i] = 0.25
		samples[i+1] = -0.25
	}
	var buf bytes.Buffer
	if err := audioconv.EncodeWAV(&buf, &audioconv.Buffer{SampleRate: 22050, Channels: 2, Samples: samples}); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, dir, rel, buf.String())
}

func TestAssetReadAudioPreview(t *testing.T) {
	f := openFixture(t)
	writeTestWAV(t, f.dir, "sounds/loop.wav")
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)
	refused := call(t, cs, editormcp.ToolAssetRead, map[string]any{"paths": []string{"sounds/loop.wav"}})
	if !refused.IsError || !strings.Contains(text(refused), "Art and audio files") {
		t.Fatalf("audio with art and audio off = (isErr=%v, %q), want privacy refusal", refused.IsError, text(refused))
	}
	if err := f.ed.SetAgentPrivacy(editor.PrivacyArtAndAudio, true); err != nil {
		t.Fatal(err)
	}
	res := call(t, cs, editormcp.ToolAssetRead, map[string]any{"paths": []string{"sounds/loop.wav"}, "start": 0.25})
	mustOK(t, res)
	var got struct {
		Path       string  `json:"path"`
		SHA256     string  `json:"sha256"`
		SampleRate int     `json:"sampleRate"`
		Frames     int     `json:"frames"`
		Duration   float64 `json:"durationSeconds"`
	}
	structured(t, res, &got)
	if got.Path != "sounds/loop.wav" || got.SampleRate != 16000 || got.Frames <= 0 || !(got.Duration <= 15.001) {
		t.Fatalf("audio metadata = %+v", got)
	}
	var audio *mcp.AudioContent
	for _, content := range res.Content {
		if candidate, ok := content.(*mcp.AudioContent); ok {
			audio = candidate
		}
	}
	if audio == nil || audio.MIMEType != "audio/wav" {
		t.Fatalf("audio content = %#v", audio)
	}
	decoded, err := audioconv.DecodeWAV(bytes.NewReader(audio.Data))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.SampleRate != 16000 || decoded.Channels != 1 || decoded.Duration() > 15*time.Second {
		t.Fatalf("decoded preview = rate %d channels %d duration %s", decoded.SampleRate, decoded.Channels, decoded.Duration())
	}
}

func TestAssetReadOggPreview(t *testing.T) {
	f := openFixture(t)
	ogg, err := os.ReadFile(filepath.Join("..", "..", "tooling", "audioconv", "testdata", "chime.ogg"))
	if err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, f.dir, "sounds/chime.ogg", string(ogg))
	if err := f.ed.SetAgentPrivacy(editor.PrivacyArtAndAudio, true); err != nil {
		t.Fatal(err)
	}
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)
	res := call(t, cs, editormcp.ToolAssetRead, map[string]any{"paths": []string{"sounds/chime.ogg"}})
	mustOK(t, res)
	var audio *mcp.AudioContent
	for _, content := range res.Content {
		if candidate, ok := content.(*mcp.AudioContent); ok {
			audio = candidate
		}
	}
	if audio == nil || audio.MIMEType != "audio/wav" {
		t.Fatalf("audio content = %#v", audio)
	}
	decoded, err := audioconv.DecodeWAV(bytes.NewReader(audio.Data))
	if err != nil {
		t.Fatal(err)
	}
	// The chime is 0.3 s of stereo at 22050 Hz.
	if decoded.SampleRate != 16000 || decoded.Channels != 1 || decoded.Frames() < 4790 || decoded.Frames() > 4810 || !(decoded.Peak() >= 0.05) {
		t.Fatalf("decoded preview = rate %d channels %d frames %d peak %v", decoded.SampleRate, decoded.Channels, decoded.Frames(), decoded.Peak())
	}
}

// writeTestPNG writes a w×h PNG filled with c at rel in dir and returns its sha256.
func writeTestPNG(t *testing.T, dir, rel string, w, h int, c color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, dir, rel, buf.String())
	sum := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(sum[:])
}

func countColor(img image.Image, want color.NRGBA) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA) == want {
				n++
			}
		}
	}
	return n
}

func TestAssetReadContactSheet(t *testing.T) {
	f := openFixture(t)
	red := color.NRGBA{R: 0xff, A: 0xff}
	green := color.NRGBA{G: 0xff, A: 0xff}
	blue := color.NRGBA{B: 0xff, A: 0xff}
	sums := []string{
		writeTestPNG(t, f.dir, "art/a.png", 400, 200, red),
		writeTestPNG(t, f.dir, "art/b.png", 8, 8, green),
		writeTestPNG(t, f.dir, "art/clear.png", 64, 64, color.NRGBA{}),
		writeTestPNG(t, f.dir, "art/d.png", 100, 300, blue),
	}
	if err := f.ed.SetAgentPrivacy(editor.PrivacyArtAndAudio, true); err != nil {
		t.Fatal(err)
	}
	// The sheet is the project's art, not the viewport, so the viewport switch does not gate it.
	if err := f.ed.SetAgentPrivacy(editor.PrivacyViewportImages, false); err != nil {
		t.Fatal(err)
	}
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	paths := []string{"art/a.png", "art/b.png", "art/clear.png", "art/d.png"}
	res := call(t, cs, editormcp.ToolAssetRead, map[string]any{"paths": paths, "maxEdge": 256})
	mustOK(t, res)
	var got assetReadReply
	structured(t, res, &got)
	sheet := pngOf(t, res)
	if sheet.Bounds().Dx() != got.Width || sheet.Bounds().Dy() != got.Height || got.Width > 256 || got.Height > 256 || got.Width == 0 {
		t.Fatalf("sheet %v, structured %dx%d, want both within 256", sheet.Bounds(), got.Width, got.Height)
	}
	if len(got.Items) != len(paths) {
		t.Fatalf("items = %+v, want %d", got.Items, len(paths))
	}
	wantLabels := []string{"1 a.png", "2 b.png", "3 clear.png", "4 d.png"}
	for i, it := range got.Items {
		if it.Path != paths[i] || it.Label != wantLabels[i] || it.SHA256 != sums[i] {
			t.Errorf("item %d = %+v, want path %s, label %q, sha256 %s", i, it, paths[i], wantLabels[i], sums[i])
		}
	}
	if got.Items[0].Width != 400 || got.Items[0].Height != 200 {
		t.Errorf("item 1 size = %dx%d, want the source's 400x200", got.Items[0].Width, got.Items[0].Height)
	}
	// The 8x8 image is drawn at its own size, never upscaled.
	if n := countColor(sheet, green); n != 64 {
		t.Errorf("green pixels = %d, want 64 for an 8x8 image drawn unscaled", n)
	}
	// The large images are scaled down into their cells, and still shown.
	if countColor(sheet, red) == 0 || countColor(sheet, blue) == 0 {
		t.Errorf("red or blue image missing from the sheet")
	}
	// The transparent image shows the gray matte: cell 3 is the bottom-left of a 2x2 grid.
	cell := got.Width / 2
	if c := color.NRGBAModel.Convert(sheet.At(cell/2, cell+cell/2+4)).(color.NRGBA); c != (color.NRGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}) {
		t.Errorf("transparent image's cell center = %v, want the gray matte", c)
	}
	// Each cell carries a white label.
	if countColor(sheet, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}) == 0 {
		t.Errorf("no label drawn")
	}

	// The same files give the same sheet.
	again := call(t, cs, editormcp.ToolAssetRead, map[string]any{"paths": paths, "maxEdge": 256})
	var buf1, buf2 bytes.Buffer
	if err := png.Encode(&buf1, sheet); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&buf2, pngOf(t, again)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf1.Bytes(), buf2.Bytes()) {
		t.Errorf("two reads of unchanged files gave different sheets")
	}

	// Twelve items at the smallest edge still fit.
	twelve := make([]string, 12)
	for i := range twelve {
		twelve[i] = "art/b.png"
	}
	res = call(t, cs, editormcp.ToolAssetRead, map[string]any{"paths": twelve, "maxEdge": 128})
	mustOK(t, res)
	structured(t, res, &got)
	if got.Width > 128 || got.Height > 128 || len(got.Items) != 12 {
		t.Fatalf("twelve items at 128: %dx%d with %d items", got.Width, got.Height, len(got.Items))
	}
}

func TestAssetReadRefusals(t *testing.T) {
	f := openFixture(t)
	writeTestPNG(t, f.dir, "art/a.png", 4, 4, color.NRGBA{R: 0xff, A: 0xff})
	writeProjectFile(t, f.dir, ".env", "TOKEN="+secretMarker+"\n")
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Art and audio files may not leave this computer by default.
	res := call(t, cs, editormcp.ToolAssetRead, map[string]any{"paths": []string{"art/a.png"}})
	if !res.IsError || !strings.Contains(text(res), "Art and audio files") {
		t.Fatalf("asset_read with art and audio off = (isErr=%v, %q), want the privacy refusal", res.IsError, text(res))
	}

	if err := f.ed.SetAgentPrivacy(editor.PrivacyArtAndAudio, true); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.png")
	writeTestPNG(t, filepath.Dir(outside), "outside.png", 4, 4, color.NRGBA{A: 0xff})
	symlinked := true
	if err := os.Symlink(outside, filepath.Join(f.dir, "art", "link.png")); err != nil {
		symlinked = false
	}
	if symlinked {
		if err := os.Symlink("a.png", filepath.Join(f.dir, "art", "inside-link.png")); err != nil {
			t.Fatal(err)
		}
	}
	thirteen := make([]string, 13)
	for i := range thirteen {
		thirteen[i] = "art/a.png"
	}
	cases := map[string]map[string]any{
		"13 items":         {"paths": thirteen},
		"no items":         {"paths": []string{}},
		"maxEdge 127":      {"paths": []string{"art/a.png"}, "maxEdge": 127},
		"maxEdge 1025":     {"paths": []string{"art/a.png"}, "maxEdge": 1025},
		"parent path":      {"paths": []string{"../outside.png"}},
		"absolute path":    {"paths": []string{outside}},
		"a credential":     {"paths": []string{".env"}},
		"not an image":     {"paths": []string{"game.yaml"}},
		"a missing file":   {"paths": []string{"art/none.png"}},
		"unknown argument": {"paths": []string{"art/a.png"}, "max_edge": 256},
	}
	if symlinked {
		cases["a symlink out"] = map[string]any{"paths": []string{"art/link.png"}}
		cases["a symlink in"] = map[string]any{"paths": []string{"art/inside-link.png"}}
	}
	for name, args := range cases {
		res := call(t, cs, editormcp.ToolAssetRead, args)
		if !res.IsError {
			t.Errorf("%s: asset_read succeeded, want a refusal", name)
			continue
		}
		if strings.Contains(text(res), secretMarker) {
			t.Errorf("%s: refusal leaked the file: %q", name, text(res))
		}
	}
	res = call(t, cs, editormcp.ToolAssetRead, map[string]any{"paths": []string{".env"}})
	assertSecretRefused(t, "asset_read .env", text(res), res.IsError)
}
