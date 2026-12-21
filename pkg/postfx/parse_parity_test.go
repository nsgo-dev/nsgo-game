package postfx

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// referenceParseEffect is the original go/parser-based implementation kept in
// tests only to prove byte-for-byte parity for both generated built-in
// templates and the runtime zero-go/parser scanner.
func referenceParseEffect(src string) (*ast.File, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.AllErrors)
	if err != nil {
		var list scanner.ErrorList
		if errors.As(err, &list) && len(list) > 0 {
			return nil, list[0]
		}
		return nil, err
	}
	if len(f.Imports) > 0 {
		return nil, fmt.Errorf("%s: an effect imports nothing", fset.Position(f.Imports[0].Pos()))
	}
	for _, name := range []string{inputName, inputSizeName, textureName, textureSizeName, fragmentName} {
		if o := f.Scope.Lookup(name); o != nil {
			return nil, fmt.Errorf("%s: %s is the chain's, which an effect does not declare", fset.Position(o.Pos()), name)
		}
	}
	if o := f.Scope.Lookup(entryName); o == nil || o.Kind != ast.Fun {
		return nil, fmt.Errorf("an effect declares func %s(pos vec2) vec4", entryName)
	}
	var bad error
	ast.Inspect(f, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || bad != nil || id == f.Name {
			return bad == nil
		}
		switch {
		case reservedName.MatchString(id.Name):
			bad = fmt.Errorf("%s: %s: names starting with p or P, digits and _ are the chain's", fset.Position(id.Pos()), id.Name)
		case id.Obj == nil && imageName.MatchString(id.Name):
			bad = fmt.Errorf("%s: an effect reads the frame with %s and %s, not %s", fset.Position(id.Pos()), inputName, inputSizeName, id.Name)
		case id.Obj == nil && viewNames[id.Name]:
			bad = fmt.Errorf("%s: an effect works in the frame's pixels, which %s measures, not the view's %s", fset.Position(id.Pos()), inputSizeName, id.Name)
		case strings.HasPrefix(id.Name, "__"):
			bad = fmt.Errorf("%s: %s: names starting with __ are the shader compiler's", fset.Position(id.Pos()), id.Name)
		}
		return bad == nil
	})
	return f, bad
}

func referenceUniforms(f *ast.File) map[string]bool {
	out := map[string]bool{}
	for name, o := range f.Scope.Objects {
		if o.Kind == ast.Var {
			out[name] = true
		}
	}
	return out
}

func referenceUsesTexture(f *ast.File) bool {
	found := false
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		if found {
			return false
		}
		switch n := n.(type) {
		case *ast.SelectorExpr:
			ast.Inspect(n.X, visit)
			return false
		case *ast.Ident:
			if n.Obj == nil && (n.Name == textureName || n.Name == textureSizeName) {
				found = true
				return false
			}
		}
		return true
	}
	for _, d := range f.Decls {
		ast.Inspect(d, visit)
	}
	return found
}

func referenceRename(f *ast.File, src string, i, slot int) string {
	type edit struct {
		at, end int
		to      string
	}
	var edits []edit
	pos := func(p token.Pos) int { return int(p) - int(f.FileStart) }
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			ast.Inspect(n.X, visit)
			return false
		case *ast.Ident:
			to := ""
			switch {
			case n.Obj != nil && f.Scope.Lookup(n.Name) == n.Obj && n.Obj.Kind == ast.Var:
				to = uniformPrefix(i) + n.Name
			case n.Obj != nil && f.Scope.Lookup(n.Name) == n.Obj:
				to = declPrefix(i) + n.Name
			case n.Obj == nil && n.Name == inputName:
				to = inputOf(i)
			case n.Obj == nil && n.Name == inputSizeName:
				to = "image0Size"
			case slot > 0 && n.Obj == nil && n.Name == textureName:
				to = fmt.Sprintf("image%dAt", slot)
			case slot > 0 && n.Obj == nil && n.Name == textureSizeName:
				to = fmt.Sprintf("image%dSize", slot)
			}
			if to != "" {
				at := pos(n.Pos())
				edits = append(edits, edit{at, at + len(n.Name), to})
			}
		}
		return true
	}
	for _, d := range f.Decls {
		ast.Inspect(d, visit)
	}
	slices.SortFunc(edits, func(a, b edit) int { return a.at - b.at })
	var b strings.Builder
	at := pos(f.Name.End())
	for _, e := range edits {
		b.WriteString(src[at:e.at])
		b.WriteString(e.to)
		at = e.end
	}
	b.WriteString(src[at:])
	return strings.TrimSpace(b.String())
}

func TestGeneratedTemplatesAreUpToDate(t *testing.T) {
	out, err := exec.Command("go", "run", "./internal/postfxgen", "-check").CombinedOutput()
	if err != nil {
		t.Fatalf("postfxgen -check failed: %v\n%s", err, out)
	}
}

func TestBuiltinTemplatesMatchReferenceAndHitFastPath(t *testing.T) {
	builtins := []Effect{
		Bloom(),
		BloomExtractEffect(),
		BloomUpsampleEffect(),
		BloomCompositeEffect(),
		BlurEffect(),
		KawaseDownEffect(),
		KawaseUpEffect(),
		ChromaticAberrationEffect(),
		ColorMatrixEffect(),
		ColorLUTEffect(core.ImageSource{}),
		CRT(),
		DistortionEffect(nil),
		FilmGrainEffect(),
		FlashEffect(),
		LensDistortionEffect(),
		PaletteSwap(core.ImageSource{}),
		PaletteRamp(core.ImageSource{}),
		ShakeEffect(),
		VignetteEffect(),
		ColorVisionEffect(ColorVisionNone, 1.0, false),
		ColorVisionEffect(ColorVisionHighContrast, 0.75, true),
		ColorVisionEffect(ColorVisionProtanopia, 0.8, false),
		ColorVisionEffect(ColorVisionDeuteranopia, 1.0, true),
		ColorVisionEffect(ColorVisionTritanopia, 0.5, false),
		ColorVisionEffect(ColorVisionAchromatopsia, 0.6, false),
	}
	for _, eff := range builtins {
		t.Run(eff.Name, func(t *testing.T) {
			tmpl, params := lookupBuiltinTemplate(eff.Source)
			if tmpl == nil {
				t.Fatalf("built-in effect %q missed pre-parsed template lookup", eff.Name)
			}
			refFile, err := referenceParseEffect(eff.Source)
			if err != nil {
				t.Fatalf("referenceParseEffect: %v", err)
			}
			parsed, err := parseEffect(eff.Source)
			if err != nil {
				t.Fatalf("parseEffect: %v", err)
			}
			wantUniforms := referenceUniforms(refFile)
			wantTex := referenceUsesTexture(refFile)
			if !maps.Equal(tmpl.uniformMap(), wantUniforms) {
				t.Fatalf("template uniforms = %v, want %v", tmpl.uniformMap(), wantUniforms)
			}
			if !maps.Equal(parsed.uniformMap(), wantUniforms) {
				t.Fatalf("parseEffect uniforms = %v, want %v", parsed.uniformMap(), wantUniforms)
			}
			if tmpl.usesTexture != wantTex || parsed.usesTexture != wantTex {
				t.Fatalf("usesTexture: template=%v parsed=%v want=%v", tmpl.usesTexture, parsed.usesTexture, wantTex)
			}
			for _, idx := range []int{0, 1, 2} {
				slot := 0
				if wantTex {
					slot = 2
				}
				want := referenceRename(refFile, eff.Source, idx, slot)
				if got := tmpl.render(idx, slot, params); got != want {
					t.Fatalf("template render(%d,%d) mismatch:\ngot:\n%s\nwant:\n%s", idx, slot, got, want)
				}
				if got := parsed.render(idx, slot, nil); got != want {
					t.Fatalf("parseEffect render(%d,%d) mismatch:\ngot:\n%s\nwant:\n%s", idx, slot, got, want)
				}
			}
		})
	}
}

func TestCustomParserParityWithGoParser(t *testing.T) {
	sources := map[string]string{
		"grouped_and_multi_decls": `package main

var (
	Gain, Bias float
	Tint       vec3
)

const (
	scale = 0.5
	zero  = .0
)

func helper(a, b vec4) (out vec4) {
	out = (a + b) * scale + vec4(Tint, zero)
	return
}

func Effect(pos vec2) vec4 {
	c := Input(pos)
	t := Texture(pos)
	sz := InputSize() + TextureSize()
	return helper(c*Gain+Bias, t) + vec4(sz.xy, 0, 0)*0
}
`,
		"shadowing_every_scope": `package main

var Amount float
const half = 0.5

func mixColor(half vec4) vec4 {
	return half * Amount
}

func Effect(pos vec2) vec4 {
	// RHS references package-level half before local half shadows it.
	half := half + Amount
	c := Input(pos)
	if Amount := c.a; Amount > 0 {
		c *= Amount
	} else {
		c *= Amount + half
	}
	for half := 0; half < 2; half++ {
		c = mixColor(c)
	}
	{
		Input := pos
		c += vec4(Input, 0, 0) * 0
	}
	return c + Input(pos)*0
}
`,
		"comments_and_local_var": `package main

var Gain float

/* multi-line
   comment */
func Effect(pos vec2) vec4 {
	var Gain = Gain + 1.0e-2
	return Input(pos) * Gain
}
`,
		"hot_reload_swapped_source": `package main

var Strength float

func Effect(pos vec2) vec4 {
	c := Input(pos)
	return vec4(c.bgr*Strength, c.a)
}
`,
		"switch_case_isolated_scopes": `package main

var Gain float

func Effect(pos vec2) vec4 {
	c := Input(pos)
	switch Gain := int(pos.x); Gain {
	case 0:
		c *= float(Gain)
	case 1:
		Amount := 2.0
		c *= Amount
	default:
		c *= float(Gain)
	}
	switch int(pos.y) {
	case 0:
		Gain := 2.0
		c *= Gain
	case 1:
		c *= Gain
	default:
		c *= Gain
	}
	return c * Gain
}
`,
		"single_line_block_local_var": `package main

var Gain float

func Effect(pos vec2) vec4 {
	c := Input(pos)
	if c.a > 0 { var Gain = 2.0; c *= Gain }
	if c.a > 0 { var Gain = 3.0 }
	return c * Gain
}
`,
		"param_and_result_types_outer_scope": `package main

type scalar float

const N = 2

func helper(scalar scalar, N [N]scalar) (out scalar) {
	out = scalar + N[0]
	return
}

func passthrough(scalar float) scalar {
	return scalar
}

func Effect(pos vec2) vec4 {
	var arr [N]scalar
	s := helper(passthrough(1.0), arr)
	return Input(pos) * float(s)
}
`,
		"struct_fields_and_selectors": `package main

var Gain float

type scalar float

type params struct {
	Gain  float
	Scale scalar
}

func makeParams() struct{ Gain float } {
	return struct{ Gain float }{Gain}
}

func Effect(pos vec2) vec4 {
	p := params{Gain, scalar(1.0)}
	q := makeParams()
	c := Input(pos)
	return c * (p.Gain + q.Gain + float(p.Scale))
}
`,
		"labels_break_continue": `package main

var Gain float

func Effect(pos vec2) vec4 {
	c := Input(pos)
Gain:
	for i := 0; i < 2; i++ {
		if i == 1 {
			break Gain
		}
		continue Gain
	}
	return c * Gain
}
`,
		"literals_comments_and_unicode_idents": "package main\n\nvar 强度 float\n\nconst (\n\ts1 = \"Gain \\\"Input\\\" \\\\\"\n\ts2 = `raw\nInput(pos) Texture(pos)\n强度`\n\tr1 = '\\''\n)\n\n// 强度 Input(pos) Texture(pos)\n/* 强度\n   Input(pos) */\nfunc 辅助(α vec2) vec4 {\n\treturn Input(α) * 强度\n}\n\nfunc Effect(pos vec2) vec4 {\n\treturn 辅助(pos)\n}\n",
	}

	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			refFile, err := referenceParseEffect(src)
			if err != nil {
				t.Fatalf("referenceParseEffect: %v", err)
			}
			gotTmpl, err := parseEffect(src)
			if err != nil {
				t.Fatalf("parseEffect: %v", err)
			}
			if !maps.Equal(gotTmpl.uniformMap(), referenceUniforms(refFile)) {
				t.Fatalf("uniforms = %v, want %v", gotTmpl.uniformMap(), referenceUniforms(refFile))
			}
			wantTex := referenceUsesTexture(refFile)
			if gotTmpl.usesTexture != wantTex {
				t.Fatalf("usesTexture = %v, want %v", gotTmpl.usesTexture, wantTex)
			}
			for _, idx := range []int{0, 1} {
				slot := 0
				if wantTex {
					slot = 1
				}
				want := referenceRename(refFile, src, idx, slot)
				if got := gotTmpl.render(idx, slot, nil); got != want {
					t.Fatalf("render(%d,%d) mismatch:\ngot:\n%s\nwant:\n%s", idx, slot, got, want)
				}
			}
		})
	}
}

func TestCustomParserRejectsMalformedSources(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"empty", "", "expected 'package'"},
		{"unterminated_block_comment", "package main\n/* oops\nfunc Effect(pos vec2) vec4 { return Input(pos) }\n", "comment not terminated"},
		{"unterminated_slash_star_slash", "package main\n/*/", "comment not terminated"},
		{"unterminated_string", "package main\nvar s = \"oops\nfunc Effect(pos vec2) vec4 { return Input(pos) }\n", "string literal not terminated"},
		{"escaped_newline_in_string", "package main\nvar s = \"oops\\\nstill\"\nfunc Effect(pos vec2) vec4 { return Input(pos) }\n", "string literal not terminated"},
		{"escaped_newline_in_rune", "package main\nvar r = '\\\n'\nfunc Effect(pos vec2) vec4 { return Input(pos) }\n", "rune literal not terminated"},
		{"unterminated_raw_string", "package main\nvar s = `oops\nfunc Effect(pos vec2) vec4 { return Input(pos) }\n", "raw string literal not terminated"},
		{"unclosed_brace", "package main\nfunc Effect(pos vec2) vec4 {\n\treturn Input(pos)\n", "expected '}', found 'EOF'"},
		{"truncated_func", "package main\nfunc Effect(", "expected ')', found 'EOF'"},
		{"truncated_var_group", "package main\nvar (", "expected ')', found 'EOF'"},
		{"illegal_char", "package main\n@\nfunc Effect(pos vec2) vec4 { return Input(pos) }\n", "illegal character"},
		{"grouped_import", "package main\n\nimport (\n\t\"math\"\n)\n\nfunc Effect(pos vec2) vec4 { return Input(pos) }\n", "4:2: an effect imports nothing"},
		{"declares_Texture", "package main\nfunc Texture(pos vec2) vec4 { return vec4(0) }\nfunc Effect(pos vec2) vec4 { return vec4(0) }\n", "2:6: Texture is the chain's"},
		{"selector_image_even_when_local_shadowed", "package main\nfunc Effect(pos vec2) vec4 {\n\timage0At := pos\n\treturn vec4(image0At, 0, 1) + vec4(pos.image0At, 0, 0, 0)\n}\n", "not image0At"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseEffect(tc.src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("parseEffect err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestCustomParserPreservesStructLiteralFieldKeys(t *testing.T) {
	src := `package main

var Gain float

type params struct {
	Gain float
}

func Effect(pos vec2) vec4 {
	p := params{Gain: Gain}
	return Input(pos) * p.Gain
}
`
	tmpl, err := parseEffect(src)
	if err != nil {
		t.Fatalf("parseEffect: %v", err)
	}
	got := tmpl.render(0, 0, nil)
	want := `var P0_Gain float

type p0_params struct {
	Gain float
}

func p0_Effect(pos vec2) vec4 {
	p := p0_params{Gain: P0_Gain}
	return image0At(pos) * p.Gain
}`
	if got != want {
		t.Fatalf("render(0,0) =\n%s\nwant:\n%s", got, want)
	}
}
