package launcher

import (
	"path/filepath"
	"testing"
	"time"
)

func newProfileTestLauncher(t *testing.T, cfgPath string, ident *LocalIdentity) *Launcher {
	t.Helper()
	hooks := Hooks{
		Now:        func() time.Time { return time.Date(2026, 12, 8, 19, 30, 0, 0, time.UTC) },
		RevealPath: func(string) error { return nil },
		OpenURL:    func(string) error { return nil },
	}
	// A nil identity means none is detectable; New would otherwise fall back to the machine's real git config.
	detected := LocalIdentity{}
	if ident != nil {
		detected = *ident
	}
	hooks.DetectIdentity = func() LocalIdentity { return detected }
	return New(Options{ConfigPath: cfgPath, Hooks: hooks})
}

func TestDefaultConfigHasNoProfile(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.ProfileName != "" || cfg.ProfileEmail != "" {
		t.Fatalf("DefaultConfig profile = %q <%s>, want empty", cfg.ProfileName, cfg.ProfileEmail)
	}
}

func TestProfileWithoutIdentityStaysEmpty(t *testing.T) {
	l := newProfileTestLauncher(t, filepath.Join(t.TempDir(), "launcher.yaml"), nil)
	cfg := l.Config()
	if cfg.ProfileName != "" || cfg.ProfileEmail != "" {
		t.Fatalf("profile = %q <%s>, want empty", cfg.ProfileName, cfg.ProfileEmail)
	}
	if got := l.profileDisplayName(cfg.ProfileName); got != "未设置名称" {
		t.Errorf("display name = %q, want the neutral label", got)
	}
	if got := profileInitial(cfg.ProfileName); got != "" {
		t.Errorf("avatar initial = %q, want none", got)
	}
}

func TestProfileFilledFromDetectedIdentity(t *testing.T) {
	ident := &LocalIdentity{Name: "Mika Tanaka", Email: "mika@example.com"}
	l := newProfileTestLauncher(t, filepath.Join(t.TempDir(), "launcher.yaml"), ident)
	cfg := l.Config()
	if cfg.ProfileName != ident.Name || cfg.ProfileEmail != ident.Email {
		t.Fatalf("profile = %q <%s>, want %q <%s>", cfg.ProfileName, cfg.ProfileEmail, ident.Name, ident.Email)
	}
	if got := profileInitial(cfg.ProfileName); got != "M" {
		t.Errorf("avatar initial = %q, want M", got)
	}
}

func TestLegacyDefaultProfileIsForgotten(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ident     *LocalIdentity
		wantName  string
		wantEmail string
	}{
		{"no identity", nil, "", ""},
		{"detected identity", &LocalIdentity{Name: "Mika Tanaka", Email: "mika@example.com"}, "Mika Tanaka", "mika@example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "launcher.yaml")
			legacy := DefaultConfig()
			legacy.ProfileName = legacyDefaultProfileName
			legacy.ProfileEmail = legacyDefaultProfileEmail
			if err := SaveConfig(path, legacy); err != nil {
				t.Fatalf("SaveConfig: %v", err)
			}
			cfg := newProfileTestLauncher(t, path, tc.ident).Config()
			if cfg.ProfileName != tc.wantName || cfg.ProfileEmail != tc.wantEmail {
				t.Fatalf("profile = %q <%s>, want %q <%s>", cfg.ProfileName, cfg.ProfileEmail, tc.wantName, tc.wantEmail)
			}
		})
	}
}

func TestEditedProfileSurvivesIdentityDetection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.yaml")
	saved := DefaultConfig()
	saved.ProfileName = "Aoi"
	saved.ProfileEmail = "aoi@example.com"
	if err := SaveConfig(path, saved); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	cfg := newProfileTestLauncher(t, path, &LocalIdentity{Name: "Someone Else", Email: "else@example.com"}).Config()
	if cfg.ProfileName != "Aoi" || cfg.ProfileEmail != "aoi@example.com" {
		t.Fatalf("profile = %q <%s>, want the saved Aoi <aoi@example.com>", cfg.ProfileName, cfg.ProfileEmail)
	}
}

func TestSaveEmptyProfileNameClearsIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.yaml")
	l := newProfileTestLauncher(t, path, &LocalIdentity{Name: "Mika Tanaka"})
	l.StartEditProfile()
	l.SetProfileDraft("   ")
	l.SaveProfile()
	if got := l.Config().ProfileName; got != "" {
		t.Fatalf("ProfileName after saving an empty draft = %q, want empty", got)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.ProfileName != "" {
		t.Fatalf("saved ProfileName = %q, want empty", loaded.ProfileName)
	}
}
