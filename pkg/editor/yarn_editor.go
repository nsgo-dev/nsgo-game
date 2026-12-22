package editor

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// ErrNoYarn is returned by Yarn dialogue edits when no *.yarn document is open.
var ErrNoYarn = errors.New("editor: no yarn dialogue is open")

// YarnHeader preserves one ordered key: value header on a Yarn passage.
type YarnHeader struct {
	Key   string
	Value string
}

// YarnPassage holds one Yarn dialogue passage with preserved headers and body lines.
type YarnPassage struct {
	Title   string
	Tags    string
	Headers []YarnHeader
	Body    string
}

// YarnDocument is the structured editable representation of a *.yarn script.
type YarnDocument struct {
	Passages []YarnPassage
}

// YarnJumpEdge describes one directed jump or choice->jump edge extracted from a passage body.
type YarnJumpEdge struct {
	From       string
	To         string
	ChoiceText string
	LineIndex  int
	Broken     bool
}

type yarnMeta struct {
	path    string
	relPath string
}

type yarnEditorState struct {
	doc       *YarnDocument
	meta      yarnMeta
	saved     string
	dirty     bool
	positions map[string]GraphPos
	canvas    *NodeGraphCanvas
}

func isYarnFile(relPath string) bool {
	return strings.HasSuffix(strings.ToLower(relPath), ".yarn")
}

func (e *Editor) ensureYarnCanvas() *NodeGraphCanvas {
	if e.yarn.canvas == nil {
		e.yarn.canvas = NewNodeGraphCanvas()
	}
	return e.yarn.canvas
}

func yarnLayoutKeyFor(filePath, relPath string) string {
	if relPath != "" {
		return normalizeGraphLayoutKey(relPath)
	}
	if filePath != "" {
		return normalizeGraphLayoutKey(filePath)
	}
	return ""
}

func (e *Editor) yarnLayoutKey() string {
	return yarnLayoutKeyFor(e.yarn.meta.path, e.yarn.meta.relPath)
}

// YarnOpen reports whether a *.yarn document is open in the visual editor.
func (e *Editor) YarnOpen() bool {
	return e != nil && e.yarn.doc != nil
}

// YarnDoc returns a deep clone of the open YarnDocument, or nil.
func (e *Editor) YarnDoc() *YarnDocument {
	if e == nil || e.yarn.doc == nil {
		return nil
	}
	return cloneYarnDoc(e.yarn.doc)
}

// YarnPath returns the OS file path of the open Yarn dialogue script, or "".
func (e *Editor) YarnPath() string {
	if e == nil {
		return ""
	}
	return e.yarn.meta.path
}

// YarnDirty reports whether the open Yarn dialogue differs from its last opened or saved source.
func (e *Editor) YarnDirty() bool {
	return e != nil && e.yarn.doc != nil && e.yarn.dirty
}

// YarnCanvas returns the reusable NodeGraphCanvas backing the Yarn Dialogue editor.
func (e *Editor) YarnCanvas() *NodeGraphCanvas {
	if e == nil {
		return nil
	}
	return e.ensureYarnCanvas()
}

func (e *Editor) updateYarnDirty() {
	if e == nil || e.yarn.doc == nil {
		if e != nil {
			e.yarn.dirty = false
		}
		return
	}
	encoded := encodeYarnDoc(e.yarn.doc)
	e.yarn.dirty = encoded != e.yarn.saved
}

// OpenYarnText parses src as a Yarn Spinner script and opens it in the visual passage-graph editor.
func (e *Editor) OpenYarnText(src string) error {
	return e.openYarn(src, "", "")
}

// OpenYarnFile reads a *.yarn file from disk and opens it in the visual passage-graph editor.
func (e *Editor) OpenYarnFile(filePath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	rel, _ := e.projectRel(filePath)
	return e.openYarn(string(data), filePath, rel)
}

// OpenYarnProjectFile opens a project-relative *.yarn file in the visual passage-graph editor,
// refusing path traversal or symlink escapes outside the project root.
func (e *Editor) OpenYarnProjectFile(relPath string) error {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	abs, err := e.projectFile(relPath)
	if err != nil {
		return err
	}
	if err := verifyFileWithinProjectRoot(filepath.Dir(e.ProjectPath), abs); err != nil {
		return err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	return e.openYarn(string(data), abs, relPath)
}

func (e *Editor) openYarn(src, filePath, relPath string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	doc, err := parseYarnDoc(src)
	if err != nil {
		if filePath != "" {
			return fmt.Errorf("%s: %w", filePath, err)
		}
		return err
	}
	canonical := encodeYarnDoc(doc)
	label := "Open Yarn dialogue"
	if relPath != "" {
		label += " " + relPath
	} else if filePath != "" {
		label += " " + filepath.Base(filePath)
	}
	beforeMeta := e.yarn.meta
	afterMeta := yarnMeta{path: filePath, relPath: relPath}
	layoutKey := yarnLayoutKeyFor(filePath, relPath)
	loadedPos := e.LoadGraphLayout(layoutKey)
	e.History.Execute(&yarnCmd{
		ed:          e,
		label:       label,
		before:      cloneYarnDoc(e.yarn.doc),
		after:       cloneYarnDoc(doc),
		beforeMeta:  &beforeMeta,
		afterMeta:   &afterMeta,
		beforeSaved: e.yarn.saved,
		afterSaved:  canonical,
		beforePos:   cloneGraphPositions(e.yarn.positions),
		afterPos:    cloneGraphPositions(loadedPos),
	})
	c := e.ensureYarnCanvas()
	c.fittedOnce = false
	if start := yarnStartTitle(doc); start != "" {
		c.SelectNode(start)
	} else {
		c.ClearSelection()
	}
	e.revealPanelIfHiddenOrInactive(PanelYarn)
	e.notify()
	return nil
}

// CloseYarn closes the open Yarn dialogue editor as an undoable command.
func (e *Editor) CloseYarn() error {
	if e == nil || e.yarn.doc == nil {
		return nil
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	beforeMeta := e.yarn.meta
	e.History.Execute(&yarnCmd{
		ed:          e,
		label:       "Close Yarn dialogue",
		before:      cloneYarnDoc(e.yarn.doc),
		after:       nil,
		beforeMeta:  &beforeMeta,
		afterMeta:   &yarnMeta{},
		beforeSaved: e.yarn.saved,
		afterSaved:  "",
		beforePos:   cloneGraphPositions(e.yarn.positions),
		afterPos:    nil,
	})
	return nil
}

// SaveYarnText serializes the open Yarn dialogue deterministically and validates it with dialogue.ParseYarn.
func (e *Editor) SaveYarnText() (string, error) {
	if e == nil || e.yarn.doc == nil {
		return "", ErrNoYarn
	}
	src := encodeYarnDoc(e.yarn.doc)
	if _, err := dialogue.ParseYarn(src); err != nil {
		return "", err
	}
	return src, nil
}

// SaveYarnFile validates and writes the open Yarn dialogue atomically to path and persists its layout sidecar.
func (e *Editor) SaveYarnFile(filePath string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	src, err := e.SaveYarnText()
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filePath, []byte(src)); err != nil {
		return err
	}
	e.yarn.meta.path = filePath
	if rel, ok := e.projectRel(filePath); ok {
		e.yarn.meta.relPath = rel
	}
	e.yarn.saved = src
	e.yarn.dirty = false
	if k := e.yarnLayoutKey(); k != "" && len(e.yarn.positions) > 0 {
		_ = e.SaveGraphLayout(k, e.yarn.positions)
	}
	e.filesRev++
	e.invalidateProjectIndex()
	e.Status = "Saved Yarn dialogue " + filePath
	e.notify()
	e.CheckProblems()
	return nil
}

// SaveYarn saves the open Yarn dialogue through OnSaveYarn or YarnPath.
func (e *Editor) SaveYarn() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	if e.OnSaveYarn != nil {
		src, err := e.SaveYarnText()
		if err != nil {
			return err
		}
		if err := e.OnSaveYarn([]byte(src)); err != nil {
			return err
		}
		e.yarn.saved = src
		e.yarn.dirty = false
		if k := e.yarnLayoutKey(); k != "" && len(e.yarn.positions) > 0 {
			_ = e.SaveGraphLayout(k, e.yarn.positions)
		}
		e.Status = "Saved Yarn dialogue"
		e.notify()
		return nil
	}
	if e.yarn.meta.path == "" {
		return errors.New("editor: no yarn dialogue path; open a *.yarn file or set OnSaveYarn")
	}
	return e.SaveYarnFile(e.yarn.meta.path)
}

func (e *Editor) editYarn(label string, mutate func(d *YarnDocument, pos map[string]GraphPos) error) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.yarn.doc == nil {
		return ErrNoYarn
	}
	next := cloneYarnDoc(e.yarn.doc)
	nextPos := cloneGraphPositions(e.yarn.positions)
	if err := mutate(next, nextPos); err != nil {
		return err
	}
	if reflect.DeepEqual(next, e.yarn.doc) && graphPositionsEqual(nextPos, e.yarn.positions) {
		return nil
	}
	e.History.Execute(&yarnCmd{
		ed:        e,
		label:     label,
		before:    cloneYarnDoc(e.yarn.doc),
		after:     next,
		beforePos: cloneGraphPositions(e.yarn.positions),
		afterPos:  nextPos,
	})
	return nil
}

func validateYarnTitle(title string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" || strings.ContainsAny(t, " \t\r\n") {
		return "", fmt.Errorf("editor: invalid yarn passage title %q", title)
	}
	if strings.Contains(t, "//") || strings.Contains(t, "<<") || strings.Contains(t, ">>") || t == "---" || t == "===" {
		return "", fmt.Errorf("editor: yarn passage title %q contains reserved syntax", title)
	}
	return t, nil
}

// AddYarnPassage appends a new passage node to the open Yarn dialogue as an undoable command.
func (e *Editor) AddYarnPassage(title, tags, body string) error {
	clean, err := validateYarnTitle(title)
	if err != nil {
		return err
	}
	return e.editYarn("Add Yarn passage "+clean, func(d *YarnDocument, _ map[string]GraphPos) error {
		for _, p := range d.Passages {
			if p.Title == clean {
				return fmt.Errorf("editor: yarn passage %q already exists", clean)
			}
		}
		d.Passages = append(d.Passages, YarnPassage{
			Title: clean,
			Tags:  strings.TrimSpace(tags),
			Body:  strings.ReplaceAll(body, "\r\n", "\n"),
		})
		return nil
	})
}

// RemoveYarnPassage deletes passage title from the open Yarn dialogue as an undoable command.
func (e *Editor) RemoveYarnPassage(title string) error {
	return e.editYarn("Remove Yarn passage "+title, func(d *YarnDocument, pos map[string]GraphPos) error {
		idx := slices.IndexFunc(d.Passages, func(p YarnPassage) bool { return p.Title == title })
		if idx < 0 {
			return fmt.Errorf("editor: yarn passage %q not found", title)
		}
		if len(d.Passages) <= 1 {
			return errors.New("editor: cannot remove the last yarn passage")
		}
		d.Passages = slices.Delete(d.Passages, idx, idx+1)
		delete(pos, title)
		return nil
	})
}

// RenameYarnPassage renames passage oldTitle to newTitle and updates every incoming <<jump oldTitle>> target across all passages.
func (e *Editor) RenameYarnPassage(oldTitle, newTitle string) error {
	clean, err := validateYarnTitle(newTitle)
	if err != nil {
		return err
	}
	if oldTitle == clean {
		return nil
	}
	return e.editYarn("Rename Yarn passage "+oldTitle+" to "+clean, func(d *YarnDocument, pos map[string]GraphPos) error {
		idx := -1
		for i, p := range d.Passages {
			if p.Title == clean {
				return fmt.Errorf("editor: yarn passage %q already exists", clean)
			}
			if p.Title == oldTitle {
				idx = i
			}
		}
		if idx < 0 {
			return fmt.Errorf("editor: yarn passage %q not found", oldTitle)
		}
		d.Passages[idx].Title = clean
		for i := range d.Passages {
			d.Passages[i].Body = rewriteYarnJumps(d.Passages[i].Body, oldTitle, clean)
		}
		if oldPos, ok := pos[oldTitle]; ok {
			delete(pos, oldTitle)
			pos[clean] = oldPos
		}
		return nil
	})
}

// UpdateYarnPassage updates a passage's tags and body as an undoable command, preserving trailing newlines while editing.
func (e *Editor) UpdateYarnPassage(title, tags, body string) error {
	return e.editYarn("Edit Yarn passage "+title, func(d *YarnDocument, _ map[string]GraphPos) error {
		for i := range d.Passages {
			if d.Passages[i].Title == title {
				d.Passages[i].Tags = strings.TrimSpace(tags)
				d.Passages[i].Body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
				return nil
			}
		}
		return fmt.Errorf("editor: yarn passage %q not found", title)
	})
}

// AddYarnJumpEdge appends a choice jump (when choiceText != "") or direct <<jump toTitle>> to fromTitle's body.
func (e *Editor) AddYarnJumpEdge(fromTitle, toTitle, choiceText string) error {
	cleanTarget, err := validateYarnTitle(toTitle)
	if err != nil {
		return fmt.Errorf("editor: invalid yarn jump target %q", toTitle)
	}
	return e.editYarn("Connect Yarn "+fromTitle+" -> "+cleanTarget, func(d *YarnDocument, _ map[string]GraphPos) error {
		idx := slices.IndexFunc(d.Passages, func(p YarnPassage) bool { return p.Title == fromTitle })
		if idx < 0 {
			return fmt.Errorf("editor: yarn passage %q not found", fromTitle)
		}
		body := strings.TrimRight(d.Passages[idx].Body, "\n")
		var addition string
		if ct := strings.TrimSpace(choiceText); ct != "" {
			addition = fmt.Sprintf("-> %s\n    <<jump %s>>", ct, cleanTarget)
		} else {
			addition = fmt.Sprintf("<<jump %s>>", cleanTarget)
		}
		if body == "" {
			d.Passages[idx].Body = addition
		} else {
			d.Passages[idx].Body = body + "\n" + addition
		}
		return nil
	})
}

// RemoveYarnJumpEdge removes the edgeIndex-th extracted jump edge leaving fromTitle (removing an enclosing choice line when it only held that jump).
func (e *Editor) RemoveYarnJumpEdge(fromTitle string, edgeIndex int) error {
	return e.editYarn("Remove Yarn jump from "+fromTitle, func(d *YarnDocument, _ map[string]GraphPos) error {
		idx := slices.IndexFunc(d.Passages, func(p YarnPassage) bool { return p.Title == fromTitle })
		if idx < 0 {
			return fmt.Errorf("editor: yarn passage %q not found", fromTitle)
		}
		edges := extractPassageJumps(&d.Passages[idx], nil)
		if edgeIndex < 0 || edgeIndex >= len(edges) {
			return fmt.Errorf("editor: yarn jump edge index %d out of range", edgeIndex)
		}
		lineIdx := edges[edgeIndex].LineIndex
		lines := strings.Split(d.Passages[idx].Body, "\n")
		if lineIdx < 0 || lineIdx >= len(lines) {
			return errors.New("editor: jump line index out of range")
		}
		// If the preceding line is a '-> choice' and no non-blank/non-comment line continues the choice block after lineIdx, delete both cleanly.
		removeStart := lineIdx
		if lineIdx > 0 && strings.HasPrefix(strings.TrimSpace(lines[lineIdx-1]), "->") {
			choiceIndent := leadingSpaces(lines[lineIdx-1])
			jumpIndent := leadingSpaces(lines[lineIdx])
			nextStillInChoice := false
			for k := lineIdx + 1; k < len(lines); k++ {
				t := strings.TrimSpace(lines[k])
				if t == "" || strings.HasPrefix(t, "//") {
					continue
				}
				nextStillInChoice = leadingSpaces(lines[k]) > choiceIndent
				break
			}
			if jumpIndent > choiceIndent && !nextStillInChoice {
				removeStart = lineIdx - 1
			}
		}
		lines = slices.Delete(lines, removeStart, lineIdx+1)
		d.Passages[idx].Body = strings.TrimRight(strings.Join(lines, "\n"), "\n")
		return nil
	})
}

func leadingSpaces(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

func rewriteYarnJumps(body, oldTitle, newTitle string) string {
	lines := strings.Split(body, "\n")
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if target, ok := parseJumpCommandLine(trimmed); ok && target == oldTitle {
			prefix := ln[:len(ln)-len(strings.TrimLeft(ln, " \t"))]
			// Preserve trailing comments if present.
			comment := ""
			if ci := strings.Index(trimmed, ">>"); ci >= 0 && ci+2 < len(trimmed) {
				comment = trimmed[ci+2:]
			}
			lines[i] = prefix + "<<jump " + newTitle + ">>" + comment
		}
	}
	return strings.Join(lines, "\n")
}

func parseJumpCommandLine(trimmed string) (string, bool) {
	if !strings.HasPrefix(trimmed, "<<") {
		return "", false
	}
	end := strings.Index(trimmed, ">>")
	if end < 2 {
		return "", false
	}
	inner := strings.TrimSpace(trimmed[2:end])
	fields := strings.Fields(inner)
	if len(fields) == 2 && fields[0] == "jump" {
		return fields[1], true
	}
	return "", false
}

func extractPassageJumps(p *YarnPassage, validTitles map[string]bool) []YarnJumpEdge {
	if p == nil {
		return nil
	}
	lines := strings.Split(p.Body, "\n")
	var edges []YarnJumpEdge
	activeChoice := ""
	activeChoiceIndent := -1
	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		ind := leadingSpaces(raw)
		if strings.HasPrefix(trimmed, "->") {
			activeChoice = strings.TrimSpace(strings.TrimPrefix(trimmed, "->"))
			// Strip inline <<if ...>> or #tags from edge label preview.
			if ci := strings.Index(activeChoice, "<<"); ci >= 0 {
				activeChoice = strings.TrimSpace(activeChoice[:ci])
			}
			if hi := strings.Index(activeChoice, "#"); hi >= 0 {
				activeChoice = strings.TrimSpace(activeChoice[:hi])
			}
			activeChoiceIndent = ind
			continue
		}
		if activeChoiceIndent >= 0 && ind <= activeChoiceIndent {
			activeChoice = ""
			activeChoiceIndent = -1
		}
		if target, ok := parseJumpCommandLine(trimmed); ok {
			broken := validTitles != nil && !validTitles[target]
			edges = append(edges, YarnJumpEdge{
				From:       p.Title,
				To:         target,
				ChoiceText: activeChoice,
				LineIndex:  i,
				Broken:     broken,
			})
		}
	}
	return edges
}

func passageHasExplicitStop(p *YarnPassage) bool {
	if p == nil {
		return false
	}
	for ln := range strings.SplitSeq(p.Body, "\n") {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "<<") {
			if end := strings.Index(trimmed, ">>"); end >= 2 {
				if strings.TrimSpace(trimmed[2:end]) == "stop" {
					return true
				}
			}
		}
	}
	return false
}

func yarnStartTitle(doc *YarnDocument) string {
	if doc == nil || len(doc.Passages) == 0 {
		return ""
	}
	for _, p := range doc.Passages {
		if p.Title == "Start" {
			return "Start"
		}
	}
	return doc.Passages[0].Title
}

// YarnReachablePassages returns the set of passage titles reachable via BFS from the start passage.
func (e *Editor) YarnReachablePassages() map[string]bool {
	if e == nil || e.yarn.doc == nil {
		return nil
	}
	return computeYarnReachable(e.yarn.doc)
}

func computeYarnReachable(doc *YarnDocument) map[string]bool {
	out := make(map[string]bool)
	if doc == nil || len(doc.Passages) == 0 {
		return out
	}
	valid := make(map[string]bool, len(doc.Passages))
	adj := make(map[string][]string, len(doc.Passages))
	for _, p := range doc.Passages {
		valid[p.Title] = true
	}
	for i := range doc.Passages {
		p := &doc.Passages[i]
		for _, je := range extractPassageJumps(p, valid) {
			if !je.Broken {
				adj[p.Title] = append(adj[p.Title], je.To)
			}
		}
	}
	start := yarnStartTitle(doc)
	if start == "" {
		return out
	}
	out[start] = true
	queue := []string{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if !out[nxt] {
				out[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	return out
}

// YarnDiagnostics returns broken-jump errors, unreachable-passage warnings, dead-end warnings, and syntax errors.
func (e *Editor) YarnDiagnostics() []GraphDiagnostic {
	if e == nil || e.yarn.doc == nil {
		return nil
	}
	return validateYarnDiagnostics(e.yarn.doc)
}

func validateYarnDiagnostics(doc *YarnDocument) []GraphDiagnostic {
	var diags []GraphDiagnostic
	if doc == nil {
		return nil
	}
	valid := make(map[string]bool, len(doc.Passages))
	for _, p := range doc.Passages {
		if p.Title == "" || valid[p.Title] {
			diags = append(diags, GraphDiagnostic{
				NodeID:   p.Title,
				Field:    "title",
				Severity: GraphDiagError,
				Message:  fmt.Sprintf("empty or duplicate passage title %q", p.Title),
			})
		}
		valid[p.Title] = true
	}
	reachable := computeYarnReachable(doc)
	hasBrokenJump := false
	for i := range doc.Passages {
		p := &doc.Passages[i]
		jumps := extractPassageJumps(p, valid)
		validOut := 0
		for ji, je := range jumps {
			if je.Broken {
				hasBrokenJump = true
				diags = append(diags, GraphDiagnostic{
					NodeID:   p.Title,
					EdgeID:   fmt.Sprintf("yarn:%s:%d", p.Title, ji),
					Field:    "jump",
					Severity: GraphDiagError,
					Message:  fmt.Sprintf("<<jump %s>> targets unknown passage %q", je.To, je.To),
				})
			} else {
				validOut++
			}
		}
		if !reachable[p.Title] {
			diags = append(diags, GraphDiagnostic{
				NodeID:   p.Title,
				Severity: GraphDiagWarning,
				Message:  fmt.Sprintf("passage %q is unreachable from %q", p.Title, yarnStartTitle(doc)),
			})
		}
		if len(doc.Passages) > 1 && validOut == 0 && !passageHasExplicitStop(p) {
			diags = append(diags, GraphDiagnostic{
				NodeID:   p.Title,
				Severity: GraphDiagWarning,
				Message:  fmt.Sprintf("passage %q is a dead end (no outgoing jump or <<stop>>)", p.Title),
			})
		}
	}
	// Always run dialogue.ParseYarn so syntax errors surface even when a broken jump is also present;
	// suppress only duplicate ErrUnknownNode errors already reported per-passage above.
	if _, err := dialogue.ParseYarn(encodeYarnDoc(doc)); err != nil {
		if !hasBrokenJump || !errors.Is(err, dialogue.ErrUnknownNode) {
			diags = append(diags, GraphDiagnostic{
				Severity: GraphDiagError,
				Message:  err.Error(),
			})
		}
	}
	return diags
}

// YarnGraphModel builds the data-driven NodeGraphModel for the open Yarn Dialogue script.
func (e *Editor) YarnGraphModel() *NodeGraphModel {
	if e == nil || e.yarn.doc == nil {
		return nil
	}
	doc := e.yarn.doc
	m := &NodeGraphModel{
		LayoutDir:       GraphLayoutLeftToRight,
		AllowCycles:     true,
		AllowDuplicates: true,
		AllowSelfLoops:  true,
		Diagnostics:     validateYarnDiagnostics(doc),
	}
	valid := make(map[string]bool, len(doc.Passages))
	for _, p := range doc.Passages {
		valid[p.Title] = true
	}
	reachable := computeYarnReachable(doc)
	start := yarnStartTitle(doc)

	for i := range doc.Passages {
		p := &doc.Passages[i]
		jumps := extractPassageJumps(p, valid)
		validOut := 0
		for _, je := range jumps {
			if !je.Broken {
				validOut++
			}
		}
		hasStop := passageHasExplicitStop(p)
		isUnreachable := !reachable[p.Title]
		isDeadEnd := len(doc.Passages) > 1 && validOut == 0 && !hasStop

		var badges []GraphNodeBadge
		tone := GraphToneAccent
		if p.Title == start {
			badges = append(badges, GraphNodeBadge{Text: "START", Tone: GraphToneAdded})
			tone = GraphToneAdded
		}
		if isUnreachable {
			badges = append(badges, GraphNodeBadge{Text: "UNREACHABLE", Tone: GraphToneWarning})
			tone = GraphToneWarning
		} else if isDeadEnd {
			badges = append(badges, GraphNodeBadge{Text: "DEAD END", Tone: GraphToneWarning})
		} else if hasStop {
			badges = append(badges, GraphNodeBadge{Text: "END", Tone: GraphToneNeutral})
		}
		if p.Tags != "" {
			badges = append(badges, GraphNodeBadge{Text: truncateGraphText(p.Tags, 10), Tone: GraphToneAgent})
		}

		sub := firstYarnPreviewLine(p.Body)
		m.Nodes = append(m.Nodes, GraphNode{
			ID:       p.Title,
			Title:    p.Title,
			Subtitle: sub,
			Category: "passage",
			Tone:     tone,
			W:        206,
			H:        84,
			Inputs:   []GraphPort{{ID: "in", Label: "In", Dir: GraphPortIn, Kind: "yarn-flow", Multi: true}},
			Outputs:  []GraphPort{{ID: "out", Label: "Out", Dir: GraphPortOut, Kind: "yarn-flow", Multi: true}},
			Badges:   badges,
			Entry:    p.Title == start,
			Dimmed:   isUnreachable,
		})

		for ji, je := range jumps {
			if je.Broken {
				continue
			}
			lbl := je.ChoiceText
			if lbl == "" {
				lbl = "jump"
			}
			m.Edges = append(m.Edges, GraphEdge{
				ID:       fmt.Sprintf("yarn:%s:%d", p.Title, ji),
				FromNode: p.Title,
				FromPort: "out",
				ToNode:   je.To,
				ToPort:   "in",
				Label:    lbl,
				Dashed:   je.ChoiceText == "",
			})
		}
	}

	ApplyGraphPositions(m, e.yarn.positions)
	return m
}

func firstYarnPreviewLine(body string) string {
	for ln := range strings.SplitSeq(body, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		return t
	}
	return "(empty)"
}

// CommitYarnNodePositions records a coalesced single-step undoable layout move and persists it cleanly to editor metadata.
func (e *Editor) CommitYarnNodePositions(moved map[string]GraphPos) {
	if e == nil || e.yarn.doc == nil || len(moved) == 0 {
		return
	}
	before := cloneGraphPositions(e.yarn.positions)
	after := cloneGraphPositions(e.yarn.positions)
	for id, pos := range moved {
		after[id] = pos
	}
	if graphPositionsEqual(before, after) {
		return
	}
	e.History.Execute(&graphLayoutCmd{
		ed:     e,
		label:  "Move Yarn passages",
		target: func() *map[string]GraphPos { return &e.yarn.positions },
		key:    e.yarnLayoutKey,
		before: before,
		after:  after,
	})
}

// AutoLayoutYarn resets Yarn passage positions to deterministic left-to-right layout as one undoable command.
func (e *Editor) AutoLayoutYarn() {
	if e == nil || e.yarn.doc == nil || e.playing {
		return
	}
	m := e.YarnGraphModel()
	if m == nil {
		return
	}
	after := AutoLayoutGraph(m)
	before := cloneGraphPositions(e.yarn.positions)
	if graphPositionsEqual(before, after) {
		return
	}
	e.History.Execute(&graphLayoutCmd{
		ed:     e,
		label:  "Auto-layout Yarn dialogue",
		target: func() *map[string]GraphPos { return &e.yarn.positions },
		key:    e.yarnLayoutKey,
		before: before,
		after:  after,
	})
}

func (e *Editor) deleteYarnSelection(nodeIDs []string, edgeID string) error {
	if edgeID != "" {
		if rest, ok := strings.CutPrefix(edgeID, "yarn:"); ok {
			sep := strings.LastIndexByte(rest, ':')
			if sep > 0 {
				fromTitle := rest[:sep]
				if idx, err := strconv.Atoi(rest[sep+1:]); err == nil {
					return e.RemoveYarnJumpEdge(fromTitle, idx)
				}
			}
		}
	}
	if len(nodeIDs) == 0 {
		return nil
	}
	return e.editYarn("Remove Yarn selection", func(d *YarnDocument, pos map[string]GraphPos) error {
		delSet := make(map[string]bool, len(nodeIDs))
		for _, id := range nodeIDs {
			delSet[id] = true
		}
		remaining := make([]YarnPassage, 0, len(d.Passages))
		for _, p := range d.Passages {
			if delSet[p.Title] {
				delete(pos, p.Title)
				continue
			}
			remaining = append(remaining, p)
		}
		if len(remaining) == 0 {
			return errors.New("editor: cannot remove the last yarn passage")
		}
		d.Passages = remaining
		return nil
	})
}

// --- Lossless Deterministic Yarn Parser & Serializer ---

func parseYarnDoc(src string) (*YarnDocument, error) {
	norm := strings.ReplaceAll(src, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	lines := strings.Split(norm, "\n")

	const (
		stOutside = iota
		stHeaders
		stBody
	)
	state := stOutside
	var (
		doc        YarnDocument
		cur        YarnPassage
		curBody    []string
		curStartLn int
		seenTitle  = map[string]bool{}
	)
	for i, raw := range lines {
		lnNum := i + 1
		trimmed := strings.TrimSpace(raw)
		switch state {
		case stOutside:
			if trimmed == "" || strings.HasPrefix(trimmed, "//") {
				continue
			}
			if trimmed == "---" || trimmed == "===" {
				return nil, fmt.Errorf("yarn line %d: unexpected %q outside passage", lnNum, trimmed)
			}
			cur = YarnPassage{}
			curBody = nil
			curStartLn = lnNum
			state = stHeaders
			if err := applyYarnHeaderLine(&cur, trimmed, lnNum); err != nil {
				return nil, err
			}
		case stHeaders:
			if trimmed == "" || strings.HasPrefix(trimmed, "//") {
				continue
			}
			if trimmed == "---" {
				if cur.Title == "" {
					return nil, fmt.Errorf("yarn line %d: passage starting at line %d is missing title", lnNum, curStartLn)
				}
				if seenTitle[cur.Title] {
					return nil, fmt.Errorf("yarn line %d: duplicate passage title %q", lnNum, cur.Title)
				}
				seenTitle[cur.Title] = true
				state = stBody
				continue
			}
			if trimmed == "===" {
				return nil, fmt.Errorf("yarn line %d: unexpected '===' before '---'", lnNum)
			}
			if err := applyYarnHeaderLine(&cur, trimmed, lnNum); err != nil {
				return nil, err
			}
		case stBody:
			if trimmed == "===" {
				cur.Body = strings.Join(curBody, "\n")
				doc.Passages = append(doc.Passages, cur)
				state = stOutside
				continue
			}
			curBody = append(curBody, raw)
		}
	}
	if state == stHeaders {
		return nil, fmt.Errorf("yarn line %d: unterminated passage headers", curStartLn)
	}
	if state == stBody {
		return nil, fmt.Errorf("yarn line %d: unterminated passage %q (missing '===')", curStartLn, cur.Title)
	}
	if len(doc.Passages) == 0 {
		return nil, errors.New("yarn: script contains no passages")
	}
	return &doc, nil
}

func stripYarnHeaderComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '/' && i+1 < len(s) && s[i+1] == '/' {
			if i > 0 && s[i-1] == ':' {
				continue
			}
			return strings.TrimRightFunc(s[:i], unicode.IsSpace)
		}
	}
	return strings.TrimRightFunc(s, unicode.IsSpace)
}

func applyYarnHeaderLine(p *YarnPassage, trimmed string, lnNum int) error {
	colon := strings.IndexByte(trimmed, ':')
	if colon <= 0 {
		return fmt.Errorf("yarn line %d: invalid header %q", lnNum, trimmed)
	}
	key := strings.TrimSpace(trimmed[:colon])
	val := strings.TrimSpace(stripYarnHeaderComment(trimmed[colon+1:]))
	switch strings.ToLower(key) {
	case "title":
		if val == "" {
			return fmt.Errorf("yarn line %d: empty passage title", lnNum)
		}
		p.Title = val
	case "tags":
		p.Tags = val
	default:
		p.Headers = append(p.Headers, YarnHeader{Key: key, Value: val})
	}
	return nil
}

func encodeYarnDoc(doc *YarnDocument) string {
	if doc == nil {
		return ""
	}
	var b strings.Builder
	for i, p := range doc.Passages {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("title: ")
		b.WriteString(p.Title)
		b.WriteByte('\n')
		if p.Tags != "" {
			b.WriteString("tags: ")
			b.WriteString(p.Tags)
			b.WriteByte('\n')
		}
		for _, h := range p.Headers {
			b.WriteString(h.Key)
			b.WriteString(": ")
			b.WriteString(h.Value)
			b.WriteByte('\n')
		}
		b.WriteString("---\n")
		if p.Body != "" {
			b.WriteString(strings.TrimRight(p.Body, "\n"))
			b.WriteByte('\n')
		}
		b.WriteString("===\n")
	}
	return b.String()
}

func cloneYarnDoc(src *YarnDocument) *YarnDocument {
	if src == nil {
		return nil
	}
	out := &YarnDocument{
		Passages: make([]YarnPassage, len(src.Passages)),
	}
	for i, p := range src.Passages {
		p.Headers = slices.Clone(p.Headers)
		out.Passages[i] = p
	}
	return out
}

// YarnPanelView renders the Yarn Dialogue visual passage-graph editor panel whenever a *.yarn file is open.
func YarnPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.YarnOpen()
		},
		Then: func(cx *core.Scope) core.Node {
			return yarnPanel(cx, ed, rev)
		},
	}
}

func yarnPanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		header := core.View{
			TestID: "yarn-header",
			Style: core.Style{
				Height:         core.Pt(40),
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(0, 12),
				Gap:            8,
				Background:     p.Panel,
				Borders:        core.Edges{Bottom: 1},
				BorderColor:    p.Line,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.Text{
							TestID: "yarn-title",
							ContentFunc: func() string {
								_ = rev.Get()
								if sp := ed.YarnPath(); sp != "" {
									return path.Base(strings.ReplaceAll(sp, `\`, "/"))
								}
								return "dialogue.yarn"
							},
							Style: core.Style{FontSize: 13, FontWeight: 600, Color: p.TextPrimary},
						},
						core.Text{
							TestID: "yarn-meta",
							ContentFunc: func() string {
								_ = rev.Get()
								if ed.yarn.doc == nil {
									return ""
								}
								return ed.T("yarn.meta",
									l10n.Param("passages", len(ed.yarn.doc.Passages)),
								)
							},
							Style: core.Style{FontSize: 12, Color: p.TextFaint},
						},
						core.Show{
							When: func() bool {
								_ = rev.Get()
								return ed.YarnDirty()
							},
							Then: func(cx *core.Scope) core.Node {
								curPal := ed.Palette(cx)
								return core.View{
									TestID: "yarn-dirty-dot",
									Style:  core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: curPal.Changed.Fg},
								}
							},
						},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						specButton(p, "yarn-add-passage", func() string { return ed.T("yarn.addPassage") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing() || ed.yarn.doc == nil
						}, func() {
							used := make(map[string]bool, len(ed.yarn.doc.Passages))
							for _, ps := range ed.yarn.doc.Passages {
								used[ps.Title] = true
							}
							for n := len(ed.yarn.doc.Passages) + 1; ; n++ {
								title := fmt.Sprintf("Passage_%d", n)
								if !used[title] {
									ed.report(ed.AddYarnPassage(title, "", "Narrator: ..."))
									return
								}
							}
						}),
						specButton(p, "yarn-save", func() string { return ed.T("nodeGraph.save") }, true, func() bool {
							_ = rev.Get()
							return ed.Playing()
						}, func() {
							ed.report(ed.SaveYarn())
						}),
						specButton(p, "yarn-close", func() string { return ed.T("nodeGraph.close") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing()
						}, func() {
							ed.report(ed.CloseYarn())
						}),
					},
				},
			},
		}

		graphPane := nodeGraphCanvasView(cx, ed, rev, nodeGraphViewConfig{
			TestIDPrefix: "yarn",
			Canvas:       func() *NodeGraphCanvas { return ed.ensureYarnCanvas() },
			Model:        func() *NodeGraphModel { return ed.YarnGraphModel() },
			OnCommitDrag: ed.CommitYarnNodePositions,
			OnConnectWire: func(fromN, _, toN, _ string) error {
				return ed.AddYarnJumpEdge(fromN, toN, toN)
			},
			OnDelete:     ed.deleteYarnSelection,
			OnAutoLayout: ed.AutoLayoutYarn,
		})

		sidebar := yarnSidebar(cx, ed, rev, p)

		return core.View{
			TestID: "yarn-panel",
			Style: dockedStyle(cx, core.Style{
				Height:      core.Pt(404),
				Background:  p.Bg,
				Borders:     core.Edges{Top: 1},
				BorderColor: p.Line,
			}),
			Children: []core.Node{
				header,
				core.View{
					Style: core.Style{
						Direction: core.Row,
						FlexGrow:  1,
						FlexBasis: core.Pt(0),
						Overflow:  core.Hidden,
					},
					Children: []core.Node{
						graphPane,
						sidebar,
					},
				},
			},
		}
	})
}

func yarnSidebar(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], p theme.Palette) core.Node {
	// Keep draft state and focus outside rev-keyed Dynamic so multiline typing never remounts mid-keystroke or floods undo history.
	bodyDraft := core.NewSignal(cx, "")
	draftTitle := core.NewSignal(cx, "")
	draftTags := core.NewSignal(cx, "")
	draftDirty := core.NewSignal(cx, false)
	bodyFocused := core.NewSignal(cx, false)

	lookupSelected := func() (title, tags, body string, ok bool) {
		doc := ed.yarn.doc
		if doc == nil {
			return "", "", "", false
		}
		selID := ed.ensureYarnCanvas().PrimarySelectedNode()
		for i := range doc.Passages {
			if doc.Passages[i].Title == selID {
				return doc.Passages[i].Title, doc.Passages[i].Tags, doc.Passages[i].Body, true
			}
		}
		return "", "", "", false
	}

	selectedKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		t, _, _, ok := lookupSelected()
		if !ok {
			return ""
		}
		return t
	})

	cx.Effect(func() {
		_ = rev.Get()
		title, tags, body, ok := lookupSelected()
		cx.Untrack(func() {
			if !ok {
				draftTitle.Set("")
				draftTags.Set("")
				bodyDraft.Set("")
				draftDirty.Set(false)
				return
			}
			// Sync from model whenever switching passage or while not actively typing.
			if title != draftTitle.GetUntracked() || !bodyFocused.GetUntracked() {
				draftTitle.Set(title)
				draftTags.Set(tags)
				bodyDraft.Set(body)
				draftDirty.Set(false)
			}
		})
	})

	commitDraft := func() {
		if !draftDirty.GetUntracked() || ed.Playing() {
			return
		}
		title := draftTitle.GetUntracked()
		if title == "" {
			return
		}
		draftDirty.Set(false)
		ed.report(ed.UpdateYarnPassage(title, draftTags.GetUntracked(), bodyDraft.GetUntracked()))
	}

	editorSection := core.Dynamic(func(cx *core.Scope) core.Node {
		title := selectedKey.Get()
		if title == "" {
			return nil
		}
		curPal := ed.Palette(cx)
		input := specInputField(cx, ed, ui.Input{
			TestID:    "yarn-body-input",
			Label:     ed.T("yarn.body"),
			Multiline: true,
			Disabled:  func() bool { _ = rev.Get(); return ed.Playing() },
			Style: core.Style{
				Width:        core.Pct(100),
				MinHeight:    core.Pt(110),
				FontFamily:   core.FontMonospace,
				FontSize:     11.5,
				Color:        curPal.TextSecondary,
				Background:   curPal.Raised,
				BorderWidth:  1,
				BorderColor:  curPal.LineRaised,
				CornerRadius: 6,
				CaretColor:   curPal.Accent.Edge,
				Focus:        &core.Style{BorderColor: curPal.Accent.Edge},
			},
			Value: func() string {
				return bodyDraft.Get()
			},
			OnFocus: func() {
				bodyFocused.Set(true)
			},
			OnChange: func(next string) {
				bodyDraft.Set(next)
				draftDirty.Set(true)
			},
			OnBlur: func() {
				bodyFocused.Set(false)
				commitDraft()
			},
		})
		return core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				specSectionLabel(curPal, ed.T("yarn.passage")),
				core.Text{
					TestID:  "yarn-selected-title",
					Content: title,
					Style:   core.Style{FontSize: 12, FontWeight: 600, Color: curPal.TextPrimary},
				},
				input,
			},
		}
	})

	diagSection := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = rev.Get()
		curPal := ed.Palette(cx)
		if ed.yarn.doc == nil {
			return nil
		}
		diags := ed.YarnDiagnostics()
		if len(diags) == 0 {
			return nil
		}
		rows := make([]core.Node, 0, len(diags)+1)
		rows = append(rows, specSectionLabel(curPal, ed.T("nodeGraph.diagnostics")))
		for i, dg := range diags {
			target := dg.NodeID
			col := curPal.Warning.Fg
			if dg.Severity == GraphDiagError {
				col = curPal.Removed.Fg
			}
			rows = append(rows, core.View{
				TestID: fmt.Sprintf("yarn-diag-%d", i),
				Role:   core.RoleButton,
				OnPress: func(core.PressEvent) {
					if target != "" {
						ed.ensureYarnCanvas().SelectNode(target)
						ed.notify()
					}
				},
				Style: core.Style{
					Padding:      core.Symmetric(4, 6),
					CornerRadius: 6,
					Background:   curPal.Raised,
				},
				Children: []core.Node{
					core.Text{Content: dg.Message, Style: core.Style{FontSize: 11, Color: col}},
				},
			})
		}
		return core.View{Style: core.Style{Gap: 6}, Children: rows}
	})

	return core.View{
		TestID: "yarn-sidebar",
		Style: core.Style{
			Width:       core.Pt(300),
			Padding:     core.All(10),
			Background:  p.Panel,
			Borders:     core.Edges{Left: 1},
			BorderColor: p.Line,
		},
		Children: []core.Node{
			ui.ScrollView{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Gap: 8},
						Children: []core.Node{editorSection, diagSection},
					},
				},
			},
		},
	}
}

// yarnCmd applies and undoes Yarn dialogue edits.
type yarnCmd struct {
	ed                    *Editor
	label                 string
	before, after         *YarnDocument
	beforeMeta, afterMeta *yarnMeta
	beforeSaved           string
	afterSaved            string
	beforePos, afterPos   map[string]GraphPos
}

func (c *yarnCmd) Label() string { return c.label }
func (c *yarnCmd) Do()           { c.apply(c.after, c.afterMeta, c.afterSaved, c.afterPos) }
func (c *yarnCmd) Undo()         { c.apply(c.before, c.beforeMeta, c.beforeSaved, c.beforePos) }

func (c *yarnCmd) apply(doc *YarnDocument, meta *yarnMeta, saved string, pos map[string]GraphPos) {
	e := c.ed
	e.yarn.doc = cloneYarnDoc(doc)
	if meta != nil {
		e.yarn.meta = *meta
		e.yarn.saved = saved
	}
	if pos != nil || meta != nil {
		e.yarn.positions = cloneGraphPositions(pos)
	}
	e.updateYarnDirty()
	if e.yarn.canvas != nil {
		e.yarn.canvas.PruneSelection(e.YarnGraphModel())
	}
	e.Status = c.label
}
