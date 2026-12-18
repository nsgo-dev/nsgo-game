package repocheck_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// bindGettingStartedActions is compiled with this test. TestGettingStartedInputExample requires both getting-started pages to contain this function verbatim.
func bindGettingStartedActions(actions *input.Actions) {
	actions.Bind("jump",
		input.Key("space"),
		input.KeyCode("Space"),
		input.GamepadButton(gamepad.ButtonSouth),
		input.TouchRegion(core.Bounds{Origin: core.Point{X: 248, Y: 104}, Size: core.Size{Width: 64, Height: 64}}),
	)
}

func TestGettingStartedInputExample(t *testing.T) {
	const sourcePath = "internal/repocheck/getting_started_test.go"
	source, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, sourcePath, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	var compiled string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "bindGettingStartedActions" {
			continue
		}
		start := fset.Position(fn.Pos()).Offset
		end := fset.Position(fn.End()).Offset
		compiled = string(source[start:end])
	}
	if compiled == "" {
		t.Fatal("compiled getting-started example not found")
	}

	for _, doc := range []struct {
		path    string
		heading string
	}{
		{"docs/public/en/getting-started.md", "## Keyboard, controllers and on-screen controls"},
		{"docs/public/zh/getting-started.md", "## 键盘、手柄与屏幕控件"},
	} {
		t.Run(doc.path, func(t *testing.T) {
			data, err := os.ReadFile(doc.path)
			if err != nil {
				t.Fatal(err)
			}
			section := markdownSection(string(data), doc.heading)
			if section == "" {
				t.Fatalf("section %q not found", doc.heading)
			}
			start := strings.Index(section, "```go\n")
			if start < 0 {
				t.Fatal("Go example not found")
			}
			example := section[start+len("```go\n"):]
			end := strings.Index(example, "\n```")
			if end < 0 {
				t.Fatal("Go example is not closed")
			}
			example = example[:end]
			if example != compiled {
				t.Errorf("example does not match the compiled function in %s\n--- documented ---\n%s\n--- compiled ---\n%s", sourcePath, example, compiled)
			}
		})
	}
}

func markdownSection(markdown, heading string) string {
	start := strings.Index(markdown, heading+"\n")
	if start < 0 {
		return ""
	}
	section := markdown[start+len(heading)+1:]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	return section
}
