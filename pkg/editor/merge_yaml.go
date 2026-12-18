package editor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/yamlmerge"
	_ "github.com/nsgo-dev/nsgo-game/internal/yamlmerge/allformats"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

// YAMLMergeConflictSessionConfig configures OpenYAMLMergeConflictSession for non-scene
// canonical keyed YAML files (prefabs, screens, data tables, string tables, state machines,
// cutscenes, tilesets, materials, and game.yaml).
type YAMLMergeConflictSessionConfig struct {
	RepoDir     string
	FilePath    string
	ProjectName string
	FileName    string
	Operation   MergeOperation
	Mine        MergeSideMeta
	Theirs      MergeSideMeta
	BaseYAML    []byte
	MineYAML    []byte
	TheirsYAML  []byte
}

// isMergeableYAMLFile reports whether relPath is a scene file or a canonical keyed YAML file
// that the editor's Merge Conflict screen can open and resolve structurally.
func isMergeableYAMLFile(proj *project.File, relPath string) bool {
	if isProjectScene(proj, relPath) {
		return true
	}
	clean := path.Clean(strings.ReplaceAll(relPath, `\`, "/"))
	if clean == "" || clean == "." || path.Base(clean) == refs.IndexFileName {
		return false
	}
	return yamlmerge.IsRegisteredPath(clean)
}

func isSceneFilePath(proj *project.File, relPath string) bool {
	if isProjectScene(proj, relPath) {
		return true
	}
	lower := strings.ToLower(relPath)
	return strings.HasSuffix(lower, ".scene.yaml") || strings.HasSuffix(lower, ".scene.yml")
}

// OpenYAMLMergeConflictSession opens the Merge Conflict screen for a keyed YAML file
// (such as a prefab, screen, data table, string table, state machine, cutscene, tileset,
// material, or game.yaml) from its three YAML byte snapshots.
func (e *Editor) OpenYAMLMergeConflictSession(cfg YAMLMergeConflictSessionConfig) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.Playing() {
		return ErrPlaying
	}
	if len(bytes.TrimSpace(cfg.MineYAML)) == 0 || len(bytes.TrimSpace(cfg.TheirsYAML)) == 0 {
		return errors.New("editor: keyed YAML merge conflict session requires non-empty MineYAML and TheirsYAML")
	}
	res, err := yamlmerge.Merge(cfg.BaseYAML, cfg.MineYAML, cfg.TheirsYAML, cfg.FilePath)
	if err != nil {
		return fmt.Errorf("editor: merge YAML %s: %w", cfg.FilePath, err)
	}
	if !res.HasConflicts() {
		return errors.New("editor: file merges cleanly with no conflicts")
	}
	e.CloseAskInPlace()

	op := cfg.Operation
	if op == "" {
		op = MergeOperationMerge
	}
	mineMeta := cfg.Mine
	if mineMeta.Branch == "" {
		mineMeta.Branch = "HEAD"
	}
	if mineMeta.Label == "" {
		mineMeta.Label = defaultMineSideLabel(op)
	}
	theirsMeta := cfg.Theirs
	if theirsMeta.Branch == "" {
		switch op {
		case MergeOperationRebase:
			theirsMeta.Branch = "upstream"
		case MergeOperationStash:
			theirsMeta.Branch = "stash"
		default:
			theirsMeta.Branch = "theirs"
		}
	}
	if theirsMeta.Label == "" {
		theirsMeta.Label = defaultTheirsSideLabel(op, theirsMeta)
	}

	fileName := cfg.FileName
	if fileName == "" {
		if cfg.FilePath != "" {
			fileName = path.Base(strings.ReplaceAll(cfg.FilePath, `\`, "/"))
		} else {
			fileName = nonEmpty(res.FormatName, "document") + ".yaml"
		}
	}
	projName := cfg.ProjectName
	if projName == "" {
		switch {
		case e.Project != nil && e.Project.Name != "":
			projName = e.Project.Name
		case cfg.RepoDir != "":
			projName = filepath.Base(cfg.RepoDir)
		default:
			projName = "project"
		}
	}

	autoMerged := buildYAMLAutoMergedItems(res, op)
	items := groupYAMLConflictItems(res, mineMeta, theirsMeta)

	ctx := context.Background()
	for i := range items {
		sug, source := e.computeYAMLMergeSuggestion(ctx, cfg.FilePath, res, items[i], mineMeta, theirsMeta, autoMerged)
		items[i].Agent = MergeOption{
			Choice:    MergeChoiceAgent,
			Title:     mergeSuggestionTitle(source),
			Source:    source,
			Meta:      sug.Meta,
			YAML:      sug.YAML,
			Reason:    sug.Reason,
			Deleted:   sug.Deleted,
			fieldSide: mapsCloneChoice(sug.FieldSide),
			yamlSide:  sug.yamlSide,
		}
	}

	focusedID := ""
	if len(items) > 0 {
		focusedID = items[0].ID
	}

	sess := &MergeConflictSession{
		RepoDir:         cfg.RepoDir,
		ScenePath:       cfg.FilePath,
		ProjectName:     projName,
		SceneName:       fileName,
		Operation:       op,
		Mine:            mineMeta,
		Theirs:          theirsMeta,
		Conflicts:       items,
		AutoMerged:      autoMerged,
		FocusedID:       focusedID,
		IsKeyedYAML:     true,
		FormatName:      res.FormatName,
		yamlBaseBytes:   bytes.Clone(cfg.BaseYAML),
		yamlMineBytes:   bytes.Clone(cfg.MineYAML),
		yamlTheirsBytes: bytes.Clone(cfg.TheirsYAML),
		yamlMergeRes:    res,
		resultDirty:     true,
	}
	sess.refreshYAMLResultPreview()

	e.merge.session = sess
	e.merge.open = true
	e.merge.rev++
	e.Status = fmt.Sprintf("Merge conflicts in %s: %d of %d items need you", nonEmpty(cfg.FilePath, fileName), len(items), len(items))
	e.notify()
	return nil
}

type yamlMergeSuggestionInternal struct {
	MergeSuggestion
	yamlSide MergeChoice
}

func (e *Editor) computeYAMLMergeSuggestion(
	ctx context.Context,
	filePath string,
	res *yamlmerge.Result,
	item MergeConflictItem,
	mineMeta, theirsMeta MergeSideMeta,
	autoMerged []MergeAutoItem,
) (yamlMergeSuggestionInternal, string) {
	if e != nil && e.MergeSuggester != nil {
		req := MergeSuggestRequest{
			ScenePath:  filePath,
			Item:       item,
			Mine:       mineMeta,
			Theirs:     theirsMeta,
			AutoMerged: autoMerged,
		}
		if sug, err := e.MergeSuggester(ctx, req); err == nil {
			side := MergeChoiceMine
			if strings.Contains(strings.ToLower(sug.Meta), "theirs") || strings.Contains(strings.ToLower(sug.Meta), "upstream") {
				side = MergeChoiceTheirs
			}
			return yamlMergeSuggestionInternal{MergeSuggestion: sug, yamlSide: side}, "agent"
		}
	}
	return defaultYAMLMergeSuggestion(res, item, mineMeta, theirsMeta), "rule"
}

func defaultYAMLMergeSuggestion(
	res *yamlmerge.Result,
	item MergeConflictItem,
	mineMeta, theirsMeta MergeSideMeta,
) yamlMergeSuggestionInternal {
	mineVal, hasMine := yamlmerge.LookupPath(res.OursTree, item.yamlItemPath)
	theirsVal, hasTheirs := yamlmerge.LookupPath(res.TheirsTree, item.yamlItemPath)
	baseVal, _ := yamlmerge.LookupPath(res.BaseTree, item.yamlItemPath)

	// Delete-modify conflict.
	if !hasMine || !hasTheirs {
		if !hasTheirs && hasMine {
			who := nonEmpty(theirsMeta.Author, shortBranchLabel(theirsMeta.Branch))
			reason := fmt.Sprintf("%s removed %s", who, item.Name)
			if theirsMeta.Message != "" {
				reason += fmt.Sprintf(" (%s)", theirsMeta.Message)
			}
			reason += "; keeping the deletion avoids reintroducing a removed entry."
			return yamlMergeSuggestionInternal{
				MergeSuggestion: MergeSuggestion{
					Meta:    sameAsTheirsMeta(theirsMeta),
					YAML:    fmt.Sprintf("# %s stays deleted", item.Name),
					Reason:  reason,
					Deleted: true,
				},
				yamlSide: MergeChoiceTheirs,
			}
		}
		who := nonEmpty(mineMeta.Author, shortBranchLabel(mineMeta.Branch))
		reason := fmt.Sprintf("%s removed %s; keeping the deletion avoids restoring an entry your branch removed.", who, item.Name)
		return yamlMergeSuggestionInternal{
			MergeSuggestion: MergeSuggestion{
				Meta:    "same as mine",
				YAML:    fmt.Sprintf("# %s stays deleted", item.Name),
				Reason:  reason,
				Deleted: true,
			},
			yamlSide: MergeChoiceMine,
		}
	}

	// Both sides exist as mappings: check whether both sides contributed non-conflicting fields
	// inside this item so the suggestion preserves both sides' non-conflicting edits!
	if mineVal != nil && mineVal.Kind == yamlmerge.KindMap && theirsVal != nil && theirsVal.Kind == yamlmerge.KindMap {
		mineUnique := diffYAMLMapKeys(baseVal, mineVal, theirsVal)
		theirsUnique := diffYAMLMapKeys(baseVal, theirsVal, mineVal)
		fieldSides := make(map[string]MergeChoice, len(item.Conflicts))
		for _, c := range item.Conflicts {
			if c.Field != "" {
				fieldSides[c.Field] = MergeChoiceMine
			}
		}
		if len(mineUnique) > 0 || len(theirsUnique) > 0 {
			mergedVal, _ := yamlmerge.LookupPath(res.MergedTree, item.yamlItemPath)
			snippet := formatYAMLItemSnippet(item.Name, mergedVal)
			var meta, reason string
			if len(mineUnique) > 0 && len(theirsUnique) > 0 {
				meta = "fields from both"
				reason = fmt.Sprintf("Combines non-conflicting fields from both sides (%s from mine, %s from %s) while keeping your value on the conflicting field.",
					strings.Join(mineUnique, ", "), strings.Join(theirsUnique, ", "), shortBranchLabel(theirsMeta.Branch))
			} else if len(theirsUnique) > 0 {
				meta = "fields from both"
				reason = fmt.Sprintf("Preserves %s's non-conflicting change (%s) while keeping your branch's value on the conflicting field.",
					shortBranchLabel(theirsMeta.Branch), strings.Join(theirsUnique, ", "))
			} else {
				meta = "same as mine"
				reason = fmt.Sprintf("Keeps your branch's version of %s (%s) while preserving all other auto-merged changes.",
					item.Name, strings.Join(mineUnique, ", "))
			}
			return yamlMergeSuggestionInternal{
				MergeSuggestion: MergeSuggestion{
					Meta:      meta,
					YAML:      snippet,
					Reason:    reason,
					FieldSide: fieldSides,
				},
				yamlSide: MergeChoiceMine,
			}
		}
	}

	return yamlMergeSuggestionInternal{
		MergeSuggestion: MergeSuggestion{
			Meta:   "same as mine",
			YAML:   item.Mine.YAML,
			Reason: fmt.Sprintf("Keeps your branch's value for %s while preserving every non-conflicting change from both branches.", item.Name),
		},
		yamlSide: MergeChoiceMine,
	}
}

func diffYAMLMapKeys(base, side, other *yamlmerge.Value) []string {
	if side == nil || side.Kind != yamlmerge.KindMap {
		return nil
	}
	var keys []string
	for _, e := range side.Entries {
		var bv, ov *yamlmerge.Value
		if base != nil && base.Kind == yamlmerge.KindMap {
			bv, _ = base.Get(e.Key)
		}
		if other != nil && other.Kind == yamlmerge.KindMap {
			ov, _ = other.Get(e.Key)
		}
		if !yamlmerge.Equal(e.Value, bv) && yamlmerge.Equal(ov, bv) {
			keys = append(keys, e.Key)
		}
	}
	slices.Sort(keys)
	return keys
}

func buildYAMLAutoMergedItems(res *yamlmerge.Result, op MergeOperation) []MergeAutoItem {
	if res == nil || len(res.Merged) == 0 {
		return nil
	}
	conflicted := make(map[string]bool, len(res.Conflicts))
	for _, c := range res.Conflicts {
		conflicted[c.GroupKey()] = true
	}
	theirsSideName := theirsAutoMergedSideName(op)
	out := make([]MergeAutoItem, 0, len(res.Merged))
	for _, m := range res.Merged {
		gk := m.Scope + ":" + m.Target
		if conflicted[gk] {
			continue
		}
		sideName := m.Side
		switch sideName {
		case "ours":
			sideName = "mine"
		case "theirs":
			sideName = theirsSideName
		}
		out = append(out, MergeAutoItem{
			Scope:     m.Scope,
			Name:      shortYAMLTargetName(m.Target),
			Side:      m.Side,
			Action:    m.Action,
			SideLabel: sideName + " · " + m.Action,
		})
	}
	return out
}

func shortYAMLTargetName(target string) string {
	if target == "" {
		return "document"
	}
	if idx := strings.LastIndexByte(target, '['); idx >= 0 && strings.HasSuffix(target, "]") {
		return target[idx+1 : len(target)-1]
	}
	if idx := strings.IndexByte(target, '.'); idx >= 0 {
		return target[idx+1:]
	}
	return target
}

func groupYAMLConflictItems(res *yamlmerge.Result, mineMeta, theirsMeta MergeSideMeta) []MergeConflictItem {
	type group struct {
		key       string
		conflicts []yamlmerge.Conflict
	}
	var order []string
	groups := make(map[string]*group)
	for _, c := range res.Conflicts {
		gk := c.GroupKey()
		g, ok := groups[gk]
		if !ok {
			g = &group{key: gk}
			groups[gk] = g
			order = append(order, gk)
		}
		g.conflicts = append(g.conflicts, c)
	}

	mineTitle := nonEmpty(mineMeta.Label, "Mine")
	theirsTitle := nonEmpty(theirsMeta.Label, "Theirs")
	items := make([]MergeConflictItem, 0, len(order))
	for _, gk := range order {
		g := groups[gk]
		first := g.conflicts[0]
		sfConflicts := make([]sceneformat.MergeConflict, 0, len(g.conflicts))
		for _, c := range g.conflicts {
			sfConflicts = append(sfConflicts, sceneformat.MergeConflict{
				Kind:    sceneformat.ConflictKind(c.Kind),
				Scope:   c.Scope,
				Target:  c.Target,
				Field:   c.Field,
				Message: c.Message,
				Base:    c.Base,
				Ours:    c.Ours,
				Theirs:  c.Theirs,
			})
		}

		name := nonEmpty(first.ItemName, shortYAMLTargetName(first.Target), first.Field, res.FormatName)
		kind := nonEmpty(first.ItemKind, res.FormatName, "yaml")

		baseVal, _ := yamlmerge.LookupPath(res.BaseTree, first.ItemPath)
		mineVal, hasMine := yamlmerge.LookupPath(res.OursTree, first.ItemPath)
		theirsVal, hasTheirs := yamlmerge.LookupPath(res.TheirsTree, first.ItemPath)

		item := MergeConflictItem{
			ID:           nonEmpty(first.Target, first.Field, first.Scope),
			Scope:        first.Scope,
			Target:       first.Target,
			Name:         name,
			Kind:         kind,
			Summary:      summarizeYAMLItemConflicts(g.conflicts, theirsMeta),
			Conflicts:    sfConflicts,
			yamlGroupKey: gk,
			yamlItemPath: slices.Clone(first.ItemPath),
			Mine:         buildSideYAMLOption(MergeChoiceMine, mineTitle, name, baseVal, mineVal, hasMine, g.conflicts, mineMeta),
			Theirs:       buildSideYAMLOption(MergeChoiceTheirs, theirsTitle, name, baseVal, theirsVal, hasTheirs, g.conflicts, theirsMeta),
		}
		items = append(items, item)
	}
	return items
}

func summarizeYAMLItemConflicts(conflicts []yamlmerge.Conflict, theirs MergeSideMeta) string {
	tb := shortBranchLabel(theirs.Branch)
	for _, c := range conflicts {
		if c.Kind == yamlmerge.ConflictDeleteModify {
			if c.Theirs == nil && c.Ours != nil {
				return fmt.Sprintf("Changed here; %s deleted it", tb)
			}
			if c.Ours == nil && c.Theirs != nil {
				return fmt.Sprintf("Deleted here; %s modified it", tb)
			}
		}
		if c.Kind == yamlmerge.ConflictValidation && c.Message != "" {
			return c.Message
		}
	}
	if len(conflicts) == 1 {
		c := conflicts[0]
		if c.Field != "" {
			return fmt.Sprintf("Both changed %s: %s here, %s on %s", c.Field, formatScalar(c.Ours), formatScalar(c.Theirs), tb)
		}
		return fmt.Sprintf("Both changed %s: %s here, %s on %s", nonEmpty(c.ItemName, c.Target, "value"), formatScalar(c.Ours), formatScalar(c.Theirs), tb)
	}
	var fields []string
	for _, c := range conflicts {
		if c.Field != "" {
			fields = append(fields, c.Field)
		}
	}
	if len(fields) > 0 {
		return fmt.Sprintf("Both changed %s", strings.Join(fields, ", "))
	}
	return fmt.Sprintf("%d conflicting fields between here and %s", len(conflicts), tb)
}

func buildSideYAMLOption(
	choice MergeChoice,
	title, itemName string,
	baseVal, sideVal *yamlmerge.Value,
	hasSide bool,
	conflicts []yamlmerge.Conflict,
	sideMeta MergeSideMeta,
) MergeOption {
	if !hasSide || sideVal == nil {
		var lines []string
		if sideMeta.Commit != "" {
			lines = append(lines, fmt.Sprintf("# %s deleted in %s", itemName, sideMeta.Commit))
		} else {
			lines = append(lines, fmt.Sprintf("# %s deleted", itemName))
		}
		if sideMeta.Message != "" {
			lines = append(lines, fmt.Sprintf("# %q", sideMeta.Message))
		}
		return MergeOption{
			Choice:  choice,
			Title:   title,
			Meta:    "deleted",
			YAML:    strings.Join(lines, "\n"),
			Deleted: true,
		}
	}
	var metaParts []string
	for _, c := range conflicts {
		val := c.Ours
		if choice == MergeChoiceTheirs {
			val = c.Theirs
		}
		field := nonEmpty(c.Field, c.ItemName, "value")
		if len(metaParts) < 2 {
			metaParts = append(metaParts, fmt.Sprintf("%s %s → %s", field, formatScalar(c.Base), formatScalar(val)))
		}
	}
	_ = baseVal
	return MergeOption{
		Choice: choice,
		Title:  title,
		Meta:   strings.Join(metaParts, ", "),
		YAML:   formatYAMLItemSnippet(itemName, sideVal),
	}
}

func formatYAMLItemSnippet(name string, v *yamlmerge.Value) string {
	if v == nil {
		return fmt.Sprintf("# %s deleted", name)
	}
	if v.Kind == yamlmerge.KindScalar || v.Kind == yamlmerge.KindNull {
		raw, err := yamlmerge.EncodeValue(v)
		if err != nil {
			return fmt.Sprintf("%s: %s", name, v.Scalar)
		}
		return fmt.Sprintf("%s: %s", name, strings.TrimSpace(string(raw)))
	}
	raw, err := yamlmerge.EncodeValue(v)
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(raw), "\n")
}

// BuildResultYAML assembles the resolved YAML document for a keyed YAML merge conflict session.
func (s *MergeConflictSession) BuildResultYAML(canonicalize bool) ([]byte, error) {
	if s == nil || !s.IsKeyedYAML || s.yamlMergeRes == nil {
		return nil, ErrNoMergeConflict
	}
	resolutions := make(map[string]yamlmerge.Resolution, len(s.Conflicts))
	for _, item := range s.Conflicts {
		if item.Choice == MergeChoiceUnresolved {
			continue
		}
		switch item.Choice {
		case MergeChoiceMine:
			resolutions[item.yamlGroupKey] = yamlmerge.Resolution{Kind: yamlmerge.ResolveMine}
		case MergeChoiceTheirs:
			resolutions[item.yamlGroupKey] = yamlmerge.Resolution{Kind: yamlmerge.ResolveTheirs}
		case MergeChoiceAgent:
			switch {
			case item.Agent.Deleted:
				resolutions[item.yamlGroupKey] = yamlmerge.Resolution{Kind: yamlmerge.ResolveDelete}
			case len(item.Agent.fieldSide) > 0:
				fs := make(map[string]yamlmerge.ResolutionKind, len(item.Agent.fieldSide))
				for f, ch := range item.Agent.fieldSide {
					if ch == MergeChoiceTheirs {
						fs[f] = yamlmerge.ResolveTheirs
					} else {
						fs[f] = yamlmerge.ResolveMine
					}
				}
				resolutions[item.yamlGroupKey] = yamlmerge.Resolution{Kind: yamlmerge.ResolveFields, FieldSides: fs}
			case item.Agent.yamlSide == MergeChoiceTheirs:
				resolutions[item.yamlGroupKey] = yamlmerge.Resolution{Kind: yamlmerge.ResolveTheirs}
			default:
				resolutions[item.yamlGroupKey] = yamlmerge.Resolution{Kind: yamlmerge.ResolveMine}
			}
		case MergeChoiceCustom:
			if item.customDeleted {
				resolutions[item.yamlGroupKey] = yamlmerge.Resolution{Kind: yamlmerge.ResolveDelete}
			} else {
				resolutions[item.yamlGroupKey] = yamlmerge.Resolution{Kind: yamlmerge.ResolveCustom, Custom: item.yamlCustomVal}
			}
		}
	}
	return yamlmerge.Resolve(s.yamlMergeRes, resolutions, canonicalize)
}

// ResultYAML returns the current live assembled YAML string for a keyed YAML merge session.
func (s *MergeConflictSession) ResultYAML() string {
	if s == nil || !s.IsKeyedYAML {
		return ""
	}
	if s.resultDirty || len(s.yamlResultBytes) == 0 {
		s.refreshYAMLResultPreview()
	}
	return string(s.yamlResultBytes)
}

func (s *MergeConflictSession) refreshYAMLResultPreview() {
	if s == nil || !s.IsKeyedYAML || s.yamlMergeRes == nil {
		return
	}
	out, err := s.BuildResultYAML(s.AllResolved())
	if err != nil {
		out, err = s.BuildResultYAML(false)
	}
	if err == nil {
		s.yamlResultBytes = out
		s.resultDirty = false
	}
}

func initialCustomYAMLForYAMLItem(item *MergeConflictItem, res *yamlmerge.Result) string {
	if item == nil {
		return ""
	}
	if res != nil {
		if v, ok := yamlmerge.LookupPath(res.MergedTree, item.yamlItemPath); ok && v != nil {
			return formatYAMLItemSnippet(item.Name, v)
		}
	}
	if item.Mine.YAML != "" {
		return item.Mine.YAML
	}
	return item.Theirs.YAML
}

func parseCustomYAMLItem(item *MergeConflictItem, raw string) (*yamlmerge.Value, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || isCommentOnlyYAML(trimmed) {
		return nil, true, nil
	}
	val, err := yamlmerge.ParseValue([]byte(raw))
	if err != nil {
		return nil, false, err
	}
	// If the user edited a scalar entry using "key: value" form (as formatted by formatYAMLItemSnippet),
	// unwrap the single matching key so the scalar replaces the entry value cleanly.
	if val.Kind == yamlmerge.KindMap && len(val.Entries) == 1 && val.Entries[0].Key == item.Name {
		if origIsScalar := len(item.Conflicts) == 1 && item.Conflicts[0].Field == ""; origIsScalar {
			return val.Entries[0].Value, false, nil
		}
	}
	return val, false, nil
}

func (e *Editor) finishKeyedYAMLMerge(sess *MergeConflictSession) error {
	encoded, err := sess.BuildResultYAML(true)
	if err != nil {
		sess.VerifyErr = "YAML validation failed: " + err.Error()
		e.merge.rev++
		e.notify()
		return fmt.Errorf("editor: resolved %s invalid: %w", sess.ScenePath, err)
	}

	var absPath, relPath string
	var backup []byte
	hadBackup := false
	if sess.RepoDir != "" && sess.ScenePath != "" {
		rel, abs, perr := resolveRepoScenePath(sess.RepoDir, "", sess.ScenePath)
		if perr != nil {
			sess.VerifyErr = "Write file failed: " + perr.Error()
			e.merge.rev++
			e.notify()
			return fmt.Errorf("editor: write resolved file: %w", perr)
		}
		relPath = rel
		absPath = abs
		if prev, rerr := os.ReadFile(absPath); rerr == nil {
			backup = prev
			hadBackup = true
		}
		if err := writeFileAtomic(absPath, encoded); err != nil {
			sess.VerifyErr = "Write file failed: " + err.Error()
			e.merge.rev++
			e.notify()
			return fmt.Errorf("editor: write resolved file: %w", err)
		}
	}
	restoreOnFailure := func() {
		if absPath == "" {
			return
		}
		if hadBackup {
			_ = writeFileAtomic(absPath, backup)
		} else {
			_ = os.Remove(absPath)
		}
	}

	// Run game check on the project when backed by game.yaml (or injected MergeCheckRunner).
	checkDir := resolveMergeCheckDir(e, sess.RepoDir, absPath)
	var probs []assetcheck.Problem
	if e.MergeCheckRunner != nil {
		probs, err = e.MergeCheckRunner(checkDir, sess.ScenePath, nil)
	} else if checkDir != "" && fileExists(filepath.Join(checkDir, "game.yaml")) {
		probs, err = runProjectCheck(checkDir, e.components)
	}
	if err != nil {
		restoreOnFailure()
		sess.VerifyErr = "game check error: " + err.Error()
		e.merge.rev++
		e.notify()
		return fmt.Errorf("editor: merge game check: %w", err)
	}
	if len(probs) > 0 {
		restoreOnFailure()
		msg := fmt.Sprintf("game check found %d problem(s): %s (%s)", len(probs), probs[0].Message, probs[0].File)
		sess.VerifyErr = msg
		e.merge.rev++
		e.notify()
		return errors.New("editor: " + msg)
	}

	// Stage and complete the active Git operation.
	commitSHA := ""
	if sess.RepoDir != "" && relPath != "" {
		sha, staged, gerr := e.stageAndCommitMerge(sess.RepoDir, relPath, sess.effectiveOperation())
		if gerr != nil {
			if !staged {
				restoreOnFailure()
			} else {
				e.refreshDetectedMergeConflicts()
			}
			sess.VerifyErr = "Git finish failed: " + gerr.Error()
			e.merge.rev++
			e.notify()
			return gerr
		}
		commitSHA = sha
	}

	sess.Finished = true
	sess.CommitSHA = commitSHA
	sess.VerifyErr = ""
	sess.VerifySummary = "Validated YAML and ran game check: no problems."
	sess.yamlResultBytes = encoded
	sess.resultDirty = false

	e.filesRev++
	e.invalidateProjectIndex()
	e.refreshDetectedMergeConflicts()
	e.CheckProblems()

	e.Status = sess.finishedStatusText()
	e.merge.rev++
	e.scheduleAutoSaveIfNeeded()
	e.notify()
	return nil
}
