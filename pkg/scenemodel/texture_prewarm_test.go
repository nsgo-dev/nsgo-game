package scenemodel

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const prewarmMagic = "PREWARM!"

// prewarmDecode decodes the images of prewarmImage; each test sets its own.
var prewarmDecode atomic.Pointer[func(name string) error]

func init() {
	image.RegisterFormat("prewarm", prewarmMagic, func(r io.Reader) (image.Image, error) {
		b, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		if err := (*prewarmDecode.Load())(strings.TrimPrefix(string(b), prewarmMagic)); err != nil {
			return nil, err
		}
		img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		img.SetNRGBA(0, 0, color.NRGBA{R: uint8(len(b)), A: 255})
		return img, nil
	}, func(io.Reader) (image.Config, error) {
		return image.Config{ColorModel: color.NRGBAModel, Width: 1, Height: 1}, nil
	})
}

func prewarmImage(content, name string) perf5227GLBImage {
	return perf5227GLBImage{bytes: []byte(prewarmMagic + content), mimeType: "image/png", name: name}
}

func prewarmScene(t *testing.T, models int) (*sceneformat.SceneDoc, fstest.MapFS) {
	t.Helper()
	files := fstest.MapFS{}
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world"}}}
	for i := range models {
		normal := prewarmImage(fmt.Sprintf("normal %d", i), fmt.Sprintf("normal_%d", i))
		path := fmt.Sprintf("models/m%d.glb", i)
		files[path] = &fstest.MapFile{Data: perf5227MakeTexturedGridGLB(t, i, 2, 2, prewarmImage("shared", fmt.Sprintf("base_%d", i)), &normal)}
		doc.Layers[0].Objects = append(doc.Layers[0].Objects, sceneformat.ObjectDoc{ID: fmt.Sprintf("o%d", i), Model: path})
	}
	return doc, files
}

func TestBuildDecodesTexturesInParallel(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("requires GOMAXPROCS >= 2")
	}
	doc, files := prewarmScene(t, 3)
	var decoded, running atomic.Int32
	var alone atomic.Bool
	together := make(chan struct{})
	decode := func(string) error {
		decoded.Add(1)
		if running.Add(1) == 2 {
			close(together)
		}
		select {
		case <-together:
		case <-time.After(5 * time.Second):
			alone.Store(true)
		}
		return nil
	}
	prewarmDecode.Store(&decode)
	if _, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files)); err != nil {
		t.Fatal(err)
	}
	if alone.Load() {
		t.Error("the images were decoded one after the other")
	}
	if n := decoded.Load(); n != 4 {
		t.Errorf("decoded %d images, want 4: the shared one once and each model's normal map", n)
	}
}

// The textures a build makes, with the names and the sharing that depend on the order it meets them in, are those of a build on one processor.
func TestBuildTexturesSameOnAnyNumberOfProcessors(t *testing.T) {
	doc, files := prewarmScene(t, 6)
	decode := func(string) error { return nil }
	prewarmDecode.Store(&decode)
	describe := func() []string {
		t.Helper()
		b, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
		if err != nil {
			t.Fatal(err)
		}
		index := make(map[*Texture]int)
		var out []string
		for _, d := range b.Drawables {
			for _, p := range d.Parts {
				for _, tex := range []*Texture{p.Material.BaseColorTexture, p.Material.NormalTexture} {
					if _, ok := index[tex]; !ok {
						index[tex] = len(index)
					}
					out = append(out, fmt.Sprintf("%s %d %s %v %v", d.Object, index[tex], tex.Name, tex.Image, tex.Encoded))
				}
			}
		}
		return out
	}
	many := describe()
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	one := describe()
	if len(one) != 12 || !reflect.DeepEqual(one, many) {
		t.Errorf("textures on one processor\n%s\nand on several\n%s", strings.Join(one, "\n"), strings.Join(many, "\n"))
	}
}

func TestBuildReportsFirstTextureThatFails(t *testing.T) {
	doc, files := prewarmScene(t, 4)
	bad := errors.New("bad pixels")
	decode := func(name string) error {
		if name == "normal 1" || name == "normal 3" {
			return fmt.Errorf("%s: %w", name, bad)
		}
		return nil
	}
	prewarmDecode.Store(&decode)
	_, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
	var at *ObjectError
	if !errors.Is(err, bad) || !errors.As(err, &at) || at.Object != "o1" || !strings.Contains(err.Error(), "normal 1") {
		t.Fatalf("Build: %v, want the failure of o1's normal map", err)
	}
}

func TestPrewarmLeavesUnusedImagesAlone(t *testing.T) {
	doc, files := prewarmScene(t, 3)
	files["steel.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\n")}
	doc.Layers[0].Objects[1].Material = "steel.material.yaml"
	var names bytes.Buffer
	decode := func(name string) error {
		if name == "normal 1" {
			names.WriteString(name)
		}
		return nil
	}
	prewarmDecode.Store(&decode)
	if _, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files)); err != nil {
		t.Fatal(err)
	}
	if names.Len() > 0 {
		t.Errorf("decoded %s of a model that a material file covers", names.String())
	}
}

func BenchmarkBuildTexturedModels(b *testing.B) {
	files := fstest.MapFS{}
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world"}}}
	for i := range 6 {
		normal := perf5227GLBImage{bytes: perf5227EncodePNG(b, 1024, 10+i), mimeType: "image/png"}
		path := fmt.Sprintf("m%d.glb", i)
		files[path] = &fstest.MapFile{Data: perf5227MakeTexturedGridGLB(b, i, 2, 2, perf5227GLBImage{bytes: perf5227EncodePNG(b, 1024, i), mimeType: "image/png"}, &normal)}
		doc.Layers[0].Objects = append(doc.Layers[0].Objects, sceneformat.ObjectDoc{ID: fmt.Sprintf("o%d", i), Model: path})
	}
	for b.Loop() {
		if _, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files)); err != nil {
			b.Fatal(err)
		}
	}
}
