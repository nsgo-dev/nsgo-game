package editor_test

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/keychain"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const testMiniUploadKey = "wechat-upload-key-0123456789"

// openWeChatMiniGame opens a project whose only preset builds miniprogram_wechat, with nsgo.yaml's AppID, a saved upload key and a built package on disk, and Review uploads open.
func openWeChatMiniGame(t *testing.T, key string) (*editor.Editor, string) {
	t.Helper()
	dir := writeBuildReleaseProject(t, "export:\n  presets:\n    - platform: miniprogram\n      targets: [miniprogram_wechat]\n")
	nsgoYAML := "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminiprogram:\n  appid:\n    wechat: " + testWeChatAppID + "\n"
	if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte(nsgoYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	ed := openMiniProgramReleaseEditor(t, dir, keychain.NewMemory(), editor.PublishDestWeChat)
	if err := ed.StorePublishCredential(editor.PublishDestWeChat, "", key); err != nil {
		t.Fatal(err)
	}
	writeBuiltMiniGame(t, ed)
	return ed, dir
}

// writeBuiltMiniGame puts a built package where the open Review uploads row expects it.
func writeBuiltMiniGame(t *testing.T, ed *editor.Editor) {
	t.Helper()
	pkg := miniProgramItem(t, ed).ArtifactPath
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "game.js"), []byte("// built\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeQRPNG stands in for the QR image a developer tool writes. It runs on the upload goroutine, so it returns its error rather than failing the test.
func writeQRPNG(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, image.NewGray(image.Rect(0, 0, 29, 29))); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// TestMiniProgramPreviewStoresTheVendorQR: Preview on phone sends the built package as a preview, shows the QR image the tool wrote (an image, not a URL the editor encodes) with its expiry, and keeps it beside the package as the latest preview; a tool that writes no PNG leaves no image behind.
func TestMiniProgramPreviewStoresTheVendorQR(t *testing.T) {
	ed, dir := openWeChatMiniGame(t, testMiniUploadKey)
	expires := time.Date(2026, 12, 3, 10, 25, 0, 0, time.UTC)
	var (
		mu  sync.Mutex
		got []editor.ReleaseUploadRequest
	)
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(_ context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		mu.Lock()
		got = append(got, req)
		mu.Unlock()
		return editor.ReleaseUploadResult{QRExpiresAt: expires}, writeQRPNG(req.PreviewQRPath)
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()
	if app.Exists("id:build-mini-qr-miniprogram") {
		t.Fatal("a QR image is shown before any preview")
	}
	app.Press("id:build-mini-preview-miniprogram")
	if err := ed.WaitMiniProgramTask(); err != nil {
		t.Fatal(err)
	}
	app.Settle()

	if len(got) != 1 {
		t.Fatalf("uploader ran %d times, want 1", len(got))
	}
	req := got[0]
	if req.Destination != editor.PublishDestWeChat || req.MiniProgramAction != editor.MiniProgramPreview || req.AppID != testWeChatAppID || req.Credential.Secret != testMiniUploadKey {
		t.Fatalf("preview request = %+v", req)
	}
	if req.ArtifactPath != miniProgramItem(t, ed).ArtifactPath {
		t.Fatalf("preview sent %q, want the built package %q", req.ArtifactPath, miniProgramItem(t, ed).ArtifactPath)
	}

	st := ed.MiniProgramStatus(editor.PublishDestWeChat)
	if st.QRImagePath != "dist/miniprogram_wechat-preview.png" || !st.QRExpiresAt.Equal(expires) || st.QRVersion == 0 || st.Err != "" || st.Running {
		t.Fatalf("status after preview = %+v", st)
	}
	f, err := os.Open(filepath.Join(dir, filepath.FromSlash(st.QRImagePath)))
	if err != nil {
		t.Fatalf("the QR image is not kept beside the package: %v", err)
	}
	_, err = png.Decode(f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("kept QR image: %v", err)
	}
	if pixels, version := ed.MiniProgramPreviewImage(editor.PublishDestWeChat); pixels == nil || version != st.QRVersion {
		t.Fatalf("MiniProgramPreviewImage = %v, %d", pixels, version)
	}
	for _, sel := range []string{"id:build-mini-qr-miniprogram", "id:build-mini-qr-expires-miniprogram"} {
		if !app.Exists(sel) {
			t.Errorf("Build and Release screen has no %s", sel)
		}
	}
	snap := ed.BuildReleaseSnapshot()
	if len(snap.MiniPrograms) != 1 || snap.MiniPrograms[0].QRImagePath != st.QRImagePath {
		t.Fatalf("snapshot MiniPrograms = %+v", snap.MiniPrograms)
	}

	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(_ context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		return editor.ReleaseUploadResult{}, os.WriteFile(req.PreviewQRPath, []byte("https://example.com/not-an-image"), 0o644)
	})
	if err := ed.PreviewMiniProgram(editor.PublishDestWeChat); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitMiniProgramTask(); err == nil || !strings.Contains(err.Error(), "not a PNG") {
		t.Fatalf("preview without a PNG = %v, want a not-a-PNG error", err)
	}
	if after := ed.MiniProgramStatus(editor.PublishDestWeChat); after.QRVersion != st.QRVersion || after.Err == "" {
		t.Fatalf("a failed preview replaced the last QR image: %+v", after)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "dist"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			t.Errorf("temporary QR file left behind: %s", entry.Name())
		}
	}
}

// TestMiniProgramUploadChecksVersionAndDescription: an upload runs only with a major.minor.patch version and a description of at most 200 characters, and carries the description to the tool.
func TestMiniProgramUploadChecksVersionAndDescription(t *testing.T) {
	ed, _ := openWeChatMiniGame(t, testMiniUploadKey)
	var (
		mu    sync.Mutex
		calls []editor.ReleaseUploadRequest
	)
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(_ context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		mu.Lock()
		calls = append(calls, req)
		mu.Unlock()
		return editor.ReleaseUploadResult{Message: "Uploaded"}, nil
	})

	if err := ed.SetReleaseUploadDescription("miniprogram", strings.Repeat("a", editor.MaxMiniProgramDescriptionLen+1)); err == nil {
		t.Fatal("a 201-character description was accepted")
	}
	if err := ed.SetReleaseUploadDescription("miniprogram", "line one\nline two"); err == nil {
		t.Fatal("a two-line description was accepted")
	}
	// 200 characters is the limit whatever their byte length.
	desc := strings.Repeat("修", editor.MaxMiniProgramDescriptionLen)
	if err := ed.SetReleaseUploadDescription("miniprogram", desc); err != nil {
		t.Fatalf("a 200-character description: %v", err)
	}
	if err := ed.SetReleaseUploadDescription("web", "x"); err == nil {
		t.Fatal("a description was set on a row with no such upload")
	}
	base := editor.MiniProgramPreflight{Provider: "wechat", AppID: testWeChatAppID, Version: "1.2.3", UploadKey: testMiniUploadKey}
	long := base
	long.Description = strings.Repeat("b", editor.MaxMiniProgramDescriptionLen+1)
	if err := editor.ValidateMiniProgramPreflight(long); err == nil {
		t.Fatal("the preflight accepted a 201-character description")
	}

	if err := ed.SetReleaseVersion("1.2.3-beta"); err != nil {
		t.Fatal(err)
	}
	reopenMiniReview(t, ed)
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseUpload(); err == nil || !strings.Contains(err.Error(), "major.minor.patch") {
		t.Fatalf("upload of 1.2.3-beta = %v, want a major.minor.patch error", err)
	}
	if len(calls) != 0 {
		t.Fatal("the tool ran for a version that is not major.minor.patch")
	}

	if err := ed.SetReleaseVersion("1.2.4"); err != nil {
		t.Fatal(err)
	}
	reopenMiniReview(t, ed)
	if err := ed.SetReleaseUploadDescription("miniprogram", desc); err != nil {
		t.Fatal(err)
	}
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseUpload(); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Version != "1.2.4" || calls[0].Description != desc || calls[0].MiniProgramAction != editor.MiniProgramUpload {
		t.Fatalf("upload requests = %+v", calls)
	}
}

func reopenMiniReview(t *testing.T, ed *editor.Editor) {
	t.Helper()
	ed.CloseReviewUploads()
	if err := ed.ReviewReleaseUploads(); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetReleaseUploadDestination("miniprogram", editor.PublishDestWeChat); err != nil {
		t.Fatal(err)
	}
}

func TestParseMiniProgramRefusedIP(t *testing.T) {
	for _, tc := range []struct {
		text, want string
	}{
		{`Error: {"errCode":-10008,"errMsg":"invalid ip: 203.0.113.7, reference: https://developers.weixin.qq.com/miniprogram/dev/devtools/ci.html"}`, "203.0.113.7"},
		{"upload refused: invalid ip 198.51.100.20.", "198.51.100.20"},
		{"INVALID IP: 2001:db8::7 (add it to the allowlist)", "2001:db8::7"},
		{"invalid ip: ::ffff:192.0.2.1", "192.0.2.1"},
		{"publish miniprogram: WeChat refuses this upload key from 198.51.100.9: add the address to the key's IP allowlist", "198.51.100.9"},
		{"publish miniprogram: WeChat refuses this upload key from 2001:db8::9: add the address to the key's IP allowlist", "2001:db8::9"},
		{"invalid signature", ""},
		{"invalid ip: not-an-address", ""},
	} {
		addr, ok := editor.ParseMiniProgramRefusedIP(tc.text)
		if tc.want == "" {
			if ok {
				t.Errorf("ParseMiniProgramRefusedIP(%q) = %v, want none", tc.text, addr)
			}
			continue
		}
		if !ok || addr.String() != tc.want {
			t.Errorf("ParseMiniProgramRefusedIP(%q) = %v, %v, want %s", tc.text, addr, ok, tc.want)
		}
	}
}

// TestMiniProgramIPCheckReportsTheRefusedAddress: Check upload IP runs nsgo publish miniprogram -check on the built package with the saved key, reports the address from WeChat's "invalid ip" refusal as the one to allowlist, and reports the address as allowed once the vendor accepts it.
func TestMiniProgramIPCheckReportsTheRefusedAddress(t *testing.T) {
	ed, _ := openWeChatMiniGame(t, testMiniUploadKey)
	built := miniProgramItem(t, ed).ArtifactPath
	var (
		mu     sync.Mutex
		refuse = true
	)
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(_ context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		if req.MiniProgramAction != editor.MiniProgramCheck || req.ArtifactPath != built || req.Credential.Secret != testMiniUploadKey || req.PreviewQRPath != "" {
			t.Errorf("IP check request = %+v, want -check on the built package %s with the saved key", req, built)
		}
		mu.Lock()
		r := refuse
		mu.Unlock()
		if r {
			return editor.ReleaseUploadResult{}, errors.New(`nsgo publish (WeChat Mini Program): {"errCode":-10008,"errMsg":"invalid ip: 203.0.113.7, reference: https://developers.weixin.qq.com/miniprogram/dev/devtools/ci.html"}`)
		}
		return editor.ReleaseUploadResult{}, nil
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()
	app.Press("id:build-mini-ipcheck-miniprogram")
	if err := ed.WaitMiniProgramTask(); err != nil {
		t.Fatalf("an IP check that learns the address is not an error: %v", err)
	}
	app.Settle()
	st := ed.MiniProgramStatus(editor.PublishDestWeChat)
	if st.ReportedIP != "203.0.113.7" || st.IPAllowed || st.Err != "" || st.Task != editor.MiniProgramTaskIPCheck {
		t.Fatalf("status after a refused IP check = %+v", st)
	}
	if !app.Exists("id:build-mini-ip-refused-miniprogram") {
		t.Error("Build and Release screen does not name the address to allowlist")
	}
	if st.QRVersion != 0 {
		t.Fatal("an IP check showed a QR image")
	}

	mu.Lock()
	refuse = false
	mu.Unlock()
	if err := ed.CheckMiniProgramUploadIP(editor.PublishDestWeChat); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitMiniProgramTask(); err != nil {
		t.Fatal(err)
	}
	if st := ed.MiniProgramStatus(editor.PublishDestWeChat); !st.IPAllowed || st.ReportedIP != "" || st.QRVersion != 0 {
		t.Fatalf("status after an accepted IP check = %+v", st)
	}
}

// TestMiniProgramKeyRejectionMarksTheKeyUntilANewerOne: an upload the vendor refuses for its key marks the saved key as rejected on the screen, and saving a newer key clears the mark.
func TestMiniProgramKeyRejectionMarksTheKeyUntilANewerOne(t *testing.T) {
	ed, _ := openWeChatMiniGame(t, testMiniUploadKey)
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(context.Context, editor.ReleaseUploadRequest, func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		return editor.ReleaseUploadResult{}, errors.New(`{"errCode":-1,"errMsg":"invalid signature"}`)
	})
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseUpload(); err == nil {
		t.Fatal("a refused key uploaded")
	}
	app.Settle()
	if !ed.MiniProgramKeyRejected(editor.PublishDestWeChat) {
		t.Fatal("a key-rejection error did not mark the key")
	}
	if !app.Exists("id:build-mini-key-rejected-miniprogram") {
		t.Fatal("Build and Release screen does not say the key was rejected")
	}

	// An address refusal is not a key refusal.
	if editor.IsMiniProgramKeyRejection("invalid ip: 203.0.113.7") {
		t.Fatal("an IP refusal counts as a key rejection")
	}

	if err := ed.StorePublishCredential(editor.PublishDestWeChat, "", "wechat-upload-key-newer-987654321"); err != nil {
		t.Fatal(err)
	}
	app.Settle()
	if ed.MiniProgramKeyRejected(editor.PublishDestWeChat) {
		t.Fatal("saving a newer key did not clear the rejected mark")
	}
	if app.Exists("id:build-mini-key-rejected-miniprogram") {
		t.Fatal("Build and Release screen still says the key was rejected")
	}

	// A preview refused for the key marks it too.
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(context.Context, editor.ReleaseUploadRequest, func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		return editor.ReleaseUploadResult{}, errors.New("upload failed: invalid private key")
	})
	if err := ed.PreviewMiniProgram(editor.PublishDestWeChat); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitMiniProgramTask(); err == nil {
		t.Fatal("a refused preview reported no error")
	}
	if !ed.MiniProgramKeyRejected(editor.PublishDestWeChat) {
		t.Fatal("a refused preview did not mark the key")
	}
}

// TestMiniProgramKeySavedDuringATaskIsNotMarked: a refusal of the key a preview read leaves a newer key saved while the tool ran unmarked, and Review uploads cannot start while the preview drives the developer tool.
func TestMiniProgramKeySavedDuringATaskIsNotMarked(t *testing.T) {
	ed, _ := openWeChatMiniGame(t, testMiniUploadKey)
	started := make(chan struct{})
	release := make(chan struct{})
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(ctx context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		close(started)
		<-release
		return editor.ReleaseUploadResult{}, errors.New("invalid signature")
	})
	if err := ed.PreviewMiniProgram(editor.PublishDestWeChat); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); !errors.Is(err, editor.ErrMiniProgramTaskRunning) {
		t.Errorf("upload during a preview = %v, want ErrMiniProgramTaskRunning", err)
	}
	if err := ed.StorePublishCredential(editor.PublishDestWeChat, "", "wechat-upload-key-newer-987654321"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := ed.WaitMiniProgramTask(); err == nil {
		t.Fatal("a refused preview reported no error")
	}
	if ed.MiniProgramKeyRejected(editor.PublishDestWeChat) {
		t.Fatal("the refusal of the older key marked the newer one")
	}
}

// TestMiniProgramPreviewAndUploadArePersonOnly: an agent can start neither a preview, an IP check nor an upload, whatever the permission profile, and the tool never runs.
func TestMiniProgramPreviewAndUploadArePersonOnly(t *testing.T) {
	ed, _ := openWeChatMiniGame(t, testMiniUploadKey)
	if err := ed.SetAgentPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(context.Context, editor.ReleaseUploadRequest, func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		t.Error("the developer tool ran for an agent")
		return editor.ReleaseUploadResult{}, nil
	})
	for name, start := range map[string]func() error{
		"preview":  func() error { return ed.PreviewMiniProgram(editor.PublishDestWeChat) },
		"ip check": func() error { return ed.CheckMiniProgramUploadIP(editor.PublishDestWeChat) },
	} {
		if err := ed.WithAgentActor(start); !errors.Is(err, editor.ErrMiniProgramPersonOnly) {
			t.Errorf("agent %s = %v, want ErrMiniProgramPersonOnly", name, err)
		}
	}
	sessionID := ed.BuildReleaseSnapshot().UploadReview.SessionID
	if err := ed.WithAgentActor(func() error { return ed.ConfirmReleaseUploads(sessionID) }); !errors.Is(err, editor.ErrUploadRequiresPersonConfirmation) {
		t.Errorf("agent upload = %v, want ErrUploadRequiresPersonConfirmation", err)
	}
	if ed.MiniProgramTaskRunning() || ed.ReleaseUploadRunning() {
		t.Fatal("an agent started a mini program task or upload")
	}
}

// TestMiniProgramKeyNeverLeaks: when the developer tool echoes a PEM upload key line by line and the path of the key file, neither reaches the snapshot, the release log, the row's error, the returned error or the status line, for an upload and for a preview, through the default nsgo publish uploader.
func TestMiniProgramKeyNeverLeaks(t *testing.T) {
	binDir := t.TempDir()
	buildFakeCLI(t, binDir, "nsgo")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PUBLISH_FAIL", "")
	t.Setenv("FAKE_MINI_FAIL", "upload failed: invalid signature")

	keyBody := []string{"MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7", "VJTUt9Us8cKjMzEfYyjiWA4R4/M2bS1GB4t7NXp98C3SC6dVMvDu"}
	key := "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Join(keyBody, "\n") + "\n-----END RSA PRIVATE KEY-----"
	ed, _ := openWeChatMiniGame(t, key)
	ed.ReleaseUploader = nil
	ed.DiagnosticsLogDir = t.TempDir()
	if err := ed.SetReleaseVersion("1.0.1"); err != nil {
		t.Fatal(err)
	}
	reopenMiniReview(t, ed)
	writeBuiltMiniGame(t, ed)

	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	uploadErr := ed.WaitReleaseUpload()
	if uploadErr == nil || !strings.Contains(uploadErr.Error(), "invalid signature") {
		t.Fatalf("upload error = %v, want the tool's refusal", uploadErr)
	}
	if !ed.MiniProgramKeyRejected(editor.PublishDestWeChat) {
		t.Fatal("the tool's key refusal did not mark the key")
	}
	if err := ed.PreviewMiniProgram(editor.PublishDestWeChat); err != nil {
		t.Fatal(err)
	}
	previewErr := ed.WaitMiniProgramTask()
	if previewErr == nil {
		t.Fatal("preview with a failing tool reported no error")
	}

	snapJSON, err := json.Marshal(ed.BuildReleaseSnapshot())
	if err != nil {
		t.Fatal(err)
	}
	logData, err := os.ReadFile(filepath.Join(ed.DiagnosticsLogDir, editor.ChildLogReleaseBuild+".log"))
	if err != nil {
		t.Fatalf("release log: %v", err)
	}
	if !strings.Contains(string(logData), "invalid signature") {
		t.Fatalf("release log does not carry the tool's output:\n%s", logData)
	}
	for name, text := range map[string]string{
		"snapshot":      string(snapJSON),
		"release log":   string(logData),
		"upload error":  uploadErr.Error(),
		"preview error": previewErr.Error(),
		"status":        ed.Status,
		"row error":     miniProgramItem(t, ed).Err,
	} {
		for _, leak := range append([]string{key, "BEGIN RSA PRIVATE KEY", "private." + testWeChatAppID + ".key", ".cache/minigame"}, keyBody...) {
			if strings.Contains(text, leak) {
				t.Errorf("%s leaks %q:\n%s", name, leak, text)
			}
		}
	}

	// The same default uploader previews through nsgo publish -preview and reads the QR image back.
	t.Setenv("FAKE_MINI_FAIL", "")
	if err := ed.PreviewMiniProgram(editor.PublishDestWeChat); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitMiniProgramTask(); err != nil {
		t.Fatal(err)
	}
	st := ed.MiniProgramStatus(editor.PublishDestWeChat)
	if st.QRVersion == 0 || st.KeyRejected {
		t.Fatalf("status after a default-uploader preview = %+v", st)
	}
}
