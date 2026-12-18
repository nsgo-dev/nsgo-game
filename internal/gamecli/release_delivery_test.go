package gamecli

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	assetsremote "github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/sizecheck"
)

func writeProjectResources(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	for rel, data := range files {
		p := filepath.Join(dir, "resources", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func copyDirFiles(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func stubNSGoBuildWithOutput(t *testing.T, dir string, targets []string, extraFiles map[string]map[string][]byte) *[][]string {
	t.Helper()
	var calls [][]string
	saved := runNSGo
	savedVerify := verifyRelease
	savedHost := releaseHost
	runNSGo = func(args, env []string, stdout, stderr io.Writer) error {
		calls = append(calls, slices.Clone(args))
		outDir := filepath.Join(dir, "dist")
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "-output" {
				if filepath.IsAbs(args[i+1]) {
					outDir = args[i+1]
				} else {
					outDir = filepath.Join(dir, args[i+1])
				}
			}
		}
		for _, target := range targets {
			pkgDir := sizecheck.PackageDir(outDir, "Test Game", "0.1.0", target)
			if err := os.MkdirAll(pkgDir, 0o755); err != nil {
				return err
			}
			if _, err := os.Stat(filepath.Join(dir, "resources")); err == nil {
				copyDirFiles(t, filepath.Join(dir, "resources"), filepath.Join(pkgDir, "resources"))
			}
			for rel, data := range extraFiles[target] {
				p := filepath.Join(pkgDir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(p, data, 0o644); err != nil {
					return err
				}
			}
		}
		return nil
	}
	verifyRelease = func(*releaseplan.Plan) error { return nil }
	releaseHost = releaseplan.AllTargetsHost
	t.Cleanup(func() {
		runNSGo = saved
		verifyRelease = savedVerify
		releaseHost = savedHost
	})
	return &calls
}

func TestReleaseDeliveryLayoutPerPreset(t *testing.T) {
	gameYAML := `version: 2
export:
  output: dist
  presets:
    - name: wechat
      platform: miniprogram
      targets: [miniprogram_wechat]
      delivery:
        main: [boot]
        subpackages:
          chapter1: [level1, level2]
          chapter2: [level3]
        remote: [music]
        caps: { main: 4MiB, total: 30MiB }
    - name: browser
      platform: web
      delivery:
        main: [boot]
        subpackages:
          chapter1: [level1, level2]
          chapter2: [level3]
        remote: [music]
        caps: { main: 4MiB, total: 30MiB }
`
	dir := newGameDir(t, gameYAML)
	writeProjectResources(t, dir, map[string][]byte{
		"boot/logo.bin":   bytes.Repeat([]byte("b"), 32),
		"ui/hud.bin":      bytes.Repeat([]byte("u"), 24), // unmentioned group stays in main
		"level1/map.bin":  bytes.Repeat([]byte("1"), 64),
		"level2/map.bin":  bytes.Repeat([]byte("2"), 48),
		"level3/boss.bin": bytes.Repeat([]byte("3"), 80),
		"music/theme.ogg": bytes.Repeat([]byte("m"), 512),
		"splash.png":      bytes.Repeat([]byte("s"), 16), // loose top-level file stays in main
	})

	stubNSGoBuildWithOutput(t, dir, []string{"miniprogram_wechat", "web"}, map[string]map[string][]byte{
		"miniprogram_wechat": {
			"app.json":             []byte(`{"pages":["pages/index/index"],"subPackages":[{"root":"nsgo-app","name":"nsgo-app","pages":["index"]}]}` + "\n"),
			"nsgo-app/app.wasm.br": bytes.Repeat([]byte("w"), 128),
		},
		"web": {
			"index.html": []byte("<html></html>\n"),
		},
	})

	a, _, stderr := newTestApp(t)
	if code := run([]string{"release", dir}, a); code != 0 {
		t.Fatalf("exit %d (stderr:\n%s)", code, stderr)
	}

	// Verify miniprogram_wechat layout: main keeps boot + ui + splash.png; subpackages hold chapter1 & chapter2; music is remote.
	mpDir := sizecheck.PackageDir(filepath.Join(dir, "dist"), "Test Game", "0.1.0", "miniprogram_wechat")
	for _, mustExist := range []string{
		"resources/boot/logo.bin",
		"resources/ui/hud.bin",
		"resources/splash.png",
		"subpackages/chapter1/resources/level1/map.bin",
		"subpackages/chapter1/resources/level2/map.bin",
		"subpackages/chapter2/resources/level3/boss.bin",
	} {
		if _, err := os.Stat(filepath.Join(mpDir, filepath.FromSlash(mustExist))); err != nil {
			t.Errorf("miniprogram_wechat missing %s: %v", mustExist, err)
		}
	}
	for _, mustBeGone := range []string{
		"resources/level1/map.bin",
		"resources/level2/map.bin",
		"resources/level3/boss.bin",
		"resources/music/theme.ogg",
	} {
		if _, err := os.Stat(filepath.Join(mpDir, filepath.FromSlash(mustBeGone))); !os.IsNotExist(err) {
			t.Errorf("miniprogram_wechat still has %s in main resources/", mustBeGone)
		}
	}

	// Verify app.json declares nsgo-app + chapter1 + chapter2 in deterministic sorted order.
	appRaw, err := os.ReadFile(filepath.Join(mpDir, "app.json"))
	if err != nil {
		t.Fatalf("read app.json: %v", err)
	}
	var appJSON struct {
		SubPackages []struct {
			Name string `json:"name"`
			Root string `json:"root"`
		} `json:"subPackages"`
	}
	if err := json.Unmarshal(appRaw, &appJSON); err != nil {
		t.Fatalf("unmarshal app.json: %v", err)
	}
	if len(appJSON.SubPackages) != 3 ||
		appJSON.SubPackages[0].Name != "nsgo-app" ||
		appJSON.SubPackages[1].Name != "chapter1" ||
		appJSON.SubPackages[1].Root != "subpackages/chapter1" ||
		appJSON.SubPackages[2].Name != "chapter2" ||
		appJSON.SubPackages[2].Root != "subpackages/chapter2" {
		t.Fatalf("app.json subPackages = %+v", appJSON.SubPackages)
	}

	// Verify remote manifest for miniprogram_wechat.
	mpRemoteBytes, err := os.ReadFile(filepath.Join(dir, "dist", "remote", "miniprogram_wechat", assetsremote.ManifestFile))
	if err != nil {
		t.Fatalf("read miniprogram remote.yaml: %v", err)
	}
	mpRemote, err := assetsremote.ParseManifest(mpRemoteBytes)
	if err != nil || len(mpRemote.Files) != 1 || mpRemote.Files[0].URI != "asset:music/theme.ogg" {
		t.Fatalf("miniprogram remote manifest = %+v, err=%v", mpRemote, err)
	}

	// Verify web layout: subpackages collapse into main resources/, no subpackages/ folder created, remote extracted.
	webDir := sizecheck.PackageDir(filepath.Join(dir, "dist"), "Test Game", "0.1.0", "web")
	for _, mustExist := range []string{
		"resources/boot/logo.bin",
		"resources/ui/hud.bin",
		"resources/level1/map.bin",
		"resources/level2/map.bin",
		"resources/level3/boss.bin",
	} {
		if _, err := os.Stat(filepath.Join(webDir, filepath.FromSlash(mustExist))); err != nil {
			t.Errorf("web missing collapsed asset %s: %v", mustExist, err)
		}
	}
	if _, err := os.Stat(filepath.Join(webDir, "subpackages")); !os.IsNotExist(err) {
		t.Errorf("web should not create subpackages/ directory")
	}
	if _, err := os.Stat(filepath.Join(webDir, "resources", "music", "theme.ogg")); !os.IsNotExist(err) {
		t.Errorf("web still has remote file music/theme.ogg in resources/")
	}
}

func TestReleaseDeliveryCapFailureReportsLargestFiles(t *testing.T) {
	t.Run("pre-build main cap fails before nsgo build", func(t *testing.T) {
		gameYAML := `version: 2
export:
  presets:
    - name: wechat
      platform: miniprogram
      targets: [miniprogram_wechat]
      delivery:
        main: [boot]
        subpackages:
          chapter1: [level1]
        remote: [music]
        caps: { main: 100B, total: 1KiB }
`
		dir := newGameDir(t, gameYAML)
		writeProjectResources(t, dir, map[string][]byte{
			"boot/huge.png":   bytes.Repeat([]byte("h"), 150),
			"boot/small.png":  bytes.Repeat([]byte("s"), 10),
			"level1/map.bin":  bytes.Repeat([]byte("l"), 40),
			"music/theme.ogg": bytes.Repeat([]byte("m"), 5000), // remote does not count against package caps
		})
		calls := recordNSGo(t, nil)
		a, _, stderr := newTestApp(t)
		if code := run([]string{"release", dir}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr:\n%s)", code, stderr)
		}
		if len(*calls) != 0 {
			t.Fatalf("nsgo build ran despite cap failure: %v", *calls)
		}
		msg := stderr.String()
		for _, want := range []string{"package caps exceeded", "main is 60 bytes over 100", "boot/huge.png", "boot/small.png"} {
			if !strings.Contains(msg, want) {
				t.Errorf("stderr missing %q:\n%s", want, msg)
			}
		}
	})

	t.Run("post-build total cap catches built module and lists largest files", func(t *testing.T) {
		gameYAML := `version: 2
export:
  output: dist
  presets:
    - name: wechat
      platform: miniprogram
      targets: [miniprogram_wechat]
      delivery:
        main: [boot]
        subpackages:
          chapter1: [level1]
        remote: [music]
        caps: { main: 2KiB, total: 500B }
`
		dir := newGameDir(t, gameYAML)
		writeProjectResources(t, dir, map[string][]byte{
			"boot/logo.bin":   bytes.Repeat([]byte("b"), 40),
			"level1/map.bin":  bytes.Repeat([]byte("l"), 60),
			"music/theme.ogg": bytes.Repeat([]byte("m"), 4096),
		})
		stubNSGoBuildWithOutput(t, dir, []string{"miniprogram_wechat"}, map[string]map[string][]byte{
			"miniprogram_wechat": {
				"app.json":             []byte(`{"pages":["pages/index/index"],"subPackages":[{"root":"nsgo-app","name":"nsgo-app","pages":["index"]}]}` + "\n"),
				"nsgo-app/app.wasm.br": bytes.Repeat([]byte("w"), 450),
			},
		})
		a, _, stderr := newTestApp(t)
		if code := run([]string{"release", dir}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr:\n%s)", code, stderr)
		}
		msg := stderr.String()
		for _, want := range []string{"package caps exceeded", "total is", "app.wasm.br", "resources/level1/map.bin"} {
			if !strings.Contains(msg, want) {
				t.Errorf("stderr missing %q:\n%s", want, msg)
			}
		}
	})
}

func TestReleaseDeliveryRefusesUnknownAndInvalidGroups(t *testing.T) {
	t.Run("unknown group", func(t *testing.T) {
		gameYAML := `version: 2
export:
  presets:
    - platform: miniprogram
      targets: [miniprogram_wechat]
      delivery:
        main: [boot]
        subpackages:
          chapter1: [missing_group]
`
		dir := newGameDir(t, gameYAML)
		writeProjectResources(t, dir, map[string][]byte{
			"boot/logo.bin": []byte("ok"),
		})
		calls := recordNSGo(t, nil)
		a, _, stderr := newTestApp(t)
		if code := run([]string{"release", dir}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr:\n%s)", code, stderr)
		}
		if len(*calls) != 0 {
			t.Fatalf("nsgo build ran despite unknown group")
		}
		if !strings.Contains(stderr.String(), `unknown group "missing_group"`) {
			t.Fatalf("stderr = %q, want unknown group error", stderr.String())
		}
	})

	t.Run("duplicate group in delivery", func(t *testing.T) {
		gameYAML := `version: 2
export:
  presets:
    - platform: miniprogram
      targets: [miniprogram_wechat]
      delivery:
        main: [boot]
        remote: [boot]
`
		dir := newGameDir(t, gameYAML)
		calls := recordNSGo(t, nil)
		a, _, stderr := newTestApp(t)
		if code := run([]string{"release", dir}, a); code != 1 {
			t.Fatalf("exit %d, want 1 (stderr:\n%s)", code, stderr)
		}
		if len(*calls) != 0 {
			t.Fatalf("nsgo build ran despite duplicate group")
		}
		if !strings.Contains(stderr.String(), `asset group "boot" appears in both main and remote`) {
			t.Fatalf("stderr = %q, want duplicate group error", stderr.String())
		}
	})
}

func TestReleaseDeliveryDeterministicOutput(t *testing.T) {
	runOnce := func(t *testing.T) (dryOut string, appJSON, remoteYAML []byte) {
		t.Helper()
		gameYAML := `version: 2
export:
  output: dist
  presets:
    - name: wechat
      platform: miniprogram
      targets: [miniprogram_wechat]
      delivery:
        main: [boot]
        subpackages:
          chapter2: [level3]
          chapter1: [level2, level1]
        remote: [music]
        caps: { main: 4MiB, total: 30MiB }
`
		dir := newGameDir(t, gameYAML)
		writeProjectResources(t, dir, map[string][]byte{
			"boot/logo.bin":  []byte("boot-data"),
			"level1/a.bin":   []byte("level1-a"),
			"level2/b.bin":   []byte("level2-b"),
			"level3/c.bin":   []byte("level3-c"),
			"music/song.ogg": []byte("music-song"),
		})
		stubNSGoBuildWithOutput(t, dir, []string{"miniprogram_wechat"}, map[string]map[string][]byte{
			"miniprogram_wechat": {
				"app.json":             []byte(`{"pages":["pages/index/index"],"subPackages":[{"root":"nsgo-app","name":"nsgo-app","pages":["index"]}]}` + "\n"),
				"nsgo-app/app.wasm.br": []byte("wasm"),
			},
		})

		aDry, stdoutDry, stderrDry := newTestApp(t)
		if code := run([]string{"release", "-dry-run", dir}, aDry); code != 0 {
			t.Fatalf("dry-run exit %d (stderr:\n%s)", code, stderrDry)
		}
		// Normalize temp dir path out of command line for comparison.
		dryOut = strings.ReplaceAll(stdoutDry.String(), dir, "<DIR>")

		a, _, stderr := newTestApp(t)
		if code := run([]string{"release", dir}, a); code != 0 {
			t.Fatalf("release exit %d (stderr:\n%s)", code, stderr)
		}
		mpDir := sizecheck.PackageDir(filepath.Join(dir, "dist"), "Test Game", "0.1.0", "miniprogram_wechat")
		var err error
		appJSON, err = os.ReadFile(filepath.Join(mpDir, "app.json"))
		if err != nil {
			t.Fatal(err)
		}
		remoteYAML, err = os.ReadFile(filepath.Join(dir, "dist", "remote", "miniprogram_wechat", assetsremote.ManifestFile))
		if err != nil {
			t.Fatal(err)
		}
		return dryOut, appJSON, remoteYAML
	}

	dry1, app1, rem1 := runOnce(t)
	dry2, app2, rem2 := runOnce(t)
	if dry1 != dry2 {
		t.Fatalf("dry-run output differed:\n%s\nvs\n%s", dry1, dry2)
	}
	if !bytes.Equal(app1, app2) {
		t.Fatalf("app.json differed:\n%s\nvs\n%s", app1, app2)
	}
	if !bytes.Equal(rem1, rem2) {
		t.Fatalf("remote.yaml differed:\n%s\nvs\n%s", rem1, rem2)
	}
}
