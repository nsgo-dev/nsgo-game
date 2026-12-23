package repocheck_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// testWorkflow is the workflow whose light lane runs, on a documentation-only pull request, the tests that read docs/.
const testWorkflow = ".github/workflows/ci.yml"

// docsReaders are the test files outside internal/repocheck that read a documentation file internal/ciscope keeps light (a page under docs/, say), each with the tests in it that do. A documentation-only pull request skips the full test run, so the CI workflow's light lane runs exactly these tests; a docs edit that breaks one of them fails the pull request instead of main.
var docsReaders = map[string][]string{
	"internal/apiref/apiref_test.go":           {"TestModuleReference"},
	"internal/gamecli/reference_test.go":       {"TestReference"},
	"internal/gamecli/templates_test.go":       {"TestTemplatesListedInDocs"},
	"internal/gamecli/troubleshooting_test.go": {"TestTroubleshootingDocumentsGameErrors"},
	"pkg/editor/editormcp/docs_test.go":        {"TestEditorToolReferenceMatchesServer"},
	"pkg/editor/shortcuts_reference_test.go":   {"TestShortcutDocsMatchRegistry"},
	"pkg/loot/format_test.go":                  {"TestGuideExamplesParse"},
	"pkg/particles/effect_screenshot_test.go":  {"TestEffectPlaybackScreenshots"},
	"pkg/placeholder/credits_test.go":          {"TestExamplesUseCreditedAssets"},
}

// docsNonReaders are the test files outside internal/repocheck that name a documentation path without reading a light documentation file of the repository, each with why.
var docsNonReaders = map[string]string{
	"examples/starburst/postfx_test.go":             "writes before/after Starburst postfx.Over screenshots under docs/screenshots/postfx-over-starburst when UPDATE_POSTFX_SCREENSHOTS=1, never reads repository documentation",
	"internal/ciscope/main_test.go":                 "classifies docs/ paths given as fixtures or written to a temporary repository",
	"internal/ciscope/windows_test.go":              "classifies docs/ and .agents/notes/ paths given as fixtures",
	"internal/formattest/formattest_test.go":        "reads only formattest.DocPages, which internal/ciscope classifies as full (TestFormatReferencePagesAreFull), and fixture pages",
	"internal/gamecli/credits_test.go":              "writes a docs folder in a temporary directory",
	"internal/pkgscan/unpack_test.go":               "a docs/ path inside a package archive it builds",
	"pkg/a11y/sound_indicator_test.go":              "writes sound indicator screenshots under docs/screenshots/sound-indicator when UPDATE_SOUND_INDICATOR_SCREENSHOTS=1, never reads repository documentation",
	"pkg/camera/screenshot_test.go":                 "writes before/after virtual camera screenshots under docs/screenshots/virtual-cameras when UPDATE_VCAM_SCREENSHOTS=1, never reads repository documentation",
	"pkg/cutscene/schema_test.go":                   "reads docs/public/schemas, which internal/ciscope classifies as full",
	"pkg/editor/build_release_publish_test.go":      "writes changelog.d fragments in a temporary project",
	"pkg/editor/editormcp/secrets_privacy_test.go":  "a docs/ path in a fixture project",
	"pkg/editor/editormcp/skill_test.go":            "reads embedded skill Markdown through skills.ReadFile, not repository documentation",
	"skills/embed_test.go":                          "tests embedded skill paths, not repository documentation",
	"pkg/editor/export_panel_test.go":               "a docs folder in a temporary project",
	"pkg/editor/visual_log_test.go":                 "writes visual log screenshots under docs/screenshots/visual-log when UPDATE_VISUAL_LOG_SCREENSHOTS=1, never reads repository documentation",
	"pkg/editor/you_only_test.go":                   "a docs/ path as a permission target",
	"pkg/gametime/daynight_test.go":                 "writes noon, sunset, and midnight screenshots under docs/screenshots/day-night when UPDATE_DAYNIGHT_SCREENSHOTS=1, never reads repository documentation",
	"pkg/gameui/gamewidget/multiline_label_test.go": "writes German and Japanese dialogue box screenshots under docs/screenshots/text-wrapping when NSGO_WRITE_SCREENSHOTS=1, never reads repository documentation",
	"pkg/particles/gpusim3d_screenshot_test.go":     "writes before/after CPU vs GPU 3D particle simulation screenshots under docs/screenshots/particles3d-gpu-sim when UPDATE_PARTICLES3D_GPU_SCREENSHOTS=1, never reads repository documentation",
	"pkg/particles/load_limits_test.go":             "reads docs/public/schemas, which internal/ciscope classifies as full",
	"pkg/render3d/lightbake/scene_test.go":          "writes before/after lightmap screenshots under docs/screenshots/render3d-lightmaps when UPDATE_SCREENSHOTS=1, never reads repository documentation",
	"pkg/resource/schema_test.go":                   "reads docs/public/schemas, which internal/ciscope classifies as full",
	"pkg/sceneformat/schema_docs_test.go":           "reads docs/public/schemas, which internal/ciscope classifies as full",
	"pkg/sceneformat/navobstacle2d_test.go":         "reads docs/public/schemas, which internal/ciscope classifies as full",
	"pkg/sceneformat/sceneformat_test.go":           "checks published schema URLs in diagnostics, never reads repository documentation",
	"pkg/skeletal/mesh_screenshot_test.go":          "writes before/after bending cape screenshots under docs/screenshots/skeletal-mesh when UPDATE_SKELETAL_MESH_SCREENSHOTS=1, never reads repository documentation",
	"pkg/tooling/assetbuild/sidecar_test.go":        "a docs folder in a temporary project",
	"pkg/tooling/refs/packs_test.go":                "a docs/ path in a temporary project",
	"tools/agenteval/agent_test.go":                 "checks the prompt names the staged docs; the staged docs are the tasks' context_docs, which TestAgentEvalContextDocsExist checks",
	"tools/agenteval/agenteval_test.go":             "fixture tasks, and the tasks' context_docs, which TestAgentEvalContextDocsExist checks",
	"tools/agenteval/compare_test.go":               "a criterion named docs",
	"tools/apidiffcheck/main_test.go":               "writes CHANGELOG.md and changelog.d fragments in a temporary directory",
	"tools/gameschema/main_test.go":                 "reads only formattest.DocPages, which internal/ciscope classifies as full, to validate their YAML examples against the generated schemas",
	"tools/changelog/main_test.go":                  "reads CHANGELOG.md, which internal/ciscope classifies as full, and writes changelog.d fragments in a temporary directory",
}

// docsPathLiteral matches a string literal that names a path internal/ciscope classifies as documentation, relative to the repository root or to a package directory: a documentation tree (docs/, .github/changelog.d/, .agents/notes/), or a Markdown file at the repository root reached from a package directory.
var docsPathLiteral = regexp.MustCompile(`^(\.\./)*(docs|\.github/changelog\.d|\.agents/notes)(/|$)|^(\.\./)+[^/]+\.md$`)

// testFilesNamingDocs returns every _test.go file outside internal/repocheck with a string literal docsPathLiteral matches, and the top-level functions each declares.
func testFilesNamingDocs(t *testing.T) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(p)
		if d.IsDir() {
			if n := d.Name(); slash != "." && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "testdata") || slash == "internal/repocheck" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		names := false
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil && docsPathLiteral.MatchString(s) {
					names = true
				}
			}
			return !names
		})
		if !names {
			return nil
		}
		var funcs []string
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				funcs = append(funcs, fn.Name.Name)
			}
		}
		found[slash] = funcs
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// TestDocsReadersRunInTheLightLane keeps docsReaders complete and the CI workflow's light lane running every test it lists: a test file that names a documentation path (docsPathLiteral) must be listed as a reader or a non-reader, each listed test must exist, and the workflow must run each package's listed tests.
func TestDocsReadersRunInTheLightLane(t *testing.T) {
	found := testFilesNamingDocs(t)
	for file := range found {
		_, reads := docsReaders[file]
		_, skips := docsNonReaders[file]
		if !reads && !skips {
			t.Errorf("%s names a documentation path; if its tests read a light documentation file of the repository, list them in docsReaders and add them to the light lane in %s, otherwise list the file in docsNonReaders with why", file, testWorkflow)
		}
	}
	for file := range docsNonReaders {
		if _, ok := found[file]; !ok {
			t.Errorf("docsNonReaders lists %s, which no longer names a documentation path; remove it", file)
		}
	}
	data, err := os.ReadFile(testWorkflow)
	if err != nil {
		t.Fatal(err)
	}
	workflow := strings.ReplaceAll(string(data), "\r\n", "\n")
	byDir := map[string][]string{}
	for file, tests := range docsReaders {
		funcs, ok := found[file]
		if !ok {
			t.Errorf("docsReaders lists %s, which does not exist or no longer names a documentation path", file)
			continue
		}
		for _, name := range tests {
			if !slices.Contains(funcs, name) {
				t.Errorf("docsReaders lists %s in %s, which does not declare it", name, file)
			}
		}
		dir := filepath.ToSlash(filepath.Dir(file))
		byDir[dir] = append(byDir[dir], tests...)
	}
	for dir, tests := range byDir {
		slices.Sort(tests)
		command := "go tool nsgo test ./" + dir + " -- -run '^(" + strings.Join(tests, "|") + ")$'"
		if rest, ok := strings.CutPrefix(dir, "tools/"); ok {
			command = "(cd tools && go tool nsgo test ./" + rest + " -- -run '^(" + strings.Join(tests, "|") + ")$')"
		}
		if !strings.Contains(workflow, "\n          "+command+"\n") {
			t.Errorf("%s's light lane does not run %s's tests that read docs/; add the line:\n          %s", testWorkflow, dir, command)
		}
	}
}

// TestAgentEvalContextDocsExist checks that every page an agent evaluation task stages for the agent (context_docs) exists and is not empty, which the evaluation run requires; the agenteval tests that stage them do not run on a documentation-only pull request.
func TestAgentEvalContextDocsExist(t *testing.T) {
	tasks, err := filepath.Glob("tools/agenteval/tasks/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) == 0 {
		t.Fatal("no agent evaluation tasks under tools/agenteval/tasks")
	}
	for _, task := range tasks {
		data, err := os.ReadFile(task)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			ContextDocs []string `yaml:"context_docs"`
		}
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Errorf("%s: %v", task, err)
			continue
		}
		for _, page := range doc.ContextDocs {
			info, err := os.Stat(filepath.FromSlash(page))
			switch {
			case err != nil:
				t.Errorf("%s lists context doc %s: %v", task, page, err)
			case info.Size() == 0:
				t.Errorf("%s lists context doc %s, which is empty", task, page)
			}
		}
	}
}
