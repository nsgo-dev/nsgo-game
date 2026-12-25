package assetbuild_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/manifest"
)

// TestManifestRecordsLoopsOfCompressedSounds converts a looping sound to AAC and MP3, with the loop from its sidecar and from its smpl chunk, and checks the report, the manifest and what a preset's own manifest gets (#5061).
func TestManifestRecordsLoopsOfCompressedSounds(t *testing.T) {
	for _, format := range []string{"aac", "mp3"} {
		for _, from := range []string{"sidecar", "smpl"} {
			t.Run(format+" "+from, func(t *testing.T) {
				root := newProject(t)
				// An AAC output must be .m4a, whose edit list records the encoder's priming samples.
				ext := format
				if format == "aac" {
					ext = "m4a"
				}
				out := "assets/jump." + ext
				editProject(t, root, "      out: assets/jump.wav\n", "      out: "+out+"\n      format: "+format+"\n")
				builder := func() assetbuild.Builder {
					return assetbuild.Builder{Audio: &audioconv.Encoder{Runner: &fakeEncoder{version: "1"}, GOOS: "linux"}}
				}
				gen := func() string {
					t.Helper()
					data, err := os.ReadFile(filepath.Join(root, "gen/assets_gen.go"))
					if err != nil {
						t.Fatal(err)
					}
					return string(data)
				}
				build(t, root, builder())
				plain := gen()
				if strings.Contains(plain, "RegisterAuthoredLoop") || strings.Contains(plain, "pkg/sound") {
					t.Fatalf("the manifest of a sound without a loop mentions one:\n%s", plain)
				}

				// The source runs at 16 kHz and game.yaml converts it to 8 kHz; frames 401 to 1201 land on output frames 201 to 601.
				if from == "sidecar" {
					writeFile(t, filepath.Join(root, "sfx/jump.wav.import.yaml"), []byte("version: 1\naudio: {format: "+format+", loop: {start: 401, end: 1201}}\n"))
				} else {
					src := filepath.Join(root, "sfx/jump.wav")
					buf, err := audioconv.ReadWAVFile(src)
					if err != nil {
						t.Fatal(err)
					}
					buf.Loop = &audioconv.Loop{Start: 401, End: 1201}
					if err := audioconv.WriteWAVFile(src, buf); err != nil {
						t.Fatal(err)
					}
				}
				want := manifest.Loop{Start: 25125 * time.Microsecond, End: 75125 * time.Microsecond}
				loopOf := func(r *assetbuild.Report) *manifest.Loop {
					for _, target := range r.Targets {
						if target.ID == "audio "+out {
							return target.Loop
						}
					}
					return nil
				}
				if l := loopOf(build(t, root, builder())); l == nil || *l != want {
					t.Fatalf("reported loop = %v, want %v", l, want)
				}
				line := `sound.RegisterAuthoredLoop("asset:jump.` + ext + `", SoundJump, 25125000, 75125000)`
				looped := gen()
				if !strings.Contains(looped, line) {
					t.Fatalf("the manifest lacks %s:\n%s", line, looped)
				}
				// Nothing changed, so a check passes, also on a fresh checkout without the cache.
				for range 2 {
					b := builder()
					b.Check = true
					r := build(t, root, b)
					if n := r.Count(assetbuild.Stale); n != 0 {
						t.Fatalf("a check finds %d stale targets", n)
					}
					if err := os.RemoveAll(filepath.Join(root, ".game")); err != nil {
						t.Fatal(err)
					}
				}

				a, err := loadAssets(root)
				if err != nil {
					t.Fatal(err)
				}
				b := assetbuild.Builder{Root: root}
				loops, err := b.ManifestLoops(a, nil)
				if err != nil || len(loops) != 1 || loops["jump."+ext] != want {
					t.Fatalf("ManifestLoops = %v, %v", loops, err)
				}
				if loops, err = b.ManifestLoops(a, func(string) bool { return false }); err != nil || len(loops) != 0 {
					t.Fatalf("ManifestLoops with every path left out = %v, %v", loops, err)
				}
			})
		}
	}
}

// TestLoopOfARawAACStreamFails builds a looping sound into a .aac output, an ADTS stream that cannot record the encoder's priming samples, which would shift the recorded loop, and expects the build to refuse it (#5061).
func TestLoopOfARawAACStreamFails(t *testing.T) {
	root := newProject(t)
	editProject(t, root, "      out: assets/jump.wav\n", "      out: assets/jump.aac\n      format: aac\n")
	writeFile(t, filepath.Join(root, "sfx/jump.wav.import.yaml"), []byte("version: 1\naudio: {format: aac, loop: {start: 401, end: 1201}}\n"))
	_, err := tryBuild(root, assetbuild.Builder{Audio: &audioconv.Encoder{Runner: &fakeEncoder{version: "1"}, GOOS: "linux"}})
	want := "sfx/jump.wav: a looping sound converted to aac needs an .m4a output, but assets/jump.aac is a raw AAC stream"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Build error = %v, want it to mention %q", err, want)
	}
}
