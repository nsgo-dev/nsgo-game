package editor_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/editor"
	"github.com/nsgo-dev/game/pkg/editor/keychain"
	"github.com/nsgo-dev/game/pkg/project"
	"github.com/nsgo-dev/game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const testWeChatGameAppID = "wx0123456789abcdef"

// openMiniGameReleaseEditor opens dir's project on the Build and Release screen with Review uploads open, as a person would before confirming.
func openMiniGameReleaseEditor(t *testing.T, dir string, kc keychain.Store) *editor.Editor {
	t.Helper()
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.Keychain = kc
	ed.ReleaseCheckRunner = func(context.Context, string) ([]assetcheck.Problem, time.Duration, error) {
		return nil, time.Millisecond, nil
	}
	ed.ReleaseReadinessInspector = func(string, string, *project.File) []editor.BuildReadinessItem { return nil }
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenBuildReleaseScreen(); err != nil {
		t.Fatal(err)
	}
	if err := ed.ReviewReleaseUploads(); err != nil {
		t.Fatal(err)
	}
	return ed
}

func miniGameItem(t *testing.T, ed *editor.Editor) editor.ReleaseUploadItem {
	t.Helper()
	for _, it := range ed.BuildReleaseSnapshot().UploadReview.Items {
		if it.Platform == "minigame" {
			return it
		}
	}
	t.Fatalf("no minigame item in Review uploads: %+v", ed.BuildReleaseSnapshot().UploadReview.Items)
	return editor.ReleaseUploadItem{}
}

func writeMiniGameReleaseProject(t *testing.T, targets, nsgoYAML string) string {
	t.Helper()
	dir := writeBuildReleaseProject(t, "export:\n  presets:\n    - platform: minigame"+targets+"\n")
	if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte(nsgoYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMiniGameDestinations(t *testing.T) {
	for dest, label := range map[editor.PublishDestination]string{
		editor.PublishDestWeChatGame: "WeChat Mini Game",
		editor.PublishDestDouyinGame: "Douyin Mini Game",
	} {
		if !dest.Valid() || dest.DisplayName() != label {
			t.Errorf("%q: Valid %v, DisplayName %q, want %q", dest, dest.Valid(), dest.DisplayName(), label)
		}
	}
	all := editor.AllPublishDestinations()
	for _, dest := range []editor.PublishDestination{editor.PublishDestWeChatGame, editor.PublishDestDouyinGame} {
		found := false
		for _, d := range all {
			found = found || d == dest
		}
		if !found {
			t.Errorf("AllPublishDestinations lacks %q", dest)
		}
	}
	if dest, track := editor.DefaultPublishDestinationForPlatform("minigame_douyin"); dest != editor.PublishDestDouyinGame || track != "versioned upload" {
		t.Errorf("minigame_douyin defaults to %q (%q)", dest, track)
	}
}

// TestMiniGamePresetPublishesItsReleaseDirectory: a minigame preset's row goes to the mini game destination of its first target, with minigame.appid (else miniprogram.appid, as nsgo build falls back to it) and the release directory nsgo build writes as its artifact, and offers a phone preview.
func TestMiniGamePresetPublishesItsReleaseDirectory(t *testing.T) {
	for _, tc := range []struct {
		name, targets, nsgo string
		dest                editor.PublishDestination
		appID, release      string
	}{
		{"douyin", "\n      targets: [minigame_douyin]", "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminigame:\n  appid:\n    douyin: " + testDouyinAppID + "\n", editor.PublishDestDouyinGame, testDouyinAppID, "releases/minigame/douyin"},
		{"no targets", "", "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminigame:\n  appid:\n    wechat: " + testWeChatGameAppID + "\nminiprogram:\n  appid:\n    wechat: " + testWeChatAppID + "\n", editor.PublishDestWeChatGame, testWeChatGameAppID, "releases/minigame/wechat"},
		{"mini program AppID fallback", "\n      targets: [minigame_wechat]", "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminiprogram:\n  appid:\n    wechat: " + testWeChatAppID + "\n", editor.PublishDestWeChatGame, testWeChatAppID, "releases/minigame/wechat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeMiniGameReleaseProject(t, tc.targets, tc.nsgo)
			ed := openMiniGameReleaseEditor(t, dir, keychain.NewMemory())
			it := miniGameItem(t, ed)
			if it.Destination != tc.dest || it.AppID != tc.appID {
				t.Fatalf("item = %+v, want destination %q with AppID %q", it, tc.dest, tc.appID)
			}
			if it.ArtifactName != tc.release || !strings.HasSuffix(filepath.ToSlash(it.ArtifactPath), "/"+tc.release) {
				t.Fatalf("artifact = %q at %q, want the release directory %s", it.ArtifactName, it.ArtifactPath, tc.release)
			}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return editor.EditorView(cx, ed)
			}, nsgotest.Size(1440, 900))
			app.Settle()
			for _, sel := range []string{"id:build-upload-preview-minigame", "id:build-upload-mini-desc"} {
				if !app.Exists(sel) {
					t.Errorf("Review uploads has no %s", sel)
				}
			}
		})
	}
}

// TestMiniGameUploadChecksThenUploadsWithoutAKey: with no key in the keychain a mini game still uploads, as nsgo publish miniprogram then drives the logged-in developer tool, and the upload follows a -check run and carries the description.
func TestMiniGameUploadChecksThenUploadsWithoutAKey(t *testing.T) {
	dir := writeMiniGameReleaseProject(t, "\n      targets: [minigame_wechat]", "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminigame:\n  appid:\n    wechat: "+testWeChatGameAppID+"\n")
	// The record hashes the release directory nsgo build would have written.
	built := filepath.Join(dir, "dist", "releases", "minigame", "wechat")
	if err := os.MkdirAll(built, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(built, "game.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	ed := openMiniGameReleaseEditor(t, dir, keychain.NewMemory())
	if err := ed.SetReleaseUploadDescription("minigame", "  New levels  "); err != nil {
		t.Fatal(err)
	}
	var (
		mu   sync.Mutex
		reqs []editor.ReleaseUploadRequest
	)
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(_ context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()
		return editor.ReleaseUploadResult{Destination: req.Destination}, nil
	})
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseUpload(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reqs) != 2 || !reqs[0].Check || reqs[1].Check || reqs[1].Preview != "" {
		t.Fatalf("requests = %+v, want a check and then an upload", reqs)
	}
	for _, req := range reqs {
		if req.Destination != editor.PublishDestWeChatGame || req.AppID != testWeChatGameAppID || req.Credential.Secret != "" || req.Description != "New levels" {
			t.Fatalf("request = %+v", req)
		}
	}
	if it := miniGameItem(t, ed); it.Status != editor.UploadStatusDone {
		t.Fatalf("item after upload = %+v", it)
	}
	if _, err := os.Stat(editor.PublishRecordPath(dir, editor.PublishDestWeChatGame)); err != nil {
		t.Fatalf("the upload left no publish record (item %+v): %v", miniGameItem(t, ed), err)
	}
}

func TestMiniGameFailedCheckStopsTheUpload(t *testing.T) {
	dir := writeMiniGameReleaseProject(t, "\n      targets: [minigame_wechat]", "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminigame:\n  appid:\n    wechat: "+testWeChatGameAppID+"\n")
	ed := openMiniGameReleaseEditor(t, dir, keychain.NewMemory())
	uploads := 0
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(_ context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		if req.Check {
			return editor.ReleaseUploadResult{}, errors.New("WeChat refuses this upload key from 203.0.113.9")
		}
		uploads++
		return editor.ReleaseUploadResult{}, nil
	})
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseUpload(); err == nil || !strings.Contains(err.Error(), "203.0.113.9") {
		t.Fatalf("upload after a failed check = %v, want the check's error", err)
	}
	if it := miniGameItem(t, ed); uploads != 0 || it.Status != editor.UploadStatusFailed || it.StatusMessage != "Preflight failed" {
		t.Fatalf("uploads %d, item %+v", uploads, it)
	}
}

// TestMiniGamePreviewShowsTheQRCodeAndRecordsNothing: a row switched to preview previews instead of uploading, without a check, into a PNG beside the release directory, then shows the QR code nsgo publish wrote and records no release.
func TestMiniGamePreviewShowsTheQRCodeAndRecordsNothing(t *testing.T) {
	dir := writeMiniGameReleaseProject(t, "\n      targets: [minigame_douyin]", "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminigame:\n  appid:\n    douyin: "+testDouyinAppID+"\n")
	ed := openMiniGameReleaseEditor(t, dir, keychain.NewMemory())
	if err := ed.SetReleaseUploadPreview("minigame", true); err != nil {
		t.Fatal(err)
	}
	qr := filepath.Join(t.TempDir(), "qr.png")
	writeSolidPNG(t, qr, 8, 8)
	var reqs []editor.ReleaseUploadRequest
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(_ context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		reqs = append(reqs, req)
		return editor.ReleaseUploadResult{PreviewImage: qr}, nil
	})
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseUpload(); err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 1 || reqs[0].Check || !strings.HasSuffix(filepath.ToSlash(reqs[0].Preview), "/releases/minigame/douyin-preview.png") {
		t.Fatalf("requests = %+v, want one preview beside the release directory", reqs)
	}
	it := miniGameItem(t, ed)
	if it.PreviewImage != qr || it.Status != editor.UploadStatusDone || it.StatusMessage != "Previewed" {
		t.Fatalf("item after preview = %+v", it)
	}
	if _, err := os.Stat(editor.PublishRecordPath(dir, editor.PublishDestDouyinGame)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a preview was recorded as a release: %v", err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()
	if !app.Exists("id:build-upload-preview-qr-minigame") {
		t.Fatal("Review uploads does not show the preview's QR code")
	}
}

func TestSetReleaseUploadDescriptionAndPreviewRefuseWhatTheyCannotSend(t *testing.T) {
	dir := writeBuildReleaseProject(t, "export:\n  presets:\n    - platform: web\n    - platform: minigame\n")
	ed := openMiniGameReleaseEditor(t, dir, keychain.NewMemory())
	if err := ed.SetReleaseUploadDescription("minigame", strings.Repeat("关", 200)); err != nil {
		t.Fatalf("200 characters refused: %v", err)
	}
	if err := ed.SetReleaseUploadDescription("minigame", strings.Repeat("关", 201)); err == nil {
		t.Fatal("201 characters accepted")
	}
	if err := ed.SetReleaseUploadDescription("minigame", "two\nlines"); err == nil {
		t.Fatal("a line break accepted")
	}
	if err := ed.SetReleaseUploadDescription("web", "itch"); err == nil {
		t.Fatal("a description set on an itch.io row")
	}
	if err := ed.SetReleaseUploadPreview("web", true); err == nil {
		t.Fatal("a preview set on an itch.io row")
	}
	if err := ed.SetReleaseUploadPreview("nonesuch", true); err == nil {
		t.Fatal("a preview set on a missing row")
	}
}

func TestSetMiniProgramAppIDForAMiniGameWritesMiniGameAppID(t *testing.T) {
	dir := writeMiniGameReleaseProject(t, "\n      targets: [minigame_wechat]", "# kept\nname: Demo\nid: dev.example.demo\nversion: 1.0.0\nminiprogram:\n  appid:\n    wechat: "+testWeChatAppID+"\n")
	ed := openMiniGameReleaseEditor(t, dir, keychain.NewMemory())
	if err := ed.SetMiniProgramAppID(editor.PublishDestWeChatGame, testWeChatGameAppID); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, project.NSGoFileName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "# kept") || !strings.Contains(text, "miniprogram:\n  appid:\n    wechat: "+testWeChatAppID) || !strings.Contains(text, "minigame:\n  appid:\n    wechat: "+testWeChatGameAppID) {
		t.Fatalf("nsgo.yaml after setting the mini game AppID:\n%s", text)
	}
	if got := miniGameItem(t, ed).AppID; got != testWeChatGameAppID {
		t.Fatalf("item AppID = %q, want %q", got, testWeChatGameAppID)
	}
}
