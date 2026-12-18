package modding_test

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const editorManifest = `manifestVersion: 2
id: dev.example.tidy
name: Tidy
version: 1.0.0
target: editor
entry: plugin.ts
capabilities: [editor.command, scene.edit]
`

func TestManifestTargetRoundTrips(t *testing.T) {
	m, err := modding.ParseManifest([]byte(editorManifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.Target != modding.TargetEditor || m.Target.Effective() != modding.TargetEditor {
		t.Fatalf("Target = %q", m.Target)
	}
	out, err := modding.EncodeManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	want := modding.SchemaComment(modding.ManifestVersion) + "\n" + editorManifest
	if string(out) != want {
		t.Fatalf("EncodeManifest =\n%s\nwant\n%s", out, want)
	}

	// An omitted target is a game mod and stays omitted; an explicit game target is kept.
	for _, target := range []string{"", "target: game\n"} {
		src := "manifestVersion: 2\nid: dev.example.mod\nname: Mod\nversion: 1.0.0\n" + target + "entry: mod.ts\n"
		m, err := modding.ParseManifest([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if m.Target.Effective() != modding.TargetGame {
			t.Fatalf("Effective target of %q = %q, want game", target, m.Target.Effective())
		}
		out, err := modding.EncodeManifest(m)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimPrefix(string(out), modding.SchemaComment(modding.ManifestVersion)+"\n"); got != src {
			t.Fatalf("round trip of target %q =\n%s\nwant\n%s", target, got, src)
		}
	}
}

func TestManifestTargetRefusals(t *testing.T) {
	for name, tc := range map[string]struct{ src, want string }{
		"version 1": {
			src:  "manifestVersion: 1\nid: a\nname: A\nversion: 1.0.0\ntarget: editor\nentry: a.ts\n",
			want: "target requires manifestVersion 2",
		},
		"unknown target": {
			src:  "manifestVersion: 2\nid: a\nname: A\nversion: 1.0.0\ntarget: server\nentry: a.ts\n",
			want: `unknown target "server"`,
		},
		"editor without entry": {
			src:  "manifestVersion: 2\nid: a\nname: A\nversion: 1.0.0\ntarget: editor\ncontributes:\n  assets: assets\n",
			want: "targets the editor without an entry",
		},
		"editor contributing content": {
			src:  "manifestVersion: 2\nid: a\nname: A\nversion: 1.0.0\ntarget: editor\nentry: a.ts\ncontributes:\n  assets: assets\n",
			want: "targets the editor and contributes content",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := modding.ParseManifest([]byte(tc.src))
			if !errors.Is(err, modding.ErrInvalidManifest) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseManifest = %v, want ErrInvalidManifest mentioning %q", err, tc.want)
			}
		})
	}
	if _, err := modding.EncodeManifest(modding.ModManifest{ID: "a", Name: "A", Version: "1.0.0", Entry: "a.ts", Target: "nope"}); !errors.Is(err, modding.ErrInvalidManifest) {
		t.Fatalf("EncodeManifest of an unknown target = %v, want ErrInvalidManifest", err)
	}
}

func TestManagerLoadsOnlyItsTarget(t *testing.T) {
	fsys := fstest.MapFS{
		"tidy/mod.yaml":  {Data: []byte(editorManifest)},
		"tidy/plugin.ts": {Data: []byte("")},
		"game/mod.yaml":  {Data: []byte("manifestVersion: 2\nid: dev.example.game\nname: Game\nversion: 1.0.0\nentry: mod.ts\n")},
		"game/mod.ts":    {Data: []byte("")},
	}
	for _, tc := range []struct {
		target        modding.Target
		loaded, other string
	}{
		{"", "dev.example.game", "dev.example.tidy"},
		{modding.TargetGame, "dev.example.game", "dev.example.tidy"},
		{modding.TargetEditor, "dev.example.tidy", "dev.example.game"},
	} {
		var mgr *modding.Manager
		var discoverErr error
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = modding.NewManager(cx, modding.ManagerOptions{Target: tc.target})
			_, discoverErr = mgr.DiscoverFS(fsys)
			return core.View{}
		})
		if !errors.Is(discoverErr, modding.ErrWrongTarget) {
			t.Fatalf("target %q: DiscoverFS = %v, want ErrWrongTarget", tc.target, discoverErr)
		}
		if info, ok := mgr.Info(tc.loaded); !ok || info.Error != nil {
			t.Fatalf("target %q: %s = %+v, want discovered", tc.target, tc.loaded, info)
		}
		var found bool
		for _, info := range mgr.List() {
			if info.Manifest.ID == tc.other {
				found = true
				if info.State != modding.StateFailed || !errors.Is(info.Error, modding.ErrWrongTarget) {
					t.Fatalf("target %q: %s = %+v, want failed with ErrWrongTarget", tc.target, tc.other, info)
				}
			}
		}
		if !found {
			t.Fatalf("target %q: %s is not listed", tc.target, tc.other)
		}
	}
}

func TestManagerRunIsolatesAFaultingMod(t *testing.T) {
	fsys := fstest.MapFS{
		"a/mod.yaml": {Data: []byte("manifestVersion: 1\nid: dev.example.a\nname: A\nversion: 1.0.0\nentry: mod.ts\n")},
		"a/mod.ts":   {Data: []byte("")},
	}
	var mgr *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, modding.ManagerOptions{})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatal(err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})
	app.Post(func() {
		if err := mgr.Run("missing", func() {}); !errors.Is(err, modding.ErrNotFound) {
			t.Errorf("Run(missing) = %v, want ErrNotFound", err)
		}
		ran := false
		if err := mgr.Run("dev.example.a", func() { ran = true }); err != nil || !ran {
			t.Errorf("Run = %v, ran %v", err, ran)
		}
		err := mgr.Run("dev.example.a", func() { panic(errors.New("thrown")) })
		if err == nil || !strings.Contains(err.Error(), "thrown") {
			t.Errorf("Run of a panicking callback = %v, want the fault", err)
		}
		if info, _ := mgr.Info("dev.example.a"); info.State != modding.StateFailed {
			t.Errorf("state after a fault = %s, want failed", info.State)
		}
		if err := mgr.Run("dev.example.a", func() { t.Error("ran a failed mod's callback") }); !errors.Is(err, modding.ErrModFailed) {
			t.Errorf("Run on a failed mod = %v, want ErrModFailed", err)
		}
	})
	app.Settle()
}

func TestProvideModMakesTheModTheCallerOfWhatRendersUnderTheScope(t *testing.T) {
	fsys := fstest.MapFS{
		"a/mod.yaml": {Data: []byte("manifestVersion: 1\nid: dev.example.a\nname: A\nversion: 1.0.0\nentry: mod.ts\n")},
		"a/mod.ts":   {Data: []byte("")},
	}
	var (
		mgr        *modding.Manager
		provideErr error
		missingErr error
		caller     string
		callerErr  error
	)
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, modding.ManagerOptions{})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatal(err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatal(err)
		}
		return core.Dynamic(func(cx *core.Scope) core.Node {
			if _, err := modding.Caller(cx); err == nil {
				t.Error("Caller found a mod before ProvideMod")
			}
			missingErr = mgr.ProvideMod(cx, "missing")
			provideErr = mgr.ProvideMod(cx, "dev.example.a")
			return core.Dynamic(func(cx *core.Scope) core.Node {
				api, err := modding.Caller(cx)
				callerErr = err
				if api != nil {
					caller = api.Manifest().ID
				}
				return core.View{}
			})
		})
	}).Settle()
	if !errors.Is(missingErr, modding.ErrNotFound) {
		t.Errorf("ProvideMod(missing) = %v, want ErrNotFound", missingErr)
	}
	if provideErr != nil {
		t.Fatalf("ProvideMod = %v", provideErr)
	}
	if callerErr != nil || caller != "dev.example.a" {
		t.Fatalf("Caller under the scope = %q, %v; want dev.example.a", caller, callerErr)
	}
}
