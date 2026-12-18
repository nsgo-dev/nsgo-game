package assetcheck

import (
	"bytes"
	"errors"
	"go/parser"
	"go/token"
	"image"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/l10nkeys"
	"github.com/nsgo-dev/nsgo-game/internal/screenbind"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"go.yaml.in/yaml/v3"
)

type localeTableFile struct {
	path    string
	projRel string
	data    []byte
	table   *l10n.StringTable
}

type projectLocales struct {
	strings map[string]map[string]string
	plurals map[string]map[string]l10n.PluralForms
	files   []*localeTableFile
}

// loadLocaleTables discovers and parses every l10n YAML string table in the scanned directory, grouped by project root.
func (c *checker) loadLocaleTables(yamlFiles []string) {
	c.localeTables = make(map[string]*projectLocales)
	for _, p := range yamlFiles {
		data, err := fs.ReadFile(c.fsys, p)
		if err != nil {
			continue
		}
		if !looksLikeStringTable(data) {
			continue
		}
		tbl, err := l10n.ParseYAML(data)
		if err != nil {
			c.yamlError(p, data, err)
			continue
		}
		if unused := l10n.CheckStringTablePlurals(tbl); len(unused) > 0 {
			var root yaml.Node
			_ = yaml.Unmarshal(data, &root)
			lines := yamlLineCount(data)
			for _, u := range unused {
				line := min(yamlLine(&root, []string{"plurals", u.Key, u.Category.String()}), lines)
				c.problem(p, line, "plural %q (locale %q): CLDR category %q is never selected for integer counts", u.Key, u.Locale, u.Category)
			}
		}
		proj := c.projectRoot(path.Dir(p))
		projRel := p
		if proj != "." {
			projRel = strings.TrimPrefix(p, proj+"/")
		}
		pl := c.localeTables[proj]
		if pl == nil {
			pl = &projectLocales{
				strings: make(map[string]map[string]string),
				plurals: make(map[string]map[string]l10n.PluralForms),
			}
			c.localeTables[proj] = pl
		}
		pl.files = append(pl.files, &localeTableFile{
			path:    p,
			projRel: projRel,
			data:    data,
			table:   tbl,
		})
		if pl.strings[tbl.Locale] == nil {
			pl.strings[tbl.Locale] = make(map[string]string)
		}
		for k, v := range tbl.Strings {
			pl.strings[tbl.Locale][k] = v
		}
		if len(tbl.Plurals) > 0 {
			if pl.plurals[tbl.Locale] == nil {
				pl.plurals[tbl.Locale] = make(map[string]l10n.PluralForms)
			}
			for k, v := range tbl.Plurals {
				pl.plurals[tbl.Locale][k] = v
			}
		}
	}
	c.checkLocaleMessages()
}

// checkL10nCodeAndSceneKeys reports localization keys used in Go source
// (Localizer.T, Localizer.Plural, Localizer.Format, Catalog.T/Plural/Format)
// and scene component text-key properties that are absent from the project's
// YAML string tables. Projects with no YAML string tables are skipped.
func (c *checker) checkL10nCodeAndSceneKeys(goFiles, sceneFiles []string) {
	if len(c.localeTables) == 0 {
		return
	}
	goByRoot := make(map[string][]string)
	for _, p := range goFiles {
		proj := c.projectRoot(path.Dir(p))
		if pl := c.localeTables[proj]; pl != nil && len(pl.files) > 0 {
			goByRoot[proj] = append(goByRoot[proj], p)
		}
	}
	scenesByRoot := make(map[string][]string)
	for _, p := range sceneFiles {
		proj := c.projectRoot(path.Dir(p))
		if pl := c.localeTables[proj]; pl != nil && len(pl.files) > 0 {
			scenesByRoot[proj] = append(scenesByRoot[proj], p)
		}
	}
	for proj, pl := range c.localeTables {
		if len(pl.files) == 0 {
			continue
		}
		defined := make(map[string]bool)
		for _, m := range pl.strings {
			for k := range m {
				defined[k] = true
			}
		}
		for _, m := range pl.plurals {
			for k := range m {
				defined[k] = true
			}
		}
		if files := goByRoot[proj]; len(files) > 0 {
			if usages, err := l10nkeys.ScanGoFiles(c.fsys, files); err == nil {
				for _, u := range usages {
					if !defined[u.Key] {
						c.problemAt(u.File, u.Line, u.Column, "localization key %q (%s): not found in localization tables", u.Key, u.Detail)
					}
				}
			}
		}
		for _, sp := range scenesByRoot[proj] {
			data, err := fs.ReadFile(c.fsys, sp)
			if err != nil {
				continue
			}
			for _, u := range l10nkeys.ScanSceneFile(sp, data) {
				if !defined[u.Key] {
					c.problemAt(u.File, u.Line, u.Column, "localization key %q (%s): not found in localization tables", u.Key, u.Detail)
				}
			}
		}
	}
}

// checkLocaleMessages reports cross-locale placeholder style mismatches,
// missing or extra placeholders and select branch keys relative to the base
// locale, and broken or cyclic {@key} references across a project's tables.
func (c *checker) checkLocaleMessages() {
	for _, pl := range c.localeTables {
		if len(pl.files) == 0 {
			continue
		}
		tables := make([]*l10n.StringTable, 0, len(pl.files))
		for _, f := range pl.files {
			tables = append(tables, f.table)
		}
		styleMismatches := l10n.CheckPlaceholderStyles(tables...)
		msgMismatches := l10n.CheckMessages(tables...)
		refIssues := l10n.CheckMessageRefs(tables...)
		if len(styleMismatches) == 0 && len(msgMismatches) == 0 && len(refIssues) == 0 {
			continue
		}
		type parsedFile struct {
			file  *localeTableFile
			root  yaml.Node
			lines int
		}
		parsed := make([]parsedFile, len(pl.files))
		for i, f := range pl.files {
			var root yaml.Node
			_ = yaml.Unmarshal(f.data, &root)
			parsed[i] = parsedFile{file: f, root: root, lines: yamlLineCount(f.data)}
		}
		findLocation := func(locale, key string, isPlural bool, cat string) (string, int) {
			for i := len(parsed) - 1; i >= 0; i-- {
				pf := parsed[i]
				if pf.file.table.Locale != locale {
					continue
				}
				if isPlural {
					if _, ok := pf.file.table.Plurals[key]; ok {
						steps := []string{"plurals", key}
						if cat != "" {
							steps = append(steps, cat)
						}
						line := min(yamlLine(&pf.root, steps), pf.lines)
						return pf.file.path, line
					}
				} else {
					if _, ok := pf.file.table.Strings[key]; ok {
						line := min(yamlLine(&pf.root, []string{"strings", key}), pf.lines)
						return pf.file.path, line
					}
				}
			}
			return pl.files[0].path, 0
		}
		for _, m := range styleMismatches {
			p, line := findLocation(m.Locale, m.Key, m.IsPlural, m.PluralCategory.String())
			if m.IsPlural {
				c.problem(p, line, "plural %q form %q (locale %q): placeholder %q uses style %q, want %q (from locale %q)",
					m.Key, m.PluralCategory, m.Locale, m.Placeholder, l10n.DisplayStyle(m.Style), l10n.DisplayStyle(m.BaseStyle), m.BaseLocale)
			} else {
				c.problem(p, line, "string %q (locale %q): placeholder %q uses style %q, want %q (from locale %q)",
					m.Key, m.Locale, m.Placeholder, l10n.DisplayStyle(m.Style), l10n.DisplayStyle(m.BaseStyle), m.BaseLocale)
			}
		}
		for _, m := range msgMismatches {
			p, line := findLocation(m.Locale, m.Key, m.IsPlural, "")
			kindWord := "string"
			if m.IsPlural {
				kindWord = "plural"
			}
			switch m.Kind {
			case l10n.MismatchMissingPlaceholder:
				c.problem(p, line, "%s %q (locale %q): missing placeholder %q (present in locale %q)",
					kindWord, m.Key, m.Locale, m.Placeholder, m.BaseLocale)
			case l10n.MismatchExtraPlaceholder:
				c.problem(p, line, "%s %q (locale %q): extra placeholder %q (not in locale %q)",
					kindWord, m.Key, m.Locale, m.Placeholder, m.BaseLocale)
			case l10n.MismatchMissingSelectKey:
				c.problem(p, line, "%s %q (locale %q): select %q is missing key %q (present in locale %q)",
					kindWord, m.Key, m.Locale, m.Placeholder, m.SelectKey, m.BaseLocale)
			case l10n.MismatchExtraSelectKey:
				c.problem(p, line, "%s %q (locale %q): select %q has extra key %q (not in locale %q)",
					kindWord, m.Key, m.Locale, m.Placeholder, m.SelectKey, m.BaseLocale)
			}
		}
		for _, ri := range refIssues {
			p, line := findLocation(ri.Locale, ri.Key, ri.IsPlural, "")
			kindWord := "string"
			if ri.IsPlural {
				kindWord = "plural"
			}
			switch ri.Kind {
			case l10n.RefIssueMissingTarget:
				c.problem(p, line, "%s %q (locale %q): references unknown key %q",
					kindWord, ri.Key, ri.Locale, ri.Target)
			case l10n.RefIssueCycle:
				c.problem(p, line, "%s %q (locale %q): cyclic message reference %s",
					kindWord, ri.Key, ri.Locale, strings.Join(ri.Cycle, " -> "))
			}
		}
	}
}

// looksLikeStringTable checks whether data is a YAML mapping holding version + locale and only keys of l10n.StringTable.
func looksLikeStringTable(data []byte) bool {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return false
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return false
	}
	hasVersion, hasLocale, hasEntries := false, false, false
	for i := 0; i+1 < len(doc.Content); i += 2 {
		k, v := doc.Content[i].Value, doc.Content[i+1]
		switch k {
		case "version":
			if v.Kind != yaml.ScalarNode {
				return false
			}
			hasVersion = true
		case "locale":
			if v.Kind != yaml.ScalarNode || v.Value == "" {
				return false
			}
			hasLocale = true
		case "strings", "plurals":
			if v.Kind == yaml.MappingNode {
				hasEntries = true
			}
		default:
			return false
		}
	}
	return hasVersion && hasLocale && hasEntries
}

// screenActions returns nil when there is no valid game.yaml to check against.
func (c *checker) screenActions(root string) map[string]bool {
	if names, ok := c.actionsByRoot[root]; ok {
		return names
	}
	if c.actionsByRoot == nil {
		c.actionsByRoot = make(map[string]map[string]bool)
	}
	c.actionsByRoot[root] = nil
	data, err := fs.ReadFile(c.fsys, path.Join(root, project.FileName))
	if err != nil {
		return nil
	}
	cfg, err := project.Parse(data)
	if err != nil {
		// checkRefs reports invalid project files.
		return nil
	}
	names := make(map[string]bool)
	if cfg.Input != nil {
		for _, action := range cfg.Input.Actions {
			names[action.Name] = true
		}
	}
	c.actionsByRoot[root] = names
	return names
}

// checkScreen checks the *.screen.yaml file at p:
//   - parses and validates the file with gameui.ParseScreen;
//   - verifies prompt and action bar actions are declared in game.yaml;
//   - verifies every sprite path exists and decodes (and that spriteFrame exists when sprite points to a sprite atlas);
//   - runs gameui.CheckScreen for touch area size (< 44 pt), localized text overflow across reference device sizes
//     (landscape and portrait unless narrowed by orientation), missing localization keys, text contrast (< 4.5:1),
//     nodes extending outside the safe area, and desktop hidden title-bar overlap, reporting each problem with its file, line, and node.
func (c *checker) checkScreen(p string) {
	c.report.Screens++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	doc, err := gameui.ParseScreen(data)
	if err != nil {
		c.yamlError(p, data, err)
		return
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		c.yamlError(p, data, err)
		return
	}
	lines := yamlLineCount(data)
	proj := c.projectRoot(path.Dir(p))

	checkAction := func(n gameui.ScreenNodeDoc, action string, fieldPath []string) {
		if names := c.screenActions(proj); names != nil && !names[action] {
			line := min(yamlLine(&root, fieldPath), lines)
			c.problem(p, line, "node %q: input action %q is not declared in game.yaml input.actions", n.ID, action)
		}
	}

	// Collect canvas node docs by ID for state-override validation and animation checks.
	canvasNodes := make(map[string]bool)
	type instanceInfo struct {
		path []string
		node gameui.ScreenNodeDoc
	}
	instances := make(map[string]instanceInfo)
	nodesByID := make(map[string]gameui.ScreenNodeDoc)
	var collectNodes func(nodes []gameui.ScreenNodeDoc)
	collectNodes = func(nodes []gameui.ScreenNodeDoc) {
		for _, n := range nodes {
			nodesByID[n.ID] = n
			if n.Type != gameui.NodeControllerReconnect {
				canvasNodes[n.ID] = true
			}
			if n.Child != nil {
				collectNodes([]gameui.ScreenNodeDoc{*n.Child})
			}
			for _, tab := range n.Tabs {
				if tab.Child != nil {
					collectNodes([]gameui.ScreenNodeDoc{*tab.Child})
				}
			}
			if len(n.Children) > 0 {
				collectNodes(n.Children)
			}
		}
	}
	collectNodes(doc.Nodes)

	checkSpriteRef := func(target gameui.ScreenNodeDoc, spritePath, spriteFrame string, spriteSteps, frameSteps, scaleSteps []string, stateLabel string) {
		if spritePath == "" {
			return
		}
		nodeDesc := "node " + strconv.Quote(target.ID)
		if stateLabel != "" {
			nodeDesc += " (state " + stateLabel + ")"
		}
		spriteLine := min(yamlLine(&root, spriteSteps), lines)
		if strings.EqualFold(path.Ext(spritePath), ".json") {
			resolved, ok := c.fileRef(p, spriteLine, proj, spritePath, "sprite")
			if ok {
				atlas := c.atlases[resolved]
				if spriteFrame != "" {
					if atlas != nil && atlas.frames != nil {
						if !atlas.frames[spriteFrame] {
							frameLine := min(yamlLine(&root, frameSteps), lines)
							c.problem(p, frameLine, "%s: spriteFrame %q is not in atlas %q", nodeDesc, spriteFrame, spritePath)
						} else if target.Type == gameui.NodeImage && target.Scale == gameui.ImageScaleNineSlice && !atlas.slices[spriteFrame] {
							scaleLine := min(yamlLine(&root, scaleSteps), lines)
							c.problem(p, scaleLine, "%s: scale %q requires nine-slice insets, but frame %q in atlas %q has none", nodeDesc, target.Scale, spriteFrame, spritePath)
						}
					}
				} else if target.Type == gameui.NodeImage && target.Scale == gameui.ImageScaleNineSlice {
					scaleLine := min(yamlLine(&root, scaleSteps), lines)
					c.problem(p, scaleLine, "%s: scale %q on atlas %q requires spriteFrame with nine-slice insets", nodeDesc, target.Scale, spritePath)
				}
			}
		} else {
			img := c.imageRef(p, spriteLine, proj, spritePath, "sprite")
			if target.Type == gameui.NodeImage && target.Scale == gameui.ImageScaleNineSlice && img != nil {
				effNode := target
				effNode.Sprite = spritePath
				c.checkImageNineSliceSidecar(p, min(yamlLine(&root, scaleSteps), lines), proj, effNode, img)
			}
		}
	}

	// Check references to input actions, screen fragments, sprite files, and optional atlas frames.
	var checkNodes func(nodes []gameui.ScreenNodeDoc, prefix []string)
	checkNodes = func(nodes []gameui.ScreenNodeDoc, prefix []string) {
		for i, n := range nodes {
			np := make([]string, 0, len(prefix)+1)
			np = append(np, prefix...)
			np = append(np, strconv.Itoa(i))
			if n.Screen != "" {
				instances[n.ID] = instanceInfo{path: slices.Clone(np), node: n}
				screenLine := min(yamlLine(&root, append(slices.Clip(np), "screen")), lines)
				c.fileRef(p, screenLine, proj, n.Screen, "screen")
				for _, targetID := range slices.Sorted(maps.Keys(n.Overrides)) {
					ov := n.Overrides[targetID]
					ovp := append(slices.Clip(np), "overrides", targetID)
					if ov.Sprite != nil && *ov.Sprite != "" {
						spritePath := *ov.Sprite
						spriteLine := min(yamlLine(&root, append(slices.Clip(ovp), "sprite")), lines)
						if strings.EqualFold(path.Ext(spritePath), ".json") {
							resolved, ok := c.fileRef(p, spriteLine, proj, spritePath, "sprite")
							if ok && ov.SpriteFrame != nil && *ov.SpriteFrame != "" {
								atlas := c.atlases[resolved]
								if atlas != nil && atlas.frames != nil && !atlas.frames[*ov.SpriteFrame] {
									frameLine := min(yamlLine(&root, append(slices.Clip(ovp), "spriteFrame")), lines)
									c.problem(p, frameLine, "node %q override %q: spriteFrame %q is not in atlas %q", n.ID, targetID, *ov.SpriteFrame, spritePath)
								}
							}
						} else {
							c.imageRef(p, spriteLine, proj, spritePath, "sprite")
						}
					}
					for _, layer := range []struct {
						field string
						ref   *string
					}{
						{"under", ov.Under},
						{"over", ov.Over},
						{"progress", ov.Progress},
					} {
						if layer.ref != nil && *layer.ref != "" {
							layerLine := min(yamlLine(&root, append(slices.Clip(ovp), layer.field)), lines)
							c.imageRef(p, layerLine, proj, *layer.ref, layer.field)
						}
					}
				}
			}
			if n.Item != "" {
				itemLine := min(yamlLine(&root, append(slices.Clip(np), "item")), lines)
				c.fileRef(p, itemLine, proj, n.Item, "item")
			}
			switch n.Type {
			case gameui.NodePrompt:
				checkAction(n, n.Action, append(np, "action"))
			case gameui.NodeActionBar:
				for j, action := range n.Actions {
					checkAction(n, action, append(np, "actions", strconv.Itoa(j)))
				}
			}
			if n.Sprite != "" {
				checkSpriteRef(n, n.Sprite, n.SpriteFrame, append(np, "sprite"), append(np, "spriteFrame"), append(np, "scale"), "")
			}
			for _, layer := range []struct {
				field string
				ref   string
			}{
				{"under", n.Under},
				{"over", n.Over},
				{"progress", n.Progress},
			} {
				if layer.ref != "" {
					layerLine := min(yamlLine(&root, append(np, layer.field)), lines)
					c.imageRef(p, layerLine, proj, layer.ref, layer.field)
				}
			}
			for _, setName := range slices.Sorted(maps.Keys(n.States)) {
				set := n.States[setName]
				for _, valName := range slices.Sorted(maps.Keys(set.Values)) {
					targets := set.Values[valName]
					stateLabel := n.ID + "." + setName + "=" + valName
					for _, targetID := range slices.Sorted(maps.Keys(targets)) {
						ov := targets[targetID]
						if ov.Sprite == nil && ov.SpriteFrame == nil {
							continue
						}
						target, ok := nodesByID[targetID]
						if !ok {
							continue
						}
						effSprite := target.Sprite
						if ov.Sprite != nil {
							effSprite = *ov.Sprite
						}
						effFrame := target.SpriteFrame
						if ov.SpriteFrame != nil {
							effFrame = *ov.SpriteFrame
						}
						ovBase := make([]string, 0, len(np)+5)
						ovBase = append(ovBase, np...)
						ovBase = append(ovBase, "states", setName, "values", valName, targetID)
						spriteSteps := append(slices.Clone(ovBase), "sprite")
						frameSteps := append(slices.Clone(ovBase), "spriteFrame")
						scaleSteps := spriteSteps
						if ov.Sprite == nil {
							spriteSteps = frameSteps
							scaleSteps = frameSteps
						}
						checkSpriteRef(target, effSprite, effFrame, spriteSteps, frameSteps, scaleSteps, stateLabel)
					}
				}
			}
			if n.Child != nil {
				cp := make([]string, 0, len(np)+1)
				cp = append(cp, np...)
				cp = append(cp, "child")
				checkNodes([]gameui.ScreenNodeDoc{*n.Child}, cp)
			}
			for ti, tab := range n.Tabs {
				if tab.Child != nil {
					tp := make([]string, 0, len(np)+3)
					tp = append(tp, np...)
					tp = append(tp, "tabs", strconv.Itoa(ti), "child")
					checkNodes([]gameui.ScreenNodeDoc{*tab.Child}, tp)
				}
			}
			if len(n.Children) > 0 {
				cp := make([]string, 0, len(np)+1)
				cp = append(cp, np...)
				cp = append(cp, "children")
				checkNodes(n.Children, cp)
			}
		}
	}
	checkNodes(doc.Nodes, []string{"nodes"})

	resolvedDoc := doc
	if doc.RefersToScreens() {
		projectFS := c.fsys
		if proj != "." {
			sub, subErr := fs.Sub(c.fsys, proj)
			if subErr != nil {
				c.problem(p, 0, "%v", subErr)
				return
			}
			projectFS = sub
		}
		res, resErr := gameui.ResolveScreen(doc, projectFS)
		if resErr != nil {
			located := loaderr.Locate(resErr, p, data, "")
			line := 0
			if le, ok := loaderr.As(located); ok {
				line = min(le.Line, lines)
			}
			// If a direct missing fragment file was already reported at this line by fileRef, avoid duplicating it.
			if !(errors.Is(resErr, fs.ErrNotExist) && c.hasProblemAt(p, line)) {
				c.yamlError(p, data, located)
			}
			return
		}
		resolvedDoc = res
		clear(canvasNodes)
		var collectCanvas func(nodes []gameui.ScreenNodeDoc)
		collectCanvas = func(nodes []gameui.ScreenNodeDoc) {
			for i := range nodes {
				if nodes[i].Type != gameui.NodeControllerReconnect {
					canvasNodes[nodes[i].ID] = true
				}
				if nodes[i].Child != nil {
					collectCanvas([]gameui.ScreenNodeDoc{*nodes[i].Child})
				}
				for _, tab := range nodes[i].Tabs {
					if tab.Child != nil {
						collectCanvas([]gameui.ScreenNodeDoc{*tab.Child})
					}
				}
				if len(nodes[i].Children) > 0 {
					collectCanvas(nodes[i].Children)
				}
			}
		}
		collectCanvas(resolvedDoc.Nodes)
	}

	c.checkScreenAnimations(p, proj, resolvedDoc, &root, lines, canvasNodes)

	checkOpts := gameui.ScreenCheckOptions{
		Custom: c.customWidgets,
	}
	if doc.Theme != "" {
		themeLine := min(yamlLine(&root, []string{"theme"}), lines)
		if themePath, ok := c.fileRef(p, themeLine, proj, doc.Theme, "theme"); ok {
			checkOpts.Theme = c.screenTheme(themePath, proj)
		}
	}
	if pl := c.localeTables[proj]; pl != nil {
		checkOpts.Locales = pl.strings
		checkOpts.Plurals = pl.plurals
	}
	for _, issue := range gameui.CheckScreen(resolvedDoc, checkOpts) {
		steps := issue.NodePath
		if instID, relID, ok := strings.Cut(issue.NodeID, "/"); ok {
			if info, found := instances[instID]; found {
				if _, hasOv := info.node.Overrides[relID]; hasOv {
					if len(issue.NodePath) > 0 {
						steps = append(slices.Clip(info.path), "overrides", relID, issue.NodePath[len(issue.NodePath)-1])
					} else {
						steps = append(slices.Clip(info.path), "overrides", relID)
					}
				} else {
					steps = append(slices.Clip(info.path), "screen")
				}
			}
		}
		line := min(yamlLine(&root, steps), lines)
		if issue.Severity == gameui.SeverityWarning {
			c.warning(p, line, "%s", issue.Message)
		} else {
			c.problem(p, line, "%s", issue.Message)
		}
	}
}

func (c *checker) hasProblemAt(file string, line int) bool {
	if line <= 0 {
		return false
	}
	for _, prob := range c.report.Problems {
		if prob.File == file && prob.Line == line {
			return true
		}
	}
	return false
}

func (c *checker) checkImageNineSliceSidecar(screenFile string, scaleLine int, proj string, n gameui.ScreenNodeDoc, img *imageInfo) {
	resolved, err := resolve(proj, n.Sprite)
	if err != nil {
		return
	}
	scPath := importsettings.Path(resolved)
	scData, err := fs.ReadFile(c.fsys, scPath)
	if err != nil {
		c.problem(screenFile, scaleLine, "node %q: scale %q requires nine-slice insets, but %q has no %s sidecar", n.ID, n.Scale, n.Sprite, importsettings.Path(n.Sprite))
		return
	}
	sc, err := importsettings.Parse(scData)
	if err != nil {
		c.yamlError(scPath, scData, err)
		return
	}
	if sc.Image == nil || sc.Image.NineSlice == nil {
		c.problem(screenFile, scaleLine, "node %q: scale %q requires nine-slice insets, but %s sets no image.nineSlice", n.ID, n.Scale, importsettings.Path(n.Sprite))
		return
	}
	if img.sized {
		if err := sc.Image.NineSlice.ValidateBounds(image.Rect(0, 0, img.width, img.height)); err != nil {
			c.yamlError(scPath, scData, err)
		}
	}
}

func (c *checker) checkScreenAnimations(screenFile, proj string, doc *gameui.ScreenDoc, screenRoot *yaml.Node, screenLines int, canvasNodes map[string]bool) {
	if len(doc.Animations) == 0 {
		return
	}
	screenProps := animclip.ScreenProperties()
	for _, name := range slices.Sorted(maps.Keys(doc.Animations)) {
		animPath := doc.Animations[name]
		animLine := min(yamlLine(screenRoot, []string{"animations", name}), screenLines)
		resolved, ok := c.fileRef(screenFile, animLine, proj, animPath, "animation")
		if !ok {
			continue
		}
		clip, clipData, ok := c.loadClipFile(resolved)
		if !ok {
			continue
		}
		var clipRoot yaml.Node
		hasClipRoot := yaml.Unmarshal(clipData, &clipRoot) == nil
		clipLines := yamlLineCount(clipData)
		clipLine := func(steps ...string) int {
			if !hasClipRoot {
				return 0
			}
			return min(yamlLine(&clipRoot, steps), clipLines)
		}
		for i := range clip.Tracks {
			tr := &clip.Tracks[i]
			ti := strconv.Itoa(i)
			if tr.Target == "" {
				c.problem(resolved, clipLine("tracks", ti), "screen %q animation %q: track %d (%q) must name a target screen node id", screenFile, name, i, tr.Property)
			} else if !canvasNodes[tr.Target] {
				c.problem(resolved, clipLine("tracks", ti, "target"), "screen %q animation %q: track %d targets unknown screen node %q", screenFile, name, i, tr.Target)
			}
			prop, err := animclip.LookupProp(screenProps, tr.Property)
			if err != nil {
				c.problem(resolved, clipLine("tracks", ti, "property"), "screen %q animation %q: track %d (target %q): %s", screenFile, name, i, tr.Target, strings.TrimPrefix(err.Error(), "animclip: "))
				continue
			}
			if len(tr.Frames) > 0 {
				c.problem(resolved, clipLine("tracks", ti, "frames"), "screen %q animation %q: track %d (target %q): property %q requires numeric keys, not frame keys", screenFile, name, i, tr.Target, tr.Property)
				continue
			}
			for j, k := range tr.Keys {
				if err := prop.CheckValue(animclip.KeyValue(k.Value)); err != nil {
					c.problem(resolved, clipLine("tracks", ti, "keys", strconv.Itoa(j), "value"), "screen %q animation %q: track %d (target %q) key %d: %s", screenFile, name, i, tr.Target, j, strings.TrimPrefix(err.Error(), "animclip: "))
				}
			}
		}
	}
}

const maxGeneratedScreenBytes = 4 << 20 // 4 MiB safety cap for generated screen binding files

// checkGeneratedScreen checks a Go file carrying screenbind.Header against the *.screen.yaml file named in its // Source: header.
func (c *checker) checkGeneratedScreen(p string) {
	f, err := c.fsys.Open(p)
	if err != nil {
		return
	}
	defer f.Close()

	var prefix [len(screenbind.Header) + 2]byte
	n, err := io.ReadFull(f, prefix[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return
	}
	if !screenbind.HasHeader(prefix[:n]) {
		return
	}

	rest, err := io.ReadAll(io.LimitReader(f, maxGeneratedScreenBytes-int64(n)+1))
	if err != nil {
		c.problem(p, 0, "%v", unwrapPathError(err))
		return
	}
	if int64(n)+int64(len(rest)) > maxGeneratedScreenBytes {
		c.problem(p, 1, "generated screen bindings exceed %d bytes; regenerate with game generate screen", maxGeneratedScreenBytes)
		return
	}
	data := make([]byte, n+len(rest))
	copy(data, prefix[:n])
	copy(data[n:], rest)

	source, ok := screenbind.ParseHeader(data)
	if !ok {
		c.problem(p, 1, "generated screen bindings are missing a %q header; regenerate with game generate screen", screenbind.SourcePrefix+"<path>")
		return
	}
	proj := c.projectRoot(path.Dir(p))
	pkgFile, err := parser.ParseFile(token.NewFileSet(), p, data, parser.PackageClauseOnly)
	if err != nil || pkgFile == nil || pkgFile.Name == nil {
		c.problem(p, 1, "generated screen bindings for %s are not valid Go; regenerate with %q", source, generatedScreenRegenCmd(p, proj, source))
		return
	}
	resolved, err := resolve(proj, source)
	if err != nil {
		c.problem(p, 2, "generated screen bindings reference invalid screen path %q", source)
		return
	}
	normSource, err := screenbind.NormalizeSource(source)
	if err != nil {
		c.problem(p, 2, "generated screen bindings reference invalid screen path %q: %v", source, err)
		return
	}
	regenCmd := generatedScreenRegenCmd(p, proj, normSource)
	if missErr := c.fileMissing(resolved); missErr != nil {
		if errors.Is(missErr, errNotFound) {
			c.problem(p, 2, "generated screen bindings reference missing screen %s%s; remove this file or regenerate with game generate screen", source, c.movedHint(proj, resolved, missErr))
		} else {
			c.problem(p, 2, "generated screen bindings reference screen %s: %v", source, missErr)
		}
		return
	}
	screenData, err := fs.ReadFile(c.fsys, resolved)
	if err != nil {
		c.problem(p, 2, "generated screen bindings reference screen %s: %v", source, unwrapPathError(err))
		return
	}
	doc, err := gameui.ParseScreen(screenData)
	if err != nil {
		if !c.broken[resolved] {
			c.problem(p, 2, "generated screen bindings reference invalid screen %s: %v", source, err)
		}
		return
	}
	want, err := screenbind.Generate(doc, screenbind.Options{
		Package: pkgFile.Name.Name,
		Source:  normSource,
	})
	if err != nil {
		c.problem(p, 1, "generated screen bindings are out of date with %s: %v", source, err)
		return
	}
	got := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		c.problem(p, 1, "generated screen bindings are stale against %s; run %q", source, regenCmd)
	}
}

func generatedScreenRegenCmd(genFile, proj, source string) string {
	genDir := path.Dir(genFile)
	if genDir == proj {
		return "go tool game generate screen " + source
	}
	relDir := genDir
	if proj != "." {
		relDir = strings.TrimPrefix(genDir, proj+"/")
	}
	return "go tool game generate -in " + relDir + " screen " + source
}
