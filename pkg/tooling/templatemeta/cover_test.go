package templatemeta_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/templatemeta"
)

// coverPNG returns a w by h PNG with one pixel drawn, or a blank one when blank is set.
func coverPNG(t *testing.T, w, h int, blank bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if !blank {
		img.SetNRGBA(w/2, h/2, color.NRGBA{R: 255, G: 200, A: 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestManifestRefusesACoverThatIsNotAPNGInTheTemplate(t *testing.T) {
	for _, cover := range []string{"../cover.png", "/cover.png", "cover.jpg", "media\\cover.png", "./cover.png"} {
		src := canonical + "cover: '" + cover + "'\n"
		_, err := templatemeta.Parse([]byte(src))
		if e, ok := loaderr.As(err); !ok || e.Field != "cover" {
			t.Errorf("cover %q: Parse = %v, want an error naming cover", cover, err)
		}
	}
	if _, err := templatemeta.Parse([]byte(canonical + "cover: media/cover.png\n")); err != nil {
		t.Errorf("cover media/cover.png: %v", err)
	}
}

func TestReadCover(t *testing.T) {
	portrait, err := templatemeta.Parse([]byte(canonical + "cover: cover.png\n"))
	if err != nil {
		t.Fatal(err)
	}
	landscape := portrait
	landscape.Orientation = "landscape"
	anyOrientation := portrait
	anyOrientation.Orientation = "any"

	for _, c := range []struct {
		name string
		m    templatemeta.Manifest
		w, h int
	}{
		{"portrait", portrait, 720, 1280},
		{"landscape", landscape, 1280, 720},
		{"any", anyOrientation, 1280, 720},
	} {
		want := coverPNG(t, c.w, c.h, false)
		got, err := templatemeta.ReadCover(c.m, fstest.MapFS{"cover.png": {Data: want}})
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: ReadCover = %d bytes, %v; want the %dx%d cover", c.name, len(got), err, c.w, c.h)
		}
	}

	refused := map[string]struct {
		m     templatemeta.Manifest
		files fstest.MapFS
		want  string
	}{
		"missing":            {portrait, fstest.MapFS{}, "cover.png"},
		"blank":              {portrait, fstest.MapFS{"cover.png": {Data: coverPNG(t, 720, 1280, true)}}, "blank"},
		"landscape portrait": {portrait, fstest.MapFS{"cover.png": {Data: coverPNG(t, 1280, 720, false)}}, "want 720x1280"},
		"store size":         {landscape, fstest.MapFS{"cover.png": {Data: coverPNG(t, 1920, 1080, false)}}, "1920x1080"},
		"not a PNG":          {landscape, fstest.MapFS{"cover.png": {Data: []byte("GIF89a")}}, "not a PNG"},
	}
	for name, c := range refused {
		if _, err := templatemeta.ReadCover(c.m, c.files); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: ReadCover = %v, want an error containing %q", name, err, c.want)
		}
	}

	none, err := templatemeta.Parse([]byte(canonical))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := templatemeta.ReadCover(none, fstest.MapFS{}); got != nil || err != nil {
		t.Errorf("ReadCover without a cover = %v, %v; want nil, nil", got, err)
	}
}

func TestManifestPreviewValidationAndRoundTrip(t *testing.T) {
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	valid := canonical + "preview:\n  source: https://cdn.nsgo.games/previews/puzzle2d.mp4\n  sha256: " + digest + "\n  size: 245760\n  width: 486\n  height: 864\n"
	m, err := templatemeta.Parse([]byte(valid))
	if err != nil {
		t.Fatalf("Parse valid preview: %v", err)
	}
	if m.Preview == nil || m.Preview.Source != "https://cdn.nsgo.games/previews/puzzle2d.mp4" || m.Preview.SHA256 != digest || m.Preview.Size != 245760 || m.Preview.Width != 486 || m.Preview.Height != 864 {
		t.Fatalf("Preview = %+v", m.Preview)
	}
	enc, err := templatemeta.Encode(m)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(enc) != valid {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", enc, valid)
	}

	refused := map[string]struct {
		block string
		field string
	}{
		"http url":          {"preview:\n  source: http://cdn.nsgo.games/p.mp4\n  sha256: " + digest + "\n  size: 100\n", "preview.source"},
		"not mp4":           {"preview:\n  source: https://cdn.nsgo.games/p.webm\n  sha256: " + digest + "\n  size: 100\n", "preview.source"},
		"short sha256":      {"preview:\n  source: https://cdn.nsgo.games/p.mp4\n  sha256: abcd\n  size: 100\n", "preview.sha256"},
		"uppercase sha256":  {"preview:\n  source: https://cdn.nsgo.games/p.mp4\n  sha256: " + strings.ToUpper(digest) + "\n  size: 100\n", "preview.sha256"},
		"zero size":         {"preview:\n  source: https://cdn.nsgo.games/p.mp4\n  sha256: " + digest + "\n  size: 0\n", "preview.size"},
		"width only":        {"preview:\n  source: https://cdn.nsgo.games/p.mp4\n  sha256: " + digest + "\n  size: 100\n  width: 486\n", "preview.width"},
		"portrait too wide": {"preview:\n  source: https://cdn.nsgo.games/p.mp4\n  sha256: " + digest + "\n  size: 100\n  width: 864\n  height: 486\n", "preview.width"},
	}
	for name, tc := range refused {
		_, err := templatemeta.Parse([]byte(canonical + tc.block))
		if e, ok := loaderr.As(err); !ok || e.Field != tc.field {
			t.Errorf("%s: Parse = %v, want loaderr on %s", name, err, tc.field)
		}
	}
}
