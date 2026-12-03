package editor_test

import (
	"context"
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

const (
	testWeChatAppID = "wxd678efh567hg6787"
	testDouyinAppID = "tt07e3715e98c9aac0"
)

func TestValidateMiniProgramPreflight(t *testing.T) {
	base := editor.MiniProgramPreflight{Provider: "wechat", AppID: testWeChatAppID, Version: "1.2.3", UploadKey: "0123456789abcdef", RemoteIP: "192.168.1.4", IPAllowlist: []string{"192.168.1.0/24"}}
	if err := editor.ValidateMiniProgramPreflight(base); err != nil {
		t.Fatal(err)
	}
	base.RemoteIP = "10.0.0.2"
	if err := editor.ValidateMiniProgramPreflight(base); err == nil {
		t.Fatal("out-of-range source IP accepted")
	}
	base.UploadKey = "short"
	if err := editor.ValidateMiniProgramPreflight(base); err == nil {
		t.Fatal("short upload key accepted")
	}
	valid := editor.MiniProgramPreflight{Provider: "douyin", AppID: testDouyinAppID, Version: "1.2.3", UploadKey: "0123456789abcdef"}
	if err := editor.ValidateMiniProgramPreflight(valid); err != nil {
		t.Fatalf("preflight without an allowlist: %v", err)
	}
	for name, mutate := range map[string]func(*editor.MiniProgramPreflight){
		"unknown provider":           func(p *editor.MiniProgramPreflight) { p.Provider = "alipay" },
		"empty app id":               func(p *editor.MiniProgramPreflight) { p.AppID = "" },
		"keychain label as app id":   func(p *editor.MiniProgramPreflight) { p.AppID = "stored in system keychain" },
		"wechat app id for douyin":   func(p *editor.MiniProgramPreflight) { p.AppID = testWeChatAppID },
		"empty version":              func(p *editor.MiniProgramPreflight) { p.Version = "" },
		"version flag":               func(p *editor.MiniProgramPreflight) { p.Version = "-1" },
		"two-part version":           func(p *editor.MiniProgramPreflight) { p.Version = "1.2" },
		"four-part version":          func(p *editor.MiniProgramPreflight) { p.Version = "1.2.3.4" },
		"prerelease version":         func(p *editor.MiniProgramPreflight) { p.Version = "1.2.3-beta" },
		"v-prefixed version":         func(p *editor.MiniProgramPreflight) { p.Version = "v1.2.3" },
		"empty version part":         func(p *editor.MiniProgramPreflight) { p.Version = "1..3" },
		"unparsable source IP":       func(p *editor.MiniProgramPreflight) { p.RemoteIP = "not-an-ip"; p.IPAllowlist = []string{"10.0.0.0/8"} },
		"app id with a path element": func(p *editor.MiniProgramPreflight) { p.AppID = "tt07e3715e/98c9aac0" },
	} {
		p := valid
		mutate(&p)
		if err := editor.ValidateMiniProgramPreflight(p); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// TestMiniProgramPresetDefaultsToItsDestination: opening Review uploads from the Build and Release screen, with no destination chosen through the API, points a miniprogram preset at the WeChat or Douyin destination its targets name (WeChat when it lists none, since NSGo then builds every mini program, WeChat first), shows that row with nsgo.yaml's AppID and its preview switch, and keeps a web preset on itch.io.
func TestMiniProgramPresetDefaultsToItsDestination(t *testing.T) {
	for _, tc := range []struct {
		name    string
		targets string
		dest    editor.PublishDestination
		appID   string
	}{
		{"wechat target", "\n      targets: [miniprogram_wechat]", editor.PublishDestWeChat, testWeChatAppID},
		{"douyin target", "\n      targets: [miniprogram_douyin]", editor.PublishDestDouyin, testDouyinAppID},
		{"douyin listed before qq", "\n      targets: [miniprogram_qq, miniprogram_douyin]", editor.PublishDestDouyin, testDouyinAppID},
		{"no targets", "", editor.PublishDestWeChat, testWeChatAppID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeBuildReleaseProject(t, "export:\n  presets:\n    - platform: web\n    - platform: miniprogram"+tc.targets+"\n")
			nsgoYAML := "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminiprogram:\n  appid:\n    wechat: " + testWeChatAppID + "\n    douyin: " + testDouyinAppID + "\n"
			if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte(nsgoYAML), 0o644); err != nil {
				t.Fatal(err)
			}
			ed, err := editor.New(nil, testResolver())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ed.Close() })
			ed.Keychain = keychain.NewMemory()
			if err := ed.OpenProject(dir); err != nil {
				t.Fatal(err)
			}
			if err := ed.OpenBuildReleaseScreen(); err != nil {
				t.Fatal(err)
			}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return editor.EditorView(cx, ed)
			}, nsgotest.Size(1440, 900))
			app.Press("id:build-release-review-uploads")
			app.Settle()
			if !app.Exists("id:build-review-uploads-dialog") {
				t.Fatal("Review uploads did not open")
			}

			it := miniProgramItem(t, ed)
			if it.Destination != tc.dest || it.DestinationLabel != tc.dest.DisplayName() || it.AppID != tc.appID || !it.Included {
				t.Fatalf("miniprogram item = %+v, want destination %q with AppID %q, included", it, tc.dest, tc.appID)
			}
			for _, sel := range []string{
				"id:build-review-uploads-list >> text:" + tc.dest.DisplayName(),
				"id:build-review-uploads-list >> text:AppID " + tc.appID,
				"id:build-upload-preview-miniprogram",
			} {
				if !app.Exists(sel) {
					t.Errorf("Review uploads has no %s", sel)
				}
			}
			if app.Exists("id:build-upload-appid-missing-miniprogram") {
				t.Error("Review uploads says the AppID is missing although nsgo.yaml sets it")
			}
			for _, web := range ed.BuildReleaseSnapshot().UploadReview.Items {
				if web.Platform == "web" && web.Destination != editor.PublishDestItchIO {
					t.Errorf("web item destination = %q, want itch.io", web.Destination)
				}
			}
		})
	}
}

func TestValidateMiniProgramAppID(t *testing.T) {
	for _, tc := range []struct {
		provider, appID string
		ok              bool
	}{
		{"wechat", testWeChatAppID, true},
		{"douyin", testDouyinAppID, true},
		{"wechat", "", false},
		{"wechat", "wx", false},
		{"wechat", "touristappid", false},
		{"wechat", "wx-demo", false},
		{"wechat", " " + testWeChatAppID, false},
		{"wechat", "wx" + strings.Repeat("a", 31), false},
		{"douyin", testWeChatAppID, false},
		{"alipay", "2021000000000000", false},
	} {
		err := editor.ValidateMiniProgramAppID(tc.provider, tc.appID)
		if (err == nil) != tc.ok {
			t.Errorf("ValidateMiniProgramAppID(%q, %q) = %v, want ok=%v", tc.provider, tc.appID, err, tc.ok)
		}
	}
	if err := editor.ValidateMiniProgramAppID("douyin", ""); err == nil || !strings.Contains(err.Error(), "miniprogram.appid.douyin in nsgo.yaml") {
		t.Fatalf("missing AppID error should name the nsgo.yaml key: %v", err)
	}
}

// openMiniProgramReleaseEditor opens dir with a mini program preset in Review uploads, pointed at dest, and returns the editor.
func openMiniProgramReleaseEditor(t *testing.T, dir string, kc keychain.Store, dest editor.PublishDestination) *editor.Editor {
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
	if err := ed.SetReleaseUploadDestination("miniprogram", dest); err != nil {
		t.Fatal(err)
	}
	return ed
}

func miniProgramItem(t *testing.T, ed *editor.Editor) editor.ReleaseUploadItem {
	t.Helper()
	for _, it := range ed.BuildReleaseSnapshot().UploadReview.Items {
		if it.Platform == "miniprogram" {
			return it
		}
	}
	t.Fatalf("no miniprogram item in Review uploads: %+v", ed.BuildReleaseSnapshot().UploadReview.Items)
	return editor.ReleaseUploadItem{}
}

// TestMiniProgramAppIDComesFromNSGoYAMLNotTheKeychainLabel: the AppID an upload is checked and sent with is nsgo.yaml's miniprogram.appid, so a credential saved without an account (whose keychain label falls back to "stored in system keychain") still uploads, and a new editor session (a restart) still has it.
func TestMiniProgramAppIDComesFromNSGoYAMLNotTheKeychainLabel(t *testing.T) {
	dir := writeBuildReleaseProject(t, `export:
  presets:
    - platform: miniprogram
      targets: [miniprogram_wechat]
`)
	nsgoYAML := "name: Demo\nid: dev.example.demo\nversion: 1.0.0\nminiprogram:\n  appid:\n    wechat: " + testWeChatAppID + " # from the WeChat console\n"
	if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte(nsgoYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	kc := keychain.NewMemory()
	ed := openMiniProgramReleaseEditor(t, dir, kc, editor.PublishDestWeChat)
	if got := miniProgramItem(t, ed).AppID; got != testWeChatAppID {
		t.Fatalf("item AppID = %q, want nsgo.yaml's %q", got, testWeChatAppID)
	}
	const uploadKey = "wechat-upload-key-0123456789"
	if err := ed.StorePublishCredential(editor.PublishDestWeChat, "", uploadKey); err != nil {
		t.Fatal(err)
	}
	if got := miniProgramItem(t, ed).CredentialAccount; got != "stored in system keychain" {
		t.Fatalf("CredentialAccount = %q, want the keychain fallback label", got)
	}

	var (
		mu   sync.Mutex
		reqs []editor.ReleaseUploadRequest
	)
	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(_ context.Context, req editor.ReleaseUploadRequest, _ func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()
		return editor.ReleaseUploadResult{Destination: req.Destination, Platform: req.Platform, Version: req.Version}, nil
	})
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseUpload(); err != nil {
		t.Fatalf("upload with nsgo.yaml's AppID failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	// The upload is preceded by nsgo publish miniprogram -check with the same AppID and key.
	if len(reqs) != 2 || !reqs[0].Check || reqs[1].Check {
		t.Fatalf("uploader requests = %+v, want a check and then the upload", reqs)
	}
	for _, req := range reqs {
		if req.AppID != testWeChatAppID || req.Credential.Secret != uploadKey {
			t.Fatalf("uploader request = %+v, want AppID %q and the keychain key", req, testWeChatAppID)
		}
	}

	// A new session reads the same AppID from nsgo.yaml and the key from the keychain.
	restarted := openMiniProgramReleaseEditor(t, dir, kc, editor.PublishDestWeChat)
	if it := miniProgramItem(t, restarted); it.AppID != testWeChatAppID || !it.HasCredential {
		t.Fatalf("after restart item = %+v, want AppID %q and a stored key", it, testWeChatAppID)
	}
}

// TestMiniProgramAppIDSavedToNSGoYAMLKeyToKeychain: the account typed with a mini program key is its AppID, validated and written to nsgo.yaml (comments kept) while the key goes only to the keychain; an invalid AppID saves nothing; without an AppID the upload fails preflight naming the nsgo.yaml key.
func TestMiniProgramAppIDSavedToNSGoYAMLKeyToKeychain(t *testing.T) {
	dir := writeBuildReleaseProject(t, `export:
  presets:
    - platform: miniprogram
      targets: [miniprogram_douyin]
`)
	nsgoPath := filepath.Join(dir, project.NSGoFileName)
	if err := os.WriteFile(nsgoPath, []byte("# kept comment\nname: Demo\nid: dev.example.demo\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kc := keychain.NewMemory()
	ed := openMiniProgramReleaseEditor(t, dir, kc, editor.PublishDestDouyin)
	if got := miniProgramItem(t, ed).AppID; got != "" {
		t.Fatalf("item AppID = %q before nsgo.yaml sets one", got)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()
	if !app.Exists("id:build-upload-appid-missing-miniprogram") {
		t.Fatal("Review uploads should say the AppID is missing from nsgo.yaml")
	}
	if !app.Exists("id:build-upload-preview-miniprogram") {
		t.Fatal("Review uploads should offer a phone preview")
	}

	const uploadKey = "douyin-upload-key-0123456789"
	if err := ed.StorePublishCredential(editor.PublishDestDouyin, "stored in system keychain", uploadKey); err == nil {
		t.Fatal("an invalid AppID was accepted")
	}
	if ed.HasPublishCredential(editor.PublishDestDouyin) {
		t.Fatal("the key was saved although the AppID was refused")
	}

	ed.ReleaseUploader = editor.ReleaseUploaderFunc(func(context.Context, editor.ReleaseUploadRequest, func(editor.ReleaseUploadProgress)) (editor.ReleaseUploadResult, error) {
		t.Error("uploader ran without an AppID")
		return editor.ReleaseUploadResult{}, nil
	})
	if err := ed.StorePublishCredential(editor.PublishDestDouyin, "", uploadKey); err != nil {
		t.Fatal(err)
	}
	if err := ed.ConfirmReleaseUploads(ed.BuildReleaseSnapshot().UploadReview.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := ed.WaitReleaseUpload(); err == nil || !strings.Contains(err.Error(), "miniprogram.appid.douyin in nsgo.yaml") {
		t.Fatalf("upload without an AppID = %v, want a preflight error naming nsgo.yaml", err)
	}

	ed.CloseReviewUploads()
	if err := ed.ReviewReleaseUploads(); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetReleaseUploadDestination("miniprogram", editor.PublishDestDouyin); err != nil {
		t.Fatal(err)
	}
	if err := ed.StorePublishCredential(editor.PublishDestDouyin, " "+testDouyinAppID+" ", uploadKey); err != nil {
		t.Fatal(err)
	}
	if got := miniProgramItem(t, ed).AppID; got != testDouyinAppID {
		t.Fatalf("item AppID = %q after saving, want %q", got, testDouyinAppID)
	}
	data, err := os.ReadFile(nsgoPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "# kept comment") || !strings.Contains(text, "douyin: "+testDouyinAppID) {
		t.Fatalf("nsgo.yaml after saving the AppID:\n%s", text)
	}
	if strings.Contains(text, uploadKey) {
		t.Fatal("the upload key was written to nsgo.yaml")
	}
	if secret, err := kc.Get(editor.PublishKeychainService, "dev.example.demo:"+string(editor.PublishDestDouyin)); err != nil || secret != uploadKey {
		t.Fatalf("keychain key = %q, %v", secret, err)
	}
	if err := ed.SetMiniProgramAppID(editor.PublishDestItchIO, testDouyinAppID); err == nil {
		t.Fatal("SetMiniProgramAppID accepted a non mini program destination")
	}
}
