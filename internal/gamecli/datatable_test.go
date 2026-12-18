package gamecli

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/xuri/excelize/v2"
)

type cliEnemyRow struct {
	ID       string        `table:"id,key" schema:"required,minLength=1"`
	Name     string        `table:"name" schema:"required"`
	HP       int           `table:"hp" schema:"minimum=1"`
	Speed    float64       `table:"speed"`
	Boss     bool          `table:"boss"`
	Tags     []string      `table:"tags"`
	Cooldown time.Duration `table:"cooldown"`
}

func writeTestXLSX(t *testing.T, dir, filename string, sheets map[string][][]any, order []string) string {
	t.Helper()
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	for i, name := range order {
		if i == 0 {
			if err := f.SetSheetName("Sheet1", name); err != nil {
				t.Fatalf("SetSheetName: %v", err)
			}
		} else {
			if _, err := f.NewSheet(name); err != nil {
				t.Fatalf("NewSheet %q: %v", name, err)
			}
		}
		for r, row := range sheets[name] {
			for c, val := range row {
				cell, err := excelize.CoordinatesToCellName(c+1, r+1)
				if err != nil {
					t.Fatalf("CoordinatesToCellName: %v", err)
				}
				if err := f.SetCellValue(name, cell, val); err != nil {
					t.Fatalf("SetCellValue(%s!%s): %v", name, cell, err)
				}
			}
		}
	}

	path := filepath.Join(dir, filename)
	if err := f.SaveAs(path); err != nil {
		t.Fatalf("SaveAs: %v", err)
	}
	return path
}

func TestDataTableImportCSVHeaderRowCombinations(t *testing.T) {
	cases := []struct {
		name       string
		headerRows string
		csv        string
		wantYAML   string
	}{
		{
			name:       "default name only (inferred)",
			headerRows: "",
			csv: "id,name,hp,speed,boss,tags,cooldown\n" +
				"goblin,Cave Goblin,45,3.5,false,\"[melee, scout]\",500ms\n" +
				"dragon,Ancient Wyrm,1200,6.25,true,\"[flying, fire, boss]\",2s\n",
			wantYAML: "version: 1\n" +
				"rows:\n" +
				"  - id: goblin\n" +
				"    name: Cave Goblin\n" +
				"    hp: 45\n" +
				"    speed: 3.5\n" +
				"    boss: false\n" +
				"    tags: [melee, scout]\n" +
				"    cooldown: 500ms\n" +
				"  - id: dragon\n" +
				"    name: Ancient Wyrm\n" +
				"    hp: 1200\n" +
				"    speed: 6.25\n" +
				"    boss: true\n" +
				"    tags: [flying, fire, boss]\n" +
				"    cooldown: 2s\n",
		},
		{
			name:       "name and comment",
			headerRows: "name,comment",
			csv: "id,hp,speed\n" +
				"Unique ID,Hit points,Tiles per second\n" +
				"slime,20,-0.0\n",
			wantYAML: "version: 1\n" +
				"rows:\n" +
				"  - id: slime\n" +
				"    hp: 20\n" +
				"    speed: 0\n",
		},
		{
			name:       "name and type forces string on numeric text and typed lists",
			headerRows: "name,type",
			csv: "id,code,hp,tags,scores,cooldown\n" +
				"string,string,int,[]string,[]int,duration\n" +
				"goblin,007,45,\"melee, scout\",\"1, 2, 3\",500ms\n",
			wantYAML: "version: 1\n" +
				"rows:\n" +
				"  - id: goblin\n" +
				"    code: \"007\"\n" +
				"    hp: 45\n" +
				"    tags: [melee, scout]\n" +
				"    scores: [1, 2, 3]\n" +
				"    cooldown: 500ms\n",
		},
		{
			name:       "name and side skips none columns",
			headerRows: "name,side",
			csv: "id,hp,dps_calc,note,weight\n" +
				"both,both,none,client,server\n" +
				"goblin,45,=B3*2,Small green foe,1.5\n",
			wantYAML: "version: 1\n" +
				"rows:\n" +
				"  - id: goblin\n" +
				"    hp: 45\n" +
				"    note: Small green foe\n" +
				"    weight: 1.5\n",
		},
		{
			name:       "name comment type",
			headerRows: "name,comment,type",
			csv: "id,name,hp,boss,cooldown\n" +
				"Identifier,Display name,Starting HP,Is boss?,Attack delay\n" +
				"string,string,int,bool,duration\n" +
				"goblin,Cave Goblin,45,no,500ms\n",
			wantYAML: "version: 1\n" +
				"rows:\n" +
				"  - id: goblin\n" +
				"    name: Cave Goblin\n" +
				"    hp: 45\n" +
				"    boss: false\n" +
				"    cooldown: 500ms\n",
		},
		{
			name:       "four header rows name comment type side",
			headerRows: "name,comment,type,side",
			csv: "id,name,hp,scratch,weight,tags\n" +
				"Row key,Shown to player,Base HP,Designer scratchpad,Server drop weight,Tag list\n" +
				"string,string,int,string,float,[]string\n" +
				"both,client,both,-,server,both\n" +
				"orc,Orc Guard,80,rebalance later,2.5,\"melee, brute\"\n" +
				",,,,,\n", // blank trailing row skipped
			wantYAML: "version: 1\n" +
				"rows:\n" +
				"  - id: orc\n" +
				"    name: Orc Guard\n" +
				"    hp: 80\n" +
				"    weight: 2.5\n" +
				"    tags: [melee, brute]\n",
		},
		{
			name:       "reordered comment name type side",
			headerRows: "comment,name,type,side",
			csv: "Row key,Base HP,Notes\n" +
				"id,hp,notes\n" +
				"string,int,string\n" +
				"both,both,none\n" +
				"imp,15,ignore me\n",
			wantYAML: "version: 1\n" +
				"rows:\n" +
				"  - id: imp\n" +
				"    hp: 15\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			inCSV := filepath.Join(dir, "enemies.csv")
			outYAML := filepath.Join(dir, "data", "enemies.yaml")
			if err := os.WriteFile(inCSV, []byte(tc.csv), 0o644); err != nil {
				t.Fatal(err)
			}

			args := []string{"datatable", "import", inCSV, outYAML}
			if tc.headerRows != "" {
				args = append(args, "--header-rows", tc.headerRows)
			}

			a, stdout, stderr := newTestApp(t)
			if code := run(args, a); code != 0 {
				t.Fatalf("run(%q) exited %d\nstdout:\n%s\nstderr:\n%s", args, code, stdout, stderr)
			}
			first, err := os.ReadFile(outYAML)
			if err != nil {
				t.Fatal(err)
			}
			if string(first) != tc.wantYAML {
				t.Fatalf("YAML mismatch:\ngot:\n%s\nwant:\n%s", first, tc.wantYAML)
			}

			// Re-run produces byte-identical output and parses cleanly as a version 1 Document.
			a2, _, stderr2 := newTestApp(t)
			if code := run(args, a2); code != 0 {
				t.Fatalf("second run exited %d: %s", code, stderr2)
			}
			second, err := os.ReadFile(outYAML)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(first, second) {
				t.Fatalf("re-run was not byte-identical:\n--- first\n%s\n--- second\n%s", first, second)
			}
			doc, err := datatable.ParseDocument(outYAML, first)
			if err != nil {
				t.Fatalf("ParseDocument: %v", err)
			}
			if doc.Version() != datatable.FormatVersion {
				t.Fatalf("Version = %d, want %d", doc.Version(), datatable.FormatVersion)
			}
		})
	}
}

func TestDataTableImportXLSXFixture(t *testing.T) {
	dir := t.TempDir()
	wb := writeTestXLSX(t, dir, "balance.xlsx", map[string][][]any{
		"Items": {
			{"id", "price"},
			{"potion", 25},
		},
		"Enemies": {
			{"id", "name", "hp", "speed", "boss", "tags", "cooldown", "scratch"},
			{"Key", "Display name", "Hit points", "Move speed", "Boss flag", "Tags", "Attack delay", "Designer note"},
			{"string", "string", "int", "float", "bool", "[]string", "duration", "string"},
			{"both", "both", "both", "both", "both", "both", "both", "none"},
			{"goblin", "Cave Goblin", 45, 3.5, false, "melee, scout", "500ms", "tier 1"},
			{"dragon", "Ancient Wyrm", 1200, 6.25, true, "flying, fire, boss", "2s", "final"},
		},
	}, []string{"Items", "Enemies"})

	outYAML := filepath.Join(dir, "data", "enemies.yaml")
	args := []string{
		"datatable", "import", wb, outYAML,
		"--sheet", "Enemies",
		"--header-rows", "name,comment,type,side",
	}

	a, stdout, stderr := newTestApp(t)
	if code := run(args, a); code != 0 {
		t.Fatalf("xlsx import exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	first, err := os.ReadFile(outYAML)
	if err != nil {
		t.Fatal(err)
	}

	loaded, err := datatable.LoadYAML[cliEnemyRow](outYAML, first)
	if err != nil {
		t.Fatalf("LoadYAML imported xlsx output: %v\n%s", err, first)
	}
	want := []cliEnemyRow{
		{ID: "goblin", Name: "Cave Goblin", HP: 45, Speed: 3.5, Boss: false, Tags: []string{"melee", "scout"}, Cooldown: 500 * time.Millisecond},
		{ID: "dragon", Name: "Ancient Wyrm", HP: 1200, Speed: 6.25, Boss: true, Tags: []string{"flying", "fire", "boss"}, Cooldown: 2 * time.Second},
	}
	if !reflect.DeepEqual(loaded, want) {
		t.Fatalf("loaded = %+v, want %+v", loaded, want)
	}

	// Byte-identical re-run.
	a2, _, stderr2 := newTestApp(t)
	if code := run(args, a2); code != 0 {
		t.Fatalf("second xlsx import exited %d: %s", code, stderr2)
	}
	second, err := os.ReadFile(outYAML)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("re-run xlsx import was not byte-identical")
	}

	// Default sheet (omitting --sheet) reads the first sheet ("Items").
	itemsYAML := filepath.Join(dir, "data", "items.yaml")
	a3, _, stderr3 := newTestApp(t)
	if code := run([]string{"datatable", "import", wb, itemsYAML}, a3); code != 0 {
		t.Fatalf("default sheet import exited %d: %s", code, stderr3)
	}
	itemsData, err := os.ReadFile(itemsYAML)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(itemsData), "id: potion") || !strings.Contains(string(itemsData), "price: 25") {
		t.Fatalf("unexpected default sheet output:\n%s", itemsData)
	}

	// Missing sheet reports available sheets.
	a4, _, stderr4 := newTestApp(t)
	if code := run([]string{"datatable", "import", wb, itemsYAML, "--sheet", "Missing"}, a4); code != 1 {
		t.Fatalf("missing sheet exited %d, want 1", code)
	}
	if !strings.Contains(stderr4.String(), `no sheet "Missing"`) || !strings.Contains(stderr4.String(), "Enemies") {
		t.Fatalf("stderr = %q, want missing sheet error listing Enemies", stderr4.String())
	}
}

func TestDataTableImportTypedValidationAndRollback(t *testing.T) {
	dir := generateProject(t, map[string]string{
		"cmd/editor/main.go": "package main\n\nimport \"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd\"\n\nfunc main() { editorcmd.Main(editorcmd.Options{}) }\n",
	})
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[cliEnemyRow](reg, "data/enemies.yaml"); err != nil {
		t.Fatal(err)
	}

	outYAML := filepath.Join(dir, "data", "enemies.yaml")
	hookEditorCheck := func(a *app) *[]string {
		var gotArgs []string
		a.goRun = func(runDir string, args []string, stdout, stderr io.Writer) error {
			if runDir != dir {
				t.Errorf("goRun dir = %q, want %q", runDir, dir)
			}
			gotArgs = append([]string(nil), args...)
			// Strip `run ./cmd/editor` prefix and run editorcmd.Run in-process with the real registry.
			return editorcmd.Run(args[2:], editorcmd.Options{
				DataTables: reg,
				Stdout:     stdout,
			}, stderr, nil)
		}
		return &gotArgs
	}

	// 1. Valid CSV passes typed validation through the project editor's -check mode.
	validCSV := filepath.Join(t.TempDir(), "enemies.csv")
	if err := os.WriteFile(validCSV, []byte(
		"id,name,hp,speed,boss,tags,cooldown\n"+
			"string,string,int,float,bool,[]string,duration\n"+
			"goblin,Cave Goblin,45,3.5,false,\"melee, scout\",500ms\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	a, stdout, stderr := newTestApp(t)
	gotArgs := hookEditorCheck(a)
	if code := run([]string{"datatable", "import", validCSV, outYAML, "--header-rows", "name,type"}, a); code != 0 {
		t.Fatalf("valid typed import exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if len(*gotArgs) != 4 || (*gotArgs)[2] != "-check" || (*gotArgs)[3] != dir {
		t.Fatalf("goRun args = %q, want [run ./cmd/editor -check %s]", *gotArgs, dir)
	}
	goodBytes, err := os.ReadFile(outYAML)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Invalid CSV (hp violates schema:"minimum=1") fails typed validation and restores prior YAML bytes.
	badHPCSV := filepath.Join(t.TempDir(), "bad_hp.csv")
	if err := os.WriteFile(badHPCSV, []byte(
		"id,name,hp,speed,boss,tags,cooldown\n"+
			"string,string,int,float,bool,[]string,duration\n"+
			"goblin,Cave Goblin,0,3.5,false,\"melee, scout\",500ms\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	a2, _, stderr2 := newTestApp(t)
	hookEditorCheck(a2)
	if code := run([]string{"datatable", "import", badHPCSV, outYAML, "--header-rows", "name,type"}, a2); code != 1 {
		t.Fatalf("invalid hp import exited %d, want 1 (stderr: %s)", code, stderr2)
	}
	if !strings.Contains(stderr2.String(), "typed validation failed") {
		t.Fatalf("stderr = %q, want typed validation failure", stderr2.String())
	}
	afterRollback, err := os.ReadFile(outYAML)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterRollback, goodBytes) {
		t.Fatalf("failed typed import did not restore previous file bytes")
	}

	// 3. Invalid CSV for a brand-new output file fails and removes the newly created file.
	if err := os.Remove(outYAML); err != nil {
		t.Fatal(err)
	}
	unknownColCSV := filepath.Join(t.TempDir(), "unknown_col.csv")
	if err := os.WriteFile(unknownColCSV, []byte(
		"id,name,hit_points\n"+
			"goblin,Cave Goblin,45\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	a3, _, stderr3 := newTestApp(t)
	hookEditorCheck(a3)
	if code := run([]string{"datatable", "import", unknownColCSV, outYAML}, a3); code != 1 {
		t.Fatalf("unknown column import exited %d, want 1 (stderr: %s)", code, stderr3)
	}
	if _, err := os.Stat(outYAML); !os.IsNotExist(err) {
		t.Fatalf("failed import left newly created %s behind (err=%v)", outYAML, err)
	}
}

func TestDataTableImportValidationErrors(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "in.csv")
	outPath := filepath.Join(dir, "out.yaml")
	if err := os.WriteFile(csvPath, []byte("id,hp\ngoblin,45\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{
			name:     "missing subcommand",
			args:     []string{"datatable"},
			wantCode: 2,
			wantErr:  "expected subcommand import",
		},
		{
			name:     "unknown subcommand",
			args:     []string{"datatable", "export", csvPath, outPath},
			wantCode: 2,
			wantErr:  `unknown subcommand "export"`,
		},
		{
			name:     "missing name in header-rows",
			args:     []string{"datatable", "import", csvPath, outPath, "--header-rows", "comment,type"},
			wantCode: 2,
			wantErr:  `must include "name"`,
		},
		{
			name:     "unknown header-rows kind",
			args:     []string{"datatable", "import", csvPath, outPath, "--header-rows", "name,bogus"},
			wantCode: 2,
			wantErr:  `unknown header row kind "bogus"`,
		},
		{
			name:     "duplicate header-rows kind",
			args:     []string{"datatable", "import", csvPath, outPath, "--header-rows", "name,type,type"},
			wantCode: 2,
			wantErr:  `duplicate header row kind "type"`,
		},
		{
			name:     "sheet flag on csv",
			args:     []string{"datatable", "import", csvPath, outPath, "--sheet", "Enemies"},
			wantCode: 2,
			wantErr:  "-sheet is only valid for .xlsx inputs",
		},
		{
			name:     "unsupported extension",
			args:     []string{"datatable", "import", filepath.Join(dir, "in.tsv"), outPath},
			wantCode: 1,
			wantErr:  "unsupported input format",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			if code := run(tc.args, a); code != tc.wantCode {
				t.Fatalf("run(%q) exited %d, want %d (stderr: %s)", tc.args, code, tc.wantCode, stderr)
			}
			if !strings.Contains(stderr.String(), tc.wantErr) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantErr)
			}
		})
	}

	// Bad integer cell under explicit int type row.
	badTypeCSV := filepath.Join(dir, "bad_int.csv")
	if err := os.WriteFile(badTypeCSV, []byte("id,hp\nstring,int\ngoblin,3.5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr := newTestApp(t)
	if code := run([]string{"datatable", "import", badTypeCSV, outPath, "--header-rows", "name,type"}, a); code != 1 {
		t.Fatalf("bad int exited %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), `invalid integer "3.5"`) {
		t.Fatalf("stderr = %q, want invalid integer error", stderr.String())
	}

	// Bad side value in side row.
	badSideCSV := filepath.Join(dir, "bad_side.csv")
	if err := os.WriteFile(badSideCSV, []byte("id,hp\nboth,admin\ngoblin,45\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a2, _, stderr2 := newTestApp(t)
	if code := run([]string{"datatable", "import", badSideCSV, outPath, "--header-rows", "name,side"}, a2); code != 1 {
		t.Fatalf("bad side exited %d, want 1", code)
	}
	if !strings.Contains(stderr2.String(), `invalid side "admin"`) {
		t.Fatalf("stderr = %q, want invalid side error", stderr2.String())
	}

	// Typed list with empty or null elements must fail instead of silently emitting "".
	for _, listCase := range []struct {
		name string
		cell string
	}{
		{"empty comma element", `"1, , 3"`},
		{"yaml null element", `"[1, null, 3]"`},
		{"yaml empty string element", `"[1, \"\", 3]"`},
	} {
		t.Run(listCase.name, func(t *testing.T) {
			p := filepath.Join(dir, strings.ReplaceAll(listCase.name, " ", "_")+".csv")
			if err := os.WriteFile(p, []byte("id,scores\nstring,[]int\ngoblin,"+listCase.cell+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			appInst, _, errBuf := newTestApp(t)
			if code := run([]string{"datatable", "import", p, outPath, "--header-rows", "name,type"}, appInst); code != 1 {
				t.Fatalf("%s exited %d, want 1 (stderr: %s)", listCase.name, code, errBuf)
			}
		})
	}

	// Empty CSV file fails clearly instead of emitting an empty YAML file.
	emptyCSV := filepath.Join(dir, "empty.csv")
	if err := os.WriteFile(emptyCSV, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a3, _, stderr3 := newTestApp(t)
	if code := run([]string{"datatable", "import", emptyCSV, outPath}, a3); code != 1 {
		t.Fatalf("empty csv exited %d, want 1", code)
	}
	if !strings.Contains(stderr3.String(), "need at least 1 header row") {
		t.Fatalf("stderr = %q, want header row error", stderr3.String())
	}
}

func TestDataTableImportEdgeCases(t *testing.T) {
	dir := t.TempDir()

	// UTF-8 BOM, designer-note-only rows in side=none columns, and `--` separator before dash-prefixed filename.
	inCSV := filepath.Join(dir, "-bom-notes.csv")
	content := "\xef\xbb\xbfid,hp,notes\n" +
		"string,int,string\n" +
		"both,both,none\n" +
		",,--- Bosses ---\n" +
		"goblin,45,starter foe\n" +
		",,\n"
	if err := os.WriteFile(inCSV, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	outYAML := filepath.Join(dir, "out.yaml")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"datatable", "import", "--header-rows", "name,type,side", "--", inCSV, outYAML}, a); code != 0 {
		t.Fatalf("import with BOM and -- exited %d: %s", code, stderr)
	}
	got, err := os.ReadFile(outYAML)
	if err != nil {
		t.Fatal(err)
	}
	want := "version: 1\nrows:\n  - id: goblin\n    hp: 45\n"
	if string(got) != want {
		t.Fatalf("YAML mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestRuntimePackagesDoNotLinkExcelize(t *testing.T) {
	for _, pkg := range []string{"github.com/nsgo-dev/nsgo-game/pkg/datatable", "github.com/nsgo-dev/nsgo-game/pkg/editor"} {
		cmd := exec.Command("go", "list", "-deps", pkg)
		cmd.Env = append(os.Environ(), "GOFLAGS=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pkg, err, out)
		}
		if strings.Contains(string(out), "excelize") {
			t.Fatalf("%s must never depend on excelize, but go list -deps reported it", pkg)
		}
	}
}
