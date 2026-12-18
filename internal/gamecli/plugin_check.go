package gamecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
)

type goListPkg struct {
	ImportPath string   `json:"ImportPath"`
	Name       string   `json:"Name"`
	Deps       []string `json:"Deps"`
	Error      *struct {
		Err string `json:"Err"`
	} `json:"Error"`
}

type pluginProbeRuntime struct {
	Name       string   `json:"name"`
	Module     string   `json:"module"`
	API        int      `json:"api"`
	Components []string `json:"components"`
}

type pluginProbeEditor struct {
	Name       string   `json:"name"`
	Module     string   `json:"module"`
	API        int      `json:"api"`
	Engine     string   `json:"engine"`
	Panels     []string `json:"panels"`
	Tools      []string `json:"tools"`
	Commands   []string `json:"commands"`
	AgentTools []string `json:"agentTools"`
}

type pluginProbeResult struct {
	Runtime *pluginProbeRuntime `json:"runtime,omitempty"`
	Editor  *pluginProbeEditor  `json:"editor,omitempty"`
}

// pluginCheck validates a plugin module directory against its plugin.yaml manifest and compiled entry packages,
// or delegates to game mod check when dir is a script mod directory (mod.yaml without plugin.yaml or go.mod).
func pluginCheck(a *app, dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}

	if !fileExists(filepath.Join(dir, manifest.FileName)) &&
		!fileExists(filepath.Join(dir, "go.mod")) &&
		fileExists(filepath.Join(dir, modding.ManifestFile)) {
		return runModCheck(a, modFlags{}, []string{dir})
	}

	m, err := manifest.ParseFS(os.DirFS(dir), ".")
	if err != nil {
		return err
	}

	var problems []string
	goModPath := readGoModPath(dir)
	if goModPath == "" {
		problems = append(problems, "go.mod: missing or has no module directive")
	} else if goModPath != m.Module {
		problems = append(problems, fmt.Sprintf("plugin.yaml: module %q does not match go.mod module %q", m.Module, goModPath))
	}

	if m.API != gameplugin.APIVersion {
		problems = append(problems, fmt.Sprintf("plugin.yaml: api %d does not match engine API %d", m.API, gameplugin.APIVersion))
	}

	if m.Entries.Runtime == "" && m.Contributes != nil && len(m.Contributes.Components) > 0 {
		problems = append(problems, fmt.Sprintf("plugin.yaml: contributes.components is %v, but entries.runtime is not set", m.Contributes.Components))
	}
	if m.Entries.Editor == "" && m.Contributes != nil {
		if m.Contributes.Editor != nil {
			problems = append(problems, "plugin.yaml: contributes.editor is set, but entries.editor is not set")
		}
		if len(m.Contributes.AgentTools) > 0 {
			problems = append(problems, fmt.Sprintf("plugin.yaml: contributes.agentTools is %v, but entries.editor is not set", m.Contributes.AgentTools))
		}
	}

	if goModPath != "" {
		mods, err := listGoModules(a, dir)
		if err != nil {
			problems = append(problems, fmt.Sprintf("go.mod: %v", err))
		} else {
			modByPath, _ := indexModules(mods, dir)
			if engineMod, ok := modByPath[gameModule]; ok && m.Engine != "" {
				if err := checkModuleConstraint(gameModule, engineMod, m.Engine); err != nil {
					problems = append(problems, fmt.Sprintf("plugin.yaml: engine constraint %q not satisfied: %v", m.Engine, err))
				}
			}
			for _, reqMod := range slices.Sorted(maps.Keys(m.Requires)) {
				constraint := m.Requires[reqMod]
				if dep, ok := modByPath[reqMod]; ok {
					if err := checkModuleConstraint(reqMod, dep, constraint); err != nil {
						problems = append(problems, fmt.Sprintf("plugin.yaml: requires %s (%s) not satisfied: %v", reqMod, constraint, err))
					}
				}
			}
		}
	}

	var runtimeOK, editorOK bool
	var cliToBuild []manifest.CLIEntry
	if goModPath == m.Module {
		entryPkgs := collectEntryPackages(m.Entries)
		pkgByPath, err := listGoPackages(a, dir, entryPkgs)
		if err != nil {
			problems = append(problems, fmt.Sprintf("entries: %v", err))
		} else {
			if m.Entries.Runtime != "" {
				pkg, ok := pkgByPath[m.Entries.Runtime]
				switch {
				case !ok:
					problems = append(problems, fmt.Sprintf("entries.runtime (%s): package not found", m.Entries.Runtime))
				case pkg.Error != nil:
					problems = append(problems, fmt.Sprintf("entries.runtime (%s): %s", m.Entries.Runtime, pkg.Error.Err))
				case pkg.Name == "main":
					problems = append(problems, fmt.Sprintf("entries.runtime (%s): package main cannot be a runtime entry; use a library package", m.Entries.Runtime))
				default:
					for _, dep := range pkg.Deps {
						if dep == editorPkgPath || strings.HasPrefix(dep, editorPkgPath+"/") {
							problems = append(problems, fmt.Sprintf("entries.runtime (%s): imports %s; runtime entries must not import the editor", m.Entries.Runtime, dep))
							break
						}
					}
					runtimeOK = true
				}
			}
			if m.Entries.Editor != "" {
				pkg, ok := pkgByPath[m.Entries.Editor]
				switch {
				case !ok:
					problems = append(problems, fmt.Sprintf("entries.editor (%s): package not found", m.Entries.Editor))
				case pkg.Error != nil:
					problems = append(problems, fmt.Sprintf("entries.editor (%s): %s", m.Entries.Editor, pkg.Error.Err))
				case pkg.Name == "main":
					problems = append(problems, fmt.Sprintf("entries.editor (%s): package main cannot be an editor entry; use a library package", m.Entries.Editor))
				default:
					editorOK = true
				}
			}
			for _, cli := range m.Entries.CLI {
				pkg, ok := pkgByPath[cli.Package]
				switch {
				case !ok:
					problems = append(problems, fmt.Sprintf("entries.cli[%q] (%s): package not found", cli.Name, cli.Package))
				case pkg.Error != nil:
					problems = append(problems, fmt.Sprintf("entries.cli[%q] (%s): %s", cli.Name, cli.Package, pkg.Error.Err))
				case pkg.Name != "main":
					problems = append(problems, fmt.Sprintf("entries.cli[%q] (%s): package %q must be package main", cli.Name, cli.Package, pkg.Name))
				default:
					cliToBuild = append(cliToBuild, cli)
				}
			}
		}
	}

	if len(cliToBuild) > 0 || runtimeOK || editorOK {
		tmpDir, err := os.MkdirTemp("", "nsgo-game-plugin-check-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmpDir)

		for i, cli := range cliToBuild {
			binPath := filepath.Join(tmpDir, "cli-"+strconv.Itoa(i))
			var stdout, stderr bytes.Buffer
			if err := a.goRun(dir, []string{"build", "-o", binPath, cli.Package}, &stdout, &stderr); err != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg != "" {
					problems = append(problems, fmt.Sprintf("entries.cli[%q] (%s): build failed: %s", cli.Name, cli.Package, msg))
				} else {
					problems = append(problems, fmt.Sprintf("entries.cli[%q] (%s): build failed: %v", cli.Name, cli.Package, err))
				}
			}
		}

		if runtimeOK || editorOK {
			rtPath, edPath := "", ""
			if runtimeOK {
				rtPath = m.Entries.Runtime
			}
			if editorOK {
				edPath = m.Entries.Editor
			}
			probeSrc, err := renderPluginCheckProbe(rtPath, edPath)
			if err != nil {
				return err
			}
			probePath := filepath.Join(tmpDir, "main.go")
			resultPath := filepath.Join(tmpDir, "result.json")
			if err := os.WriteFile(probePath, probeSrc, 0o600); err != nil {
				return err
			}
			var stdout, stderr bytes.Buffer
			if err := a.goRun(dir, []string{"run", probePath, resultPath}, &stdout, &stderr); err != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg != "" {
					problems = append(problems, fmt.Sprintf("inspect plugin entries: %s", msg))
				} else {
					problems = append(problems, fmt.Sprintf("inspect plugin entries: %v", err))
				}
			} else {
				raw, err := os.ReadFile(resultPath)
				if err != nil {
					problems = append(problems, fmt.Sprintf("read plugin probe result: %v", err))
				} else {
					var res pluginProbeResult
					if err := json.Unmarshal(raw, &res); err != nil {
						problems = append(problems, fmt.Sprintf("decode plugin probe result: %v", err))
					} else {
						problems = append(problems, compareProbeWithManifest(m, res)...)
					}
				}
			}
		}
	}

	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(a.stderr, p)
		}
		return fmt.Errorf("plugin check: %d problem(s) in %s", len(problems), dir)
	}

	fmt.Fprintf(a.stdout, "ok: %s (%s)\n", m.Name, m.Module)
	return nil
}

func collectEntryPackages(entries manifest.Entries) []string {
	var pkgs []string
	add := func(p string) {
		if p != "" && !slices.Contains(pkgs, p) {
			pkgs = append(pkgs, p)
		}
	}
	add(entries.Runtime)
	add(entries.Editor)
	for _, cli := range entries.CLI {
		add(cli.Package)
	}
	return pkgs
}

func listGoPackages(a *app, dir string, pkgs []string) (map[string]goListPkg, error) {
	if len(pkgs) == 0 {
		return map[string]goListPkg{}, nil
	}
	var stdout, stderr bytes.Buffer
	args := append([]string{"list", "-e", "-json"}, pkgs...)
	if err := a.goRun(dir, args, &stdout, &stderr); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("go list -e -json: %w: %s", err, msg)
		}
		return nil, fmt.Errorf("go list -e -json: %w", err)
	}
	dec := json.NewDecoder(&stdout)
	byPath := make(map[string]goListPkg, len(pkgs))
	for {
		var p goListPkg
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse go list -e -json output: %w", err)
		}
		if p.ImportPath != "" {
			byPath[p.ImportPath] = p
		}
	}
	return byPath, nil
}

func renderPluginCheckProbe(runtimePkg, editorPkg string) ([]byte, error) {
	var b strings.Builder
	b.WriteString("package main\n\nimport (\n")
	b.WriteString("\t\"encoding/json\"\n")
	b.WriteString("\t\"os\"\n")
	if runtimePkg != "" {
		fmt.Fprintf(&b, "\tgameplugin %q\n", gamePluginPkgPath)
		fmt.Fprintf(&b, "\trtentry %q\n", runtimePkg)
	}
	if editorPkg != "" {
		fmt.Fprintf(&b, "\teditor %q\n", editorPkgPath)
		fmt.Fprintf(&b, "\tedentry %q\n", editorPkg)
	}
	b.WriteString(")\n\n")
	b.WriteString("func main() {\n")
	b.WriteString("\tvar out struct {\n")
	if runtimePkg != "" {
		b.WriteString("\t\tRuntime *struct {\n")
		b.WriteString("\t\t\tName       string   `json:\"name\"`\n")
		b.WriteString("\t\t\tModule     string   `json:\"module\"`\n")
		b.WriteString("\t\t\tAPI        int      `json:\"api\"`\n")
		b.WriteString("\t\t\tComponents []string `json:\"components\"`\n")
		b.WriteString("\t\t} `json:\"runtime,omitempty\"`\n")
	}
	if editorPkg != "" {
		b.WriteString("\t\tEditor *struct {\n")
		b.WriteString("\t\t\tName       string   `json:\"name\"`\n")
		b.WriteString("\t\t\tModule     string   `json:\"module\"`\n")
		b.WriteString("\t\t\tAPI        int      `json:\"api\"`\n")
		b.WriteString("\t\t\tEngine     string   `json:\"engine\"`\n")
		b.WriteString("\t\t\tPanels     []string `json:\"panels\"`\n")
		b.WriteString("\t\t\tTools      []string `json:\"tools\"`\n")
		b.WriteString("\t\t\tCommands   []string `json:\"commands\"`\n")
		b.WriteString("\t\t\tAgentTools []string `json:\"agentTools\"`\n")
		b.WriteString("\t\t} `json:\"editor,omitempty\"`\n")
	}
	b.WriteString("\t}\n")
	if runtimePkg != "" {
		b.WriteString("\tvar rt gameplugin.Plugin = rtentry.Plugin()\n")
		b.WriteString("\tcomponents := make([]string, 0, len(rt.Components))\n")
		b.WriteString("\tfor _, c := range rt.Components {\n")
		b.WriteString("\t\tcomponents = append(components, c.Name)\n")
		b.WriteString("\t}\n")
		b.WriteString("\tout.Runtime = &struct {\n")
		b.WriteString("\t\tName       string   `json:\"name\"`\n")
		b.WriteString("\t\tModule     string   `json:\"module\"`\n")
		b.WriteString("\t\tAPI        int      `json:\"api\"`\n")
		b.WriteString("\t\tComponents []string `json:\"components\"`\n")
		b.WriteString("\t}{Name: rt.Name, Module: rt.Module, API: rt.API, Components: components}\n")
	}
	if editorPkg != "" {
		b.WriteString("\tvar ed editor.Plugin = edentry.Plugin()\n")
		b.WriteString("\tvar panels, tools, commands, agentTools []string\n")
		b.WriteString("\tfor _, panel := range ed.Panels {\n")
		b.WriteString("\t\tpanels = append(panels, panel.ID)\n")
		b.WriteString("\t}\n")
		b.WriteString("\tfor _, tool := range ed.Tools {\n")
		b.WriteString("\t\ttools = append(tools, tool.ID)\n")
		b.WriteString("\t}\n")
		b.WriteString("\tfor _, c := range ed.Commands {\n")
		b.WriteString("\t\tcommands = append(commands, c.ID)\n")
		b.WriteString("\t\tif c.Action != \"\" {\n")
		b.WriteString("\t\t\tagentTools = append(agentTools, \"plugin.\"+ed.Name+\".\"+c.ID)\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t}\n")
		b.WriteString("\tfor _, c := range ed.ContextActions {\n")
		b.WriteString("\t\tagentTools = append(agentTools, \"plugin.\"+ed.Name+\".\"+c.ID)\n")
		b.WriteString("\t}\n")
		b.WriteString("\tfor _, t := range ed.AgentTools {\n")
		b.WriteString("\t\tagentTools = append(agentTools, \"plugin.\"+ed.Name+\".\"+t.Name)\n")
		b.WriteString("\t}\n")
		b.WriteString("\tout.Editor = &struct {\n")
		b.WriteString("\t\tName       string   `json:\"name\"`\n")
		b.WriteString("\t\tModule     string   `json:\"module\"`\n")
		b.WriteString("\t\tAPI        int      `json:\"api\"`\n")
		b.WriteString("\t\tEngine     string   `json:\"engine\"`\n")
		b.WriteString("\t\tPanels     []string `json:\"panels\"`\n")
		b.WriteString("\t\tTools      []string `json:\"tools\"`\n")
		b.WriteString("\t\tCommands   []string `json:\"commands\"`\n")
		b.WriteString("\t\tAgentTools []string `json:\"agentTools\"`\n")
		b.WriteString("\t}{Name: ed.Name, Module: ed.Module, API: ed.API, Engine: ed.Engine, Panels: panels, Tools: tools, Commands: commands, AgentTools: agentTools}\n")
	}
	b.WriteString("\tdata, err := json.Marshal(out)\n")
	b.WriteString("\tif err != nil {\n\t\tpanic(err)\n\t}\n")
	b.WriteString("\tif err := os.WriteFile(os.Args[1], data, 0o600); err != nil {\n\t\tpanic(err)\n\t}\n")
	b.WriteString("}\n")
	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return nil, fmt.Errorf("format plugin check probe: %w", err)
	}
	return formatted, nil
}

func compareProbeWithManifest(m manifest.Manifest, res pluginProbeResult) []string {
	var probs []string
	var listedComponents, listedAgentTools []string
	var listedEditor manifest.EditorContributes
	if c := m.Contributes; c != nil {
		listedComponents = c.Components
		listedAgentTools = c.AgentTools
		if c.Editor != nil {
			listedEditor = *c.Editor
		}
	}

	if rt := res.Runtime; rt != nil {
		if rt.Name != m.Name {
			probs = append(probs, fmt.Sprintf("entries.runtime: Plugin().Name is %q, plugin.yaml name is %q", rt.Name, m.Name))
		}
		if rt.Module != m.Module {
			probs = append(probs, fmt.Sprintf("entries.runtime: Plugin().Module is %q, plugin.yaml module is %q", rt.Module, m.Module))
		}
		if rt.API != m.API {
			probs = append(probs, fmt.Sprintf("entries.runtime: Plugin().API is %d, plugin.yaml api is %d", rt.API, m.API))
		}
		probs = append(probs, compareContributeList("contributes.components", listedComponents, rt.Components)...)
	}

	if ed := res.Editor; ed != nil {
		if ed.Name != m.Name {
			probs = append(probs, fmt.Sprintf("entries.editor: Plugin().Name is %q, plugin.yaml name is %q", ed.Name, m.Name))
		}
		if ed.Module != m.Module {
			probs = append(probs, fmt.Sprintf("entries.editor: Plugin().Module is %q, plugin.yaml module is %q", ed.Module, m.Module))
		}
		if ed.API != m.API {
			probs = append(probs, fmt.Sprintf("entries.editor: Plugin().API is %d, plugin.yaml api is %d", ed.API, m.API))
		}
		if ed.Engine != "" && ed.Engine != m.Engine {
			probs = append(probs, fmt.Sprintf("entries.editor: Plugin().Engine is %q, plugin.yaml engine is %q", ed.Engine, m.Engine))
		}
		probs = append(probs, compareContributeList("contributes.editor.panels", listedEditor.Panels, ed.Panels)...)
		probs = append(probs, compareContributeList("contributes.editor.tools", listedEditor.Tools, ed.Tools)...)
		probs = append(probs, compareContributeList("contributes.editor.commands", listedEditor.Commands, ed.Commands)...)
		probs = append(probs, compareContributeList("contributes.agentTools", listedAgentTools, ed.AgentTools)...)
	}
	return probs
}

func compareContributeList(field string, listed, code []string) []string {
	sortedListed := slices.Clone(listed)
	slices.Sort(sortedListed)
	sortedCode := slices.Clone(code)
	slices.Sort(sortedCode)
	var probs []string
	for i := 1; i < len(sortedCode); i++ {
		if sortedCode[i] == sortedCode[i-1] {
			probs = append(probs, fmt.Sprintf("%s: code registers duplicate %q", field, sortedCode[i]))
		}
	}
	if !slices.Equal(sortedListed, sortedCode) {
		probs = append(probs, fmt.Sprintf("plugin.yaml %s = %v, code registers %v", field, sortedListed, sortedCode))
	}
	return probs
}
