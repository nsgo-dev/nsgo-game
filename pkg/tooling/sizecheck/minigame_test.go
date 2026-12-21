package sizecheck

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
