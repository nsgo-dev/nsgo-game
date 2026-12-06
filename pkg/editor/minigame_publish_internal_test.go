package editor

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBuildNSGoPublishArgsForMiniGames(t *testing.T) {
	project := t.TempDir()
	out := filepath.Join(project, "dist")
	built := filepath.Join(out, "releases", "minigame", "wechat")
	if err := os.MkdirAll(built, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(built, "project.config.json"), []byte(`{"compileType":"game"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	base := ReleaseUploadRequest{ProjectDir: project, OutputDir: out, Destination: PublishDestWeChatGame, Version: "1.2.0"}
	for _, tc := range []struct {
		name string
		edit func(*ReleaseUploadRequest)
		want []string
	}{
		{"upload", func(*ReleaseUploadRequest) {}, []string{"publish", "miniprogram", "-target", "minigame_wechat", "-version", "1.2.0", "dist/releases/minigame/wechat"}},
		{"upload with a description", func(r *ReleaseUploadRequest) { r.Description = " New levels " }, []string{"publish", "miniprogram", "-target", "minigame_wechat", "-version", "1.2.0", "-desc", "New levels", "dist/releases/minigame/wechat"}},
		{"check", func(r *ReleaseUploadRequest) { r.Check = true; r.Description = "ignored" }, []string{"publish", "miniprogram", "-target", "minigame_wechat", "-version", "1.2.0", "-check", "dist/releases/minigame/wechat"}},
		{"preview", func(r *ReleaseUploadRequest) {
			r.Preview = filepath.Join(out, "releases", "minigame", "wechat-preview.png")
		}, []string{"publish", "miniprogram", "-target", "minigame_wechat", "-version", "1.2.0", "-preview", "dist/releases/minigame/wechat-preview.png", "dist/releases/minigame/wechat"}},
		{"douyin not built", func(r *ReleaseUploadRequest) { r.Destination = PublishDestDouyinGame }, []string{"publish", "miniprogram", "-target", "minigame_douyin", "-version", "1.2.0"}},
		{"mini program keeps its target", func(r *ReleaseUploadRequest) { r.Destination = PublishDestDouyin }, []string{"publish", "miniprogram", "-target", "miniprogram_douyin", "-version", "1.2.0"}},
		{"built project given as the artifact", func(r *ReleaseUploadRequest) { r.OutputDir = ""; r.ArtifactPath = built }, []string{"publish", "miniprogram", "-target", "minigame_wechat", "-version", "1.2.0", "dist/releases/minigame/wechat"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			tc.edit(&req)
			got, err := buildNSGoPublishArgs(req)
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				got[i] = filepath.ToSlash(got[i])
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("args = %q, want %q", got, tc.want)
			}
		})
	}
	for name, edit := range map[string]func(*ReleaseUploadRequest){
		"check and preview":      func(r *ReleaseUploadRequest) { r.Check = true; r.Preview = "qr.png" },
		"description too long":   func(r *ReleaseUploadRequest) { r.Description = strings.Repeat("a", 201) },
		"multi-line description": func(r *ReleaseUploadRequest) { r.Description = "a\nb" },
		"flag-like version":      func(r *ReleaseUploadRequest) { r.Version = "-check" },
	} {
		req := base
		edit(&req)
		if _, err := buildNSGoPublishArgs(req); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestBuildNSGoPublishEnvForMiniGames(t *testing.T) {
	base := []string{"PATH=/bin", "NSGO_MINIPROGRAM_UPLOAD_KEY=stale", "NSGO_MINIPROGRAM_APP_ID=wxstale"}
	env, secrets, err := buildNSGoPublishEnv(base, ReleaseUploadRequest{Destination: PublishDestDouyinGame, AppID: "tt07e3715e98c9aac0"})
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets) != 0 || slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "NSGO_MINIPROGRAM_UPLOAD_KEY=") }) || slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "NSGO_MINIPROGRAM_APP_ID=") }) {
		t.Fatalf("keyless env = %q, secrets %q", env, secrets)
	}
	env, secrets, err = buildNSGoPublishEnv(base, ReleaseUploadRequest{Destination: PublishDestWeChatGame, AppID: "wx0123456789abcdef", Credential: PublishCredential{Secret: "-----BEGIN PRIVATE KEY-----x"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(secrets, []string{"-----BEGIN PRIVATE KEY-----x"}) || !slices.Contains(env, "NSGO_MINIPROGRAM_UPLOAD_KEY=-----BEGIN PRIVATE KEY-----x") || slices.Contains(env, "NSGO_MINIPROGRAM_UPLOAD_KEY=stale") {
		t.Fatalf("keyed env = %q, secrets %q", env, secrets)
	}
	if slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "NSGO_MINIPROGRAM_APP_ID=") }) {
		t.Fatalf("keyed mini game env = %q passes an AppID", env)
	}
	env, _, err = buildNSGoPublishEnv(base, ReleaseUploadRequest{Destination: PublishDestWeChat, AppID: "wx0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(env, "NSGO_MINIPROGRAM_APP_ID=wx0123456789abcdef") || slices.Contains(env, "NSGO_MINIPROGRAM_APP_ID=wxstale") {
		t.Fatalf("mini program env = %q", env)
	}
	if _, _, err := buildNSGoPublishEnv(base, ReleaseUploadRequest{Destination: PublishDestItchIO}); err == nil {
		t.Fatal("itch.io without a key accepted")
	}
}

func TestPreviewImageFromLine(t *testing.T) {
	for line, want := range map[string]string{
		"file:///tmp/dist/releases/minigame/wechat-preview.png": filepath.FromSlash("/tmp/dist/releases/minigame/wechat-preview.png"),
		"file:///tmp/my%20game/qr.png":                          filepath.FromSlash("/tmp/my game/qr.png"),
		"file://localhost/tmp/qr.png":                           filepath.FromSlash("/tmp/qr.png"),
		"https://example.com/qr.png":                            "",
		"✓ previewed WeChat mini game wx0123456789abcdef":       "",
		"file://evil.example/tmp/qr.png":                        "",
		"see file:///tmp/qr.png":                                "",
	} {
		if got := previewImageFromLine(line); got != want {
			t.Errorf("previewImageFromLine(%q) = %q, want %q", line, got, want)
		}
	}
	if got := previewImageFromLine("file:///C:/dist/qr.png"); got != filepath.FromSlash("C:/dist/qr.png") {
		t.Errorf("Windows drive path = %q", got)
	}
}

// TestDefaultUploaderPicksUpThePreviewQRCode runs the uploader against a stand-in nsgo on PATH that prints what nsgo publish miniprogram -preview prints, and checks the arguments it got and the QR code path it reports.
func TestDefaultUploaderPicksUpThePreviewQRCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in nsgo is a shell script")
	}
	project := t.TempDir()
	bin := t.TempDir()
	argsLog := filepath.Join(bin, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsLog + "\necho '✓ previewed WeChat mini game wx0123456789abcdef'\necho \"file://$(pwd -P)/dist/releases/minigame/wechat-preview.png\"\n"
	if err := os.WriteFile(filepath.Join(bin, "nsgo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	req := ReleaseUploadRequest{
		ProjectDir:       project,
		OutputDir:        filepath.Join(project, "dist"),
		Destination:      PublishDestWeChatGame,
		DestinationLabel: PublishDestWeChatGame.DisplayName(),
		Version:          "1.2.0",
		Preview:          miniPreviewPath(project, filepath.Join(project, "dist"), "minigame_wechat"),
	}
	res, err := defaultReleaseUploader{}.Upload(context.Background(), req, nil)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(resolved, "dist", "releases", "minigame", "wechat-preview.png"); res.PreviewImage != want {
		t.Fatalf("PreviewImage = %q, want %q", res.PreviewImage, want)
	}
	logged, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	if want := "publish\nminiprogram\n-target\nminigame_wechat\n-version\n1.2.0\n-preview\ndist/releases/minigame/wechat-preview.png\n"; string(logged) != want {
		t.Fatalf("nsgo got %q, want %q", logged, want)
	}

	// A preview whose output names no QR code is a failure, not a silent success.
	if err := os.WriteFile(filepath.Join(bin, "nsgo"), []byte("#!/bin/sh\necho previewed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (defaultReleaseUploader{}).Upload(context.Background(), req, nil); err == nil {
		t.Fatal("a preview without a file:// URL passed")
	}
}

// TestArtifactSHA256OfAReleaseDirectory: a mini game's artifact is its release directory, whose digest depends on its files' paths and contents and on nothing else.
func TestArtifactSHA256OfAReleaseDirectory(t *testing.T) {
	write := func(root string, files map[string]string) {
		for rel, body := range files {
			p := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	files := map[string]string{"game.js": "x", "game.json": "{}", "subpackages/a/resources/m": "level"}
	a, b := t.TempDir(), t.TempDir()
	write(a, files)
	write(b, files)
	if err := os.MkdirAll(filepath.Join(b, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	sumA, err := artifactSHA256(a)
	if err != nil {
		t.Fatal(err)
	}
	if sumB, err := artifactSHA256(b); err != nil || sumB != sumA {
		t.Fatalf("same files, different digests: %s, %s (%v)", sumA, sumB, err)
	}
	write(b, map[string]string{"subpackages/a/resources/m": "level2"})
	if sumB, _ := artifactSHA256(b); sumB == sumA {
		t.Fatal("a changed file kept the digest")
	}
	write(a, map[string]string{"game.json": "", "subpackages/a/resources/m": ""})
	if err := os.Rename(filepath.Join(a, "game.js"), filepath.Join(a, "main.js")); err != nil {
		t.Fatal(err)
	}
	if sum, _ := artifactSHA256(a); sum == sumA {
		t.Fatal("a renamed file kept the digest")
	}
	file := filepath.Join(a, "main.js")
	if sum, err := artifactSHA256(file); err != nil || sum != "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881" {
		t.Fatalf("file digest = %s, %v", sum, err)
	}
}
