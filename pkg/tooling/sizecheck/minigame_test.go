package sizecheck

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
)

func writeMiniGameFile(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckMiniGameDirWeChatAndDouyinCaps(t *testing.T) {
	// WeChat layout ("subpackages" lowercase) passing within default 4 MiB main / 30 MiB total.
	wcDir := t.TempDir()
	writeMiniGameFile(t, wcDir, "game.json", []byte(`{"subpackages":[{"name":"nsgo-app","root":"nsgo-app/"},{"name":"chapter1","root":"subpackages/chapter1/"}]}`))
	writeMiniGameFile(t, wcDir, "game.js", bytes.Repeat([]byte("a"), 2048))
	writeMiniGameFile(t, wcDir, "nsgo-app/app.wasm.br", bytes.Repeat([]byte("b"), 2*1024*1024))
	writeMiniGameFile(t, wcDir, "subpackages/chapter1/level.bin", bytes.Repeat([]byte("c"), 512*1024))

	rep, err := CheckMiniGameDir(wcDir, DefaultWeChatMiniGameBudget())
	if err != nil {
		t.Fatalf("CheckMiniGameDir(wechat pass): %v", err)
	}
	if !rep.Passed || len(rep.Subpackages) != 2 || rep.MainBytes > MiniGameMainPackageLimit {
		t.Fatalf("unexpected wechat pass report: %+v", rep)
	}
	md := FormatMiniGameReport(rep)
	if !strings.Contains(md, "## Mini-Game (wechat) Size Budget — PASS") || !strings.Contains(md, "Subpackage `nsgo-app`") {
		t.Fatalf("unexpected wechat markdown:\n%s", md)
	}

	// Main package > 4 MiB fails with *MiniGameBudgetExceededError and lists the heavy file.
	writeMiniGameFile(t, wcDir, "heavy.wasm.br", bytes.Repeat([]byte("z"), int(MiniGameMainPackageLimit)+1024))
	failRep, err := CheckMiniGameDir(wcDir, DefaultWeChatMiniGameBudget())
	var exceeded *MiniGameBudgetExceededError
	if !errors.As(err, &exceeded) {
		t.Fatalf("expected *MiniGameBudgetExceededError, got %v", err)
	}
	if failRep.Passed || len(failRep.Violations) == 0 || !strings.Contains(failRep.Violations[0], "mini-game main package") {
		t.Fatalf("unexpected main-package violation: %+v", failRep)
	}
	if len(failRep.LargestMainFiles) == 0 || failRep.LargestMainFiles[0].Path != "heavy.wasm.br" {
		t.Fatalf("expected heavy.wasm.br as largest main file, got %+v", failRep.LargestMainFiles)
	}

	// Douyin layout ("subPackages" camelCase) fails when a subpackage exceeds MaxSubpackageBytes or total exceeds MaxTotalBytes.
	dyDir := t.TempDir()
	writeMiniGameFile(t, dyDir, "game.json", []byte(`{"subPackages":[{"name":"nsgo-app","root":"nsgo-app"}]}`))
	writeMiniGameFile(t, dyDir, "game.js", []byte("console.log('hi')"))
	writeMiniGameFile(t, dyDir, "nsgo-app/app.wasm.br", bytes.Repeat([]byte("d"), 5000))

	tightDouyin := DefaultDouyinMiniGameBudget()
	tightDouyin.MaxSubpackageBytes = 4096
	tightDouyin.MaxTotalBytes = 4500
	dyRep, err := CheckMiniGameDir(dyDir, tightDouyin)
	if !errors.As(err, &exceeded) {
		t.Fatalf("expected *MiniGameBudgetExceededError for douyin, got %v", err)
	}
	if dyRep.Passed || len(dyRep.Violations) != 2 {
		t.Fatalf("expected 2 violations (subpackage + total), got %+v", dyRep.Violations)
	}
	joined := strings.Join(dyRep.Violations, "\n")
	if !strings.Contains(joined, `mini-game subpackage "nsgo-app"`) || !strings.Contains(joined, "mini-game total size") {
		t.Fatalf("unexpected douyin violations:\n%s", joined)
	}

	// LoadMiniGameBudget loads JSON cleanly.
	budgetFile := filepath.Join(t.TempDir(), "mg-budget.json")
	if err := os.WriteFile(budgetFile, []byte(`{"platform":"wechat","max_main_bytes":4194304,"max_total_bytes":31457280}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadMiniGameBudget(budgetFile)
	if err != nil || loaded.MaxMainBytes != MiniGameMainPackageLimit || loaded.Platform != "wechat" {
		t.Fatalf("LoadMiniGameBudget = %+v, %v", loaded, err)
	}
}

func TestInspectMiniGameDirEdgeCases(t *testing.T) {
	// Nested subpackages use longest-prefix match without double counting.
	t.Run("nested subpackages and normalized roots", func(t *testing.T) {
		dir := t.TempDir()
		writeMiniGameFile(t, dir, "game.json", []byte(`{
			"subpackages": [
				{"name": "parent", "root": "././sub"},
				{"name": "child", "root": "sub\\nested"},
				{"name": "badDot", "root": "."},
				{"name": "badRel", "root": "../escape"},
				{"name": "badEmpty", "root": "/"}
			]
		}`))
		writeMiniGameFile(t, dir, "game.js", bytes.Repeat([]byte("m"), 100))
		writeMiniGameFile(t, dir, "sub/a.bin", bytes.Repeat([]byte("p"), 200))
		writeMiniGameFile(t, dir, "sub/nested/b.bin", bytes.Repeat([]byte("c"), 300))

		rep, err := InspectMiniGameDir(dir)
		if err != nil {
			t.Fatalf("InspectMiniGameDir: %v", err)
		}
		if len(rep.Subpackages) != 2 {
			t.Fatalf("Subpackages = %+v, want exactly 2 (parent and child)", rep.Subpackages)
		}
		byName := map[string]MiniGameSubpackageSize{}
		for _, s := range rep.Subpackages {
			byName[s.Name] = s
		}
		if byName["parent"].Root != "sub/" || byName["parent"].Bytes != 200 {
			t.Errorf("parent subpackage = %+v, want root=sub/ bytes=200", byName["parent"])
		}
		if byName["child"].Root != "sub/nested/" || byName["child"].Bytes != 300 {
			t.Errorf("child subpackage = %+v, want root=sub/nested/ bytes=300", byName["child"])
		}
		// Total must equal main + sum(subpackages), proving no double counting.
		if rep.TotalBytes != rep.MainBytes+200+300 {
			t.Errorf("TotalBytes=%d != MainBytes(%d)+500", rep.TotalBytes, rep.MainBytes)
		}
	})

	// Missing game.json is allowed; all files count toward main package.
	t.Run("missing game.json allowed", func(t *testing.T) {
		dir := t.TempDir()
		writeMiniGameFile(t, dir, "game.js", bytes.Repeat([]byte("a"), 512))
		rep, err := InspectMiniGameDir(dir)
		if err != nil {
			t.Fatalf("InspectMiniGameDir(no manifest): %v", err)
		}
		if rep.MainBytes != 512 || rep.TotalBytes != 512 || len(rep.Subpackages) != 0 {
			t.Fatalf("unexpected report without game.json: %+v", rep)
		}
	})

	// Malformed game.json fails with a *loaderr.Error naming game.json and the line.
	t.Run("malformed game.json fails", func(t *testing.T) {
		dir := t.TempDir()
		manifest := filepath.Join(dir, "game.json")
		writeMiniGameFile(t, dir, "game.json", []byte("{\n  \"subpackages\": [broken]\n}\n"))
		_, err := InspectMiniGameDir(dir)
		loaderrtest.Expect(t, err, manifest, 2)
	})

	// Missing path and non-directory path fail cleanly.
	t.Run("missing and non-directory paths", func(t *testing.T) {
		if _, err := InspectMiniGameDir(filepath.Join(t.TempDir(), "missing")); err == nil {
			t.Error("expected error for missing directory")
		}
		file := filepath.Join(t.TempDir(), "notadir.txt")
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectMiniGameDir(file); err == nil {
			t.Error("expected error for non-directory path")
		}
	})

	// Symlinks are skipped cleanly without double counting or crashing.
	t.Run("symlinks skipped", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation requires elevated privileges on Windows")
		}
		dir := t.TempDir()
		writeMiniGameFile(t, dir, "game.js", bytes.Repeat([]byte("x"), 256))
		if err := os.Symlink(filepath.Join(dir, "game.js"), filepath.Join(dir, "link.js")); err != nil {
			t.Fatal(err)
		}
		rep, err := InspectMiniGameDir(dir)
		if err != nil {
			t.Fatalf("InspectMiniGameDir(symlink): %v", err)
		}
		if rep.MainBytes != 256 || rep.MainFileCount != 1 {
			t.Fatalf("expected symlink skipped (256 B, 1 file), got %+v", rep)
		}
	})

	// Zero and negative budget limits are treated as unbounded.
	t.Run("zero and negative limits unbounded", func(t *testing.T) {
		rep := EvaluateMiniGameBudget(MiniGameReport{
			MainBytes:   10 * bytesPerMiB,
			TotalBytes:  50 * bytesPerMiB,
			Subpackages: []MiniGameSubpackageSize{{Name: "sub", Root: "sub/", Bytes: 40 * bytesPerMiB}},
		}, MiniGameBudget{
			MaxMainBytes:       0,
			MaxSubpackageBytes: -1,
			MaxTotalBytes:      0,
		})
		if !rep.Passed || len(rep.Violations) != 0 {
			t.Fatalf("expected pass with zero/negative limits, got %+v", rep)
		}
	})
}
