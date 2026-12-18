package gltf_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// TestLoadFSReportsFileThatIsNotGLB checks that a .glb file without a complete GLB header, such as an HTML page or a download cut short, is reported as not being a GLB file that names the file, not as a JSON syntax error in a binary file.
func TestLoadFSReportsFileThatIsNotGLB(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want string
	}{
		{"text", "hello\n", `not a binary glTF file: the first 4 bytes are not "glTF"`},
		{"html", "<!DOCTYPE html><html></html>", `not a binary glTF file`},
		{"json", `{"asset":{"version":"2.0"}}`, `not a binary glTF file`},
		{"two bytes", "gl", "not a complete GLB file: it is 2 bytes long"},
		{"empty", "", "not a complete GLB file: it is empty"},
		{"short header", "glTF\x02\x00", "not a complete GLB file: it is 6 bytes long"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{"models/junk.glb", "models/JUNK.GLB"} {
				fsys := fstest.MapFS{name: {Data: []byte(tc.data)}}
				for _, load := range []func(fstest.MapFS, string) (*gltf.Document, error){
					func(f fstest.MapFS, p string) (*gltf.Document, error) { return gltf.LoadFS(f, p) },
					func(f fstest.MapFS, p string) (*gltf.Document, error) { return gltf.LoadModelFS(f, p) },
				} {
					_, err := load(fsys, name)
					if err == nil {
						t.Fatalf("%s loaded", name)
					}
					msg := err.Error()
					for _, want := range []string{name, tc.want, "re-export or re-download the model as binary glTF"} {
						if !strings.Contains(msg, want) {
							t.Errorf("error %q does not contain %q", msg, want)
						}
					}
					if strings.Contains(msg, "JSON:") || strings.Contains(msg, loaderr.FixSyntax) {
						t.Errorf("error %q reports a JSON syntax error", msg)
					}
				}
			}
		})
	}
}

// TestLoadReportsDataThatIsNeitherGLBNorJSON checks that bytes passed to Load that are neither a GLB container nor a JSON object are reported as such, and that a prefix of the GLB magic is reported as a truncated GLB.
func TestLoadReportsDataThatIsNeitherGLBNorJSON(t *testing.T) {
	for _, tc := range []struct{ data, want string }{
		{"hello\n", "neither a GLB container nor glTF JSON"},
		{"\ufeff  \n", "neither a GLB container nor glTF JSON"},
		{"g", "not a complete GLB file: it is 1 bytes long"},
		{"glT", "not a complete GLB file: it is 3 bytes long"},
	} {
		_, err := gltf.Load([]byte(tc.data), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), loaderr.FixSyntax) {
			t.Errorf("Load(%q) error = %v, want %q", tc.data, err, tc.want)
		}
	}
}

// TestLoadFSReportsJSONSyntaxInGLTF checks that a .gltf file with a JSON syntax error still reports it at its line and column.
func TestLoadFSReportsJSONSyntaxInGLTF(t *testing.T) {
	fsys := fstest.MapFS{"models/bad.gltf": {Data: []byte("{\n  \"asset\": {\"version\": \"2.0\"},\n  \"nodes\": [}\n}\n")}}
	_, err := gltf.LoadFS(fsys, "models/bad.gltf")
	e, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("LoadFS error = %v, want a *loaderr.Error", err)
	}
	if e.File != "models/bad.gltf" || e.Line != 3 || e.Column == 0 || !strings.Contains(e.Error(), "invalid JSON") || e.Fix != loaderr.FixSyntax {
		t.Fatalf("LoadFS error = %#v (%v), want invalid JSON at models/bad.gltf:3 with the syntax fix", e, err)
	}
}

// TestLoadFSReportsUnfetchedLFSGLB checks that a .glb that is an unfetched Git LFS pointer reports the pointer rather than a missing GLB header.
func TestLoadFSReportsUnfetchedLFSGLB(t *testing.T) {
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:1111111111111111111111111111111111111111111111111111111111111111\nsize 4096\n"
	_, err := gltf.LoadFS(fstest.MapFS{"robot.glb": {Data: []byte(pointer)}}, "robot.glb")
	if err == nil || !strings.Contains(err.Error(), "Git LFS pointer, content not fetched") || !strings.Contains(err.Error(), "robot.glb") {
		t.Fatalf("LoadFS error = %v, want the unfetched LFS pointer", err)
	}
}
