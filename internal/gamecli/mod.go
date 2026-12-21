package gamecli

import (
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modtest"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// modVerbs are the sub-verbs accepted by `game mod`.
var modVerbs = []string{"sdk", "new", "check", "test", "pack", "run"}

// modCommand provides the mod author kit workflow: exporting a game's mod SDK,
// scaffolding a new mod, validating a mod offline, running headless YAML tests,
// packing a deterministic zip, and running a game with a mod hot-reloaded from disk.
var modCommand = &command{
	name:    "mod",
	args:    "sdk|new|check|test|pack|run [flags] [arguments]",
	summary: "Export a game's mod kit, scaffold, check, test, pack, or hot-reload a script mod",
	define:  defineMod,
	complete: map[string]completion{
		"out":      filePaths,
		"kit":      filePaths,
		"surface":  filePaths,
		"mods-dir": filePaths,
		"sign":     filePaths,
		"platform": oneOf(modding.SupportedPlatforms()...),
		"":         oneOf(modVerbs...),
	},
}

func runGoInEnv(dir string, env []string, args []string, stdout, stderr io.Writer) error {
	cmd := gotoolchain.Command(args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = gotoolchain.EnvWith(os.Environ(), env...)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	return cmd.Run()
}

func runExecCmd(bin string, args []string, env []string, stdout, stderr io.Writer) error {
	cmd := exec.Command(bin, args...)
	if len(env) > 0 {
		cmd.Env = gotoolchain.EnvWith(os.Environ(), env...)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	return cmd.Run()
}

type modFlags struct {
	out         string
	kit         string
	surface     string
	id          string
	name        string
	author      string
	contentOnly bool
	modsDir     string
	platform    string
	sign        string
	watch       bool
	noCheck     bool
}

func defineMod(a *app, fs *flag.FlagSet) func() error {
	outPath := outFlag(fs, "", "output directory for sdk, or output .zip file for pack")
	kitPath := fs.String("kit", "", "mod kit `directory` or modkit.yaml file (for new, check, and test)")
	surfacePath := fs.String("surface", "", "explicit modkit.yaml `file` to build the SDK from (for sdk)")
	modID := fs.String("id", "", "mod ID for new, such as com.example.my-mod")
	modName := fs.String("name", "", "human-readable mod name for new")
	modAuthor := fs.String("author", "Mod Author", "author name written into mod.yaml for new")
	contentOnly := fs.Bool("content-only", false, "scaffold a version 2 content-only mod without an entry script (for new)")
	modsDir := fs.String("mods-dir", "", "directory of sibling mods to check dependencies, conflicts, and content overrides against (for check)")
	platform := fs.String("platform", "", "target platform to check against manifest platforms (for check)")
	signKey := fs.String("sign", "", "Ed25519 private key `file` to sign the packed .zip archive (for pack)")
	watch := fs.Bool("watch", true, "hot-reload the mod from disk on file changes while the game runs (for run)")
	noCheck := fs.Bool("no-check", false, "skip running mod check before launching the game (for run)")

	return func() error {
		if fs.NArg() == 0 {
			return usagef("expected one of %s", strings.Join(modVerbs, ", "))
		}
		verb, rest := fs.Arg(0), fs.Args()[1:]
		if !slices.Contains(modVerbs, verb) {
			return usagef("unknown verb %q; use %s", verb, strings.Join(modVerbs, ", "))
		}

		// Also accept flags placed after the verb (such as `game mod sdk -out kit examples/caverun`).
		sub := flag.NewFlagSet("game mod "+verb, flag.ContinueOnError)
		sub.SetOutput(a.stderr)
		f := modFlags{
			out:         *outPath,
			kit:         *kitPath,
			surface:     *surfacePath,
			id:          *modID,
			name:        *modName,
			author:      *modAuthor,
			contentOnly: *contentOnly,
			modsDir:     *modsDir,
			platform:    *platform,
			sign:        *signKey,
			watch:       *watch,
			noCheck:     *noCheck,
		}
		sub.StringVar(&f.out, "out", f.out, "")
		sub.StringVar(&f.kit, "kit", f.kit, "")
		sub.StringVar(&f.surface, "surface", f.surface, "")
		sub.StringVar(&f.id, "id", f.id, "")
		sub.StringVar(&f.name, "name", f.name, "")
		sub.StringVar(&f.author, "author", f.author, "")
		sub.BoolVar(&f.contentOnly, "content-only", f.contentOnly, "")
		sub.StringVar(&f.modsDir, "mods-dir", f.modsDir, "")
		sub.StringVar(&f.platform, "platform", f.platform, "")
		sub.StringVar(&f.sign, "sign", f.sign, "")
		sub.BoolVar(&f.watch, "watch", f.watch, "")
		sub.BoolVar(&f.noCheck, "no-check", f.noCheck, "")
		if err := sub.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fs.Usage()
				return nil
			}
			return errUsageReported
		}
		args := sub.Args()

		switch verb {
		case "sdk":
			return runModSDK(a, f, args)
		case "new":
			return runModNew(a, f, args)
		case "check":
			return runModCheck(a, f, args)
		case "test":
			return runModTest(a, f, args)
		case "pack":
			return runModPack(a, f, args)
		case "run":
			return runModRun(a, f, args)
		default:
			return usagef("unknown verb %q; use %s", verb, strings.Join(modVerbs, ", "))
		}
	}
}

func runModSDK(a *app, f modFlags, args []string) error {
	if strings.TrimSpace(f.out) == "" {
		return usagef("sdk requires -out <dir>")
	}
	if len(args) > 1 {
		return usagef("sdk takes at most one project directory, got %d", len(args))
	}
	absOut, err := filepath.Abs(f.out)
	if err != nil {
		return err
	}

	if strings.TrimSpace(f.surface) != "" {
		surface, err := modtest.LoadSurfacePath(f.surface)
		if err != nil {
			return err
		}
		if err := modding.WriteSDK(absOut, surface); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "wrote mod kit for %s to %s\n", surface.Game, f.out)
		return nil
	}

	projDir := "."
	if len(args) == 1 {
		projDir = args[0]
		info, err := os.Stat(projDir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return usagef("%s is not a directory", projDir)
		}
	}

	// 1. Project with cmd/modsdk importing pkg/modding.
	if hasModSDKCmd(projDir) {
		if err := a.goRun(projDir, []string{"run", "./cmd/modsdk", "-out", absOut}, a.stdout, a.stderr); err != nil {
			return fmt.Errorf("run project modsdk in %s: %w", projDir, err)
		}
		fmt.Fprintf(a.stdout, "wrote mod kit to %s\n", f.out)
		return nil
	}

	// 2. Project main package calling modding.HandleSDKEnv.
	if hasModSDKEnvHook(projDir) {
		env := []string{modding.EnvModSDKOut + "=" + absOut}
		if err := a.goRunEnv(projDir, env, []string{"run", "."}, a.stdout, a.stderr); err != nil {
			return fmt.Errorf("export mod kit from %s: %w", projDir, err)
		}
		fmt.Fprintf(a.stdout, "wrote mod kit to %s\n", f.out)
		return nil
	}

	// 3. Committed modkit.yaml in projDir.
	if _, err := os.Stat(filepath.Join(projDir, modding.KitManifestFile)); err == nil {
		surface, err := modtest.LoadSurfacePath(filepath.Join(projDir, modding.KitManifestFile))
		if err != nil {
			return err
		}
		if err := modding.WriteSDK(absOut, surface); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "wrote mod kit for %s to %s\n", surface.Game, f.out)
		return nil
	}

	// 4. Generic kit populated from game.yaml when available.
	gameName, gameVer := "NSGo Game", ""
	if proj, err := readProjectIfAny(projDir); err == nil && proj != nil {
		if proj.Name != "" {
			gameName = proj.Name
		}
		gameVer = proj.AppVersion
	}
	surface := modding.DefaultSurface(gameName, gameVer)
	if err := modding.WriteSDK(absOut, surface); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "wrote mod kit for %s to %s\n", surface.Game, f.out)
	return nil
}

const moddingImportPath = "github.com/nsgo-dev/nsgo-game/pkg/modding"

func hasModSDKCmd(projDir string) bool {
	cmdDir := filepath.Join(projDir, "cmd", "modsdk")
	p, err := build.ImportDir(cmdDir, 0)
	if err != nil || p.Name != "main" {
		return false
	}
	return slices.Contains(p.Imports, moddingImportPath)
}

func hasModSDKEnvHook(projDir string) bool {
	entries, err := os.ReadDir(projDir)
	if err != nil {
		return false
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(projDir, e.Name()), nil, 0)
		if err != nil || f.Name.Name != "main" {
			continue
		}
		importsModding := false
		for _, imp := range f.Imports {
			if strings.Trim(imp.Path.Value, `"`) == moddingImportPath {
				importsModding = true
				break
			}
		}
		if !importsModding {
			continue
		}
		found := false
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if ok && sel.Sel.Name == "HandleSDKEnv" {
				found = true
				return false
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}

func runModNew(a *app, f modFlags, args []string) error {
	if len(args) != 1 {
		return usagef("new takes one mod directory, got %d", len(args))
	}
	modDir := args[0]
	if _, err := os.Stat(filepath.Join(modDir, modding.ManifestFile)); err == nil {
		return fmt.Errorf("%s already contains %s", modDir, modding.ManifestFile)
	}

	kitDir, surface, err := resolveKit(f.kit, modDir, false)
	if err != nil {
		return err
	}

	base := filepath.Base(filepath.Clean(modDir))
	slug := sanitizeSlug(base)
	id := strings.TrimSpace(f.id)
	if id == "" {
		id = "com.example." + slug
	}
	name := strings.TrimSpace(f.name)
	if name == "" {
		name = titleFromSlug(slug)
	}
	author := strings.TrimSpace(f.author)
	if author == "" {
		author = "Mod Author"
	}

	manifest := modding.ModManifest{
		ManifestVersion: modding.ManifestVersion,
		ID:              id,
		Name:            name,
		Version:         "0.1.0",
		Author:          author,
		Description:     "A mod created with game mod new.",
	}
	if surface != nil && surface.GameVersion != "" {
		manifest.GameVersion = ">=" + surface.GameVersion
	}

	if err := os.MkdirAll(modDir, 0o755); err != nil {
		return err
	}

	if f.contentOnly {
		manifest.Contributes = modding.ModContributes{Assets: "assets"}
		if err := os.MkdirAll(filepath.Join(modDir, "assets"), 0o755); err != nil {
			return err
		}
	} else {
		manifest.Entry = "mod.tsx"
	}

	manifestData, err := modding.EncodeManifest(manifest)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(modDir, modding.ManifestFile), manifestData, 0o644); err != nil {
		return err
	}

	if !f.contentOnly {
		code := fmt.Sprintf("import { onStep, log } from \"game\";\n\nlet elapsed = 0;\nonStep((dt) => {\n  elapsed += dt;\n  if (elapsed >= 5) {\n    elapsed = 0;\n    log(%q);\n  }\n});\n", name+" tick")
		if err := os.WriteFile(filepath.Join(modDir, "mod.tsx"), []byte(code), 0o644); err != nil {
			return err
		}
		var testBuf strings.Builder
		fmt.Fprintf(&testBuf, "version: 1\nname: %q\nmod: .\n", name)
		if surface != nil && surface.GameVersion != "" {
			fmt.Fprintf(&testBuf, "gameVersion: %q\n", surface.GameVersion)
		}
		fmt.Fprintf(&testBuf, "cases:\n  - name: ticks after five seconds\n    steps:\n      - step:\n          count: 5\n          dt: 1\n    expect:\n      logs:\n        - contains: %q\n", name+" tick")
		if err := os.WriteFile(filepath.Join(modDir, modtest.DefaultTestFile), []byte(testBuf.String()), 0o644); err != nil {
			return err
		}
	}

	// Copy game.d.ts, host *.d.ts, and mod.schema.json from kit (or write built-in game.d.ts).
	if kitDir != "" {
		if err := copyKitTypeFiles(kitDir, modDir); err != nil {
			return err
		}
	} else if !f.contentOnly {
		if err := modding.WriteGameAPIDTS(filepath.Join(modDir, "game.d.ts")); err != nil {
			return err
		}
	}

	readme := fmt.Sprintf("# %s\n\n- Edit `mod.yaml` and `mod.tsx`.\n- Run `go tool game mod check .` to validate.\n- Run `go tool game mod test .` to run `mod.test.yaml`.\n- Run `go tool game mod pack -out %s-0.1.0.zip .` to build a zip archive.\n", name, slug)
	if err := os.WriteFile(filepath.Join(modDir, "README.md"), []byte(readme), 0o644); err != nil {
		return err
	}

	fmt.Fprintf(a.stdout, "created mod %s (%s) in %s\n", manifest.ID, manifest.Name, modDir)
	return nil
}

func copyKitTypeFiles(kitDir, dstDir string) error {
	root, err := os.OpenRoot(kitDir)
	if err != nil {
		return err
	}
	defer root.Close()

	var rels []string
	err = filepath.WalkDir(kitDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if p != kitDir && (strings.HasPrefix(d.Name(), ".") || d.Name() == "sample-mod") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(kitDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !fs.ValidPath(rel) {
			return nil
		}
		if strings.HasSuffix(rel, ".d.ts") || rel == modding.ModSchemaFile {
			rels = append(rels, rel)
		}
		return nil
	})
	if err != nil {
		return err
	}
	slices.Sort(rels)
	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		return err
	}
	defer dstRoot.Close()
	for _, rel := range rels {
		data, err := root.ReadFile(rel)
		if err != nil {
			return err
		}
		if parent := path.Dir(rel); parent != "." && parent != "" {
			if err := dstRoot.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		if err := dstRoot.WriteFile(rel, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func runModCheck(a *app, f modFlags, args []string) error {
	if len(args) > 1 {
		return usagef("check takes at most one mod directory, got %d", len(args))
	}
	modDir := "."
	if len(args) == 1 {
		modDir = args[0]
	}
	_, surface, err := resolveKit(f.kit, modDir, true)
	if err != nil {
		return err
	}
	rep, err := modding.CheckModDir(modDir, modding.CheckOptions{
		Surface:  surface,
		Platform: f.platform,
		ModsDir:  f.modsDir,
	})
	if err != nil {
		return err
	}
	for _, diag := range rep.Diagnostics {
		if diag.Severity == modding.CheckError {
			fmt.Fprintln(a.stderr, diag.String())
		} else {
			fmt.Fprintln(a.stdout, diag.String())
		}
	}
	if !rep.OK() {
		return fmt.Errorf("%d error(s) found in %s", len(rep.Errors()), modDir)
	}
	fmt.Fprintf(a.stdout, "ok: %s %s\n", rep.Manifest.ID, rep.Manifest.Version)
	return nil
}

func runModTest(a *app, f modFlags, args []string) error {
	if len(args) > 1 {
		return usagef("test takes at most one test file or mod directory, got %d", len(args))
	}
	target := "."
	if len(args) == 1 {
		target = args[0]
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}

	var testFiles []string
	var baseDir string
	if info.IsDir() {
		baseDir = target
		entries, err := os.ReadDir(target)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".test.yaml") {
				testFiles = append(testFiles, filepath.Join(target, e.Name()))
			}
		}
		slices.Sort(testFiles)
		if len(testFiles) == 0 {
			return fmt.Errorf("no *.test.yaml files found in %s", target)
		}
	} else {
		baseDir = filepath.Dir(target)
		testFiles = []string{target}
	}

	_, surface, err := resolveKit(f.kit, baseDir, true)
	if err != nil {
		return err
	}

	failed := 0
	for _, tf := range testFiles {
		opts := modtest.RunOptions{
			KitPath: f.kit,
		}
		if surface != nil && f.kit != "" {
			opts.Surface = surface
		}
		rep, err := modtest.RunFile(tf, opts)
		if err != nil {
			return fmt.Errorf("%s: %w", tf, err)
		}
		fmt.Fprint(a.stdout, rep.String())
		if !rep.OK() {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d test suite(s) failed", failed)
	}
	return nil
}

func runModPack(a *app, f modFlags, args []string) error {
	if len(args) > 1 {
		return usagef("pack takes at most one mod directory, got %d", len(args))
	}
	modDir := "."
	if len(args) == 1 {
		modDir = args[0]
	}

	_, surface, err := resolveKit(f.kit, modDir, true)
	if err != nil {
		return err
	}
	rep, err := modding.CheckModDir(modDir, modding.CheckOptions{Surface: surface})
	if err != nil {
		return err
	}
	for _, diag := range rep.Diagnostics {
		if diag.Severity == modding.CheckError {
			fmt.Fprintln(a.stderr, diag.String())
		}
	}
	if !rep.OK() {
		return fmt.Errorf("cannot pack %s: %d validation error(s)", modDir, len(rep.Errors()))
	}

	outPath := strings.TrimSpace(f.out)
	if outPath == "" {
		outPath = sanitizeSlug(rep.Manifest.ID) + "-" + rep.Manifest.Version + ".zip"
	}
	var packOpts modding.PackOptions
	if keyPath := strings.TrimSpace(f.sign); keyPath != "" {
		if pathInsideDir(modDir, keyPath) {
			return fmt.Errorf("signing key %q cannot be inside mod directory %q", keyPath, modDir)
		}
		keyData, err := os.ReadFile(keyPath)
		if err != nil {
			return fmt.Errorf("read signing key %s: %w", keyPath, err)
		}
		priv, err := modding.ParsePrivateKey(keyData)
		if err != nil {
			return fmt.Errorf("parse signing key %s: %w", keyPath, err)
		}
		packOpts.PrivateKey = priv
	}
	if err := modding.PackDirWithOptions(modDir, outPath, packOpts); err != nil {
		return err
	}
	if len(packOpts.PrivateKey) != 0 {
		fmt.Fprintf(a.stdout, "packed and signed %s (%s %s)\n", outPath, rep.Manifest.ID, rep.Manifest.Version)
	} else {
		fmt.Fprintf(a.stdout, "packed %s (%s %s)\n", outPath, rep.Manifest.ID, rep.Manifest.Version)
	}
	return nil
}

func pathInsideDir(dir, target string) bool {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	if rel, err := filepath.Rel(absDir, absTarget); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	if realDir, err := filepath.EvalSymlinks(absDir); err == nil {
		if realTarget, err := filepath.EvalSymlinks(absTarget); err == nil {
			if rel, err := filepath.Rel(realDir, realTarget); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		} else if realParent, err := filepath.EvalSymlinks(filepath.Dir(absTarget)); err == nil {
			resolved := filepath.Join(realParent, filepath.Base(absTarget))
			if rel, err := filepath.Rel(realDir, resolved); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

func runModRun(a *app, f modFlags, args []string) error {
	if len(args) != 2 {
		return usagef("run requires <game> <mod-dir>, got %d arguments", len(args))
	}
	gameTarget, modDir := args[0], args[1]

	absModDir, err := filepath.Abs(modDir)
	if err != nil {
		return err
	}
	if !f.noCheck {
		_, surface, err := resolveKit(f.kit, absModDir, true)
		if err != nil {
			return err
		}
		rep, err := modding.CheckModDir(absModDir, modding.CheckOptions{Surface: surface})
		if err != nil {
			return err
		}
		for _, diag := range rep.Diagnostics {
			if diag.Severity == modding.CheckError {
				fmt.Fprintln(a.stderr, diag.String())
			}
		}
		if !rep.OK() {
			return fmt.Errorf("mod check failed with %d error(s); fix them or pass -no-check", len(rep.Errors()))
		}
	}

	env := []string{modding.EnvModDevDir + "=" + absModDir}
	if f.watch {
		env = append(env, modding.EnvModDevWatch+"=1")
	}

	info, err := os.Stat(gameTarget)
	if err != nil {
		return err
	}

	// macOS .app bundle: resolve Contents/MacOS/<exe>.
	if info.IsDir() && runtime.GOOS == "darwin" && strings.HasSuffix(gameTarget, ".app") {
		execPath, err := macAppExecutable(gameTarget)
		if err != nil {
			return err
		}
		return a.execCmd(execPath, nil, env, a.stdout, a.stderr)
	}

	// Game project directory (contains go.mod or game.yaml).
	if info.IsDir() {
		if _, err := os.Stat(filepath.Join(gameTarget, "go.mod")); err == nil {
			return a.goRunEnv(gameTarget, env, []string{"run", "."}, a.stdout, a.stderr)
		}
		if _, err := os.Stat(filepath.Join(gameTarget, project.FileName)); err == nil {
			return a.nsgoEnv(env, []string{"dev", gameTarget}, a.stdout, a.stderr)
		}
		return fmt.Errorf("%s is a directory without go.mod or %s", gameTarget, project.FileName)
	}

	// Direct game executable binary.
	absGame, err := filepath.Abs(gameTarget)
	if err != nil {
		return err
	}
	return a.execCmd(absGame, nil, env, a.stdout, a.stderr)
}

func macAppExecutable(appBundle string) (string, error) {
	macOSDir := filepath.Join(appBundle, "Contents", "MacOS")
	entries, err := os.ReadDir(macOSDir)
	if err != nil {
		return "", err
	}
	var fallback string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		candidate := filepath.Join(macOSDir, e.Name())
		if info, err := e.Info(); err == nil && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
		if fallback == "" {
			fallback = candidate
		}
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", fmt.Errorf("no executable found in %s", macOSDir)
}

// resolveKit loads an explicit -kit path, or auto-detects modkit.yaml beside or
// above modDir when autoDetect is true. Returns (kitDir, surface, err).
func resolveKit(explicit, modDir string, autoDetect bool) (string, *modding.Surface, error) {
	if strings.TrimSpace(explicit) != "" {
		s, err := modtest.LoadSurfacePath(explicit)
		if err != nil {
			return "", nil, err
		}
		kitDir := explicit
		if info, err := os.Stat(explicit); err == nil && !info.IsDir() {
			kitDir = filepath.Dir(explicit)
		}
		return kitDir, &s, nil
	}
	if !autoDetect {
		// Still probe parent directory for mod new when run inside a kit.
		parent := filepath.Dir(filepath.Clean(modDir))
		if _, err := os.Stat(filepath.Join(parent, modding.KitManifestFile)); err == nil {
			if s, err := modtest.LoadSurfacePath(parent); err == nil {
				return parent, &s, nil
			}
		}
		return "", nil, nil
	}
	absMod, err := filepath.Abs(modDir)
	if err != nil {
		return "", nil, nil
	}
	for _, candidate := range []string{absMod, filepath.Dir(absMod)} {
		if _, err := os.Stat(filepath.Join(candidate, modding.KitManifestFile)); err == nil {
			s, err := modtest.LoadSurfacePath(candidate)
			if err != nil {
				return "", nil, err
			}
			return candidate, &s, nil
		}
	}
	return "", nil, nil
}

func sanitizeSlug(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "mod"
	}
	return out
}

func titleFromSlug(slug string) string {
	parts := strings.Split(slug, "-")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}
