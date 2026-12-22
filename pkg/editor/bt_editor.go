package editor

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// ErrNoBehaviorTree is returned by behavior tree edits when no *.bt.yaml document is open.
var ErrNoBehaviorTree = errors.New("editor: no behavior tree is open")

// BTNodeCategory classifies a Behavior Tree node type into Composite, Decorator, or Leaf.
type BTNodeCategory int

const (
	BTCategoryComposite BTNodeCategory = iota
	BTCategoryDecorator
	BTCategoryLeaf
)

// AllBTNodeTypes lists all 21 Behavior Tree node types defined by pkg/ai in stable UI order.
var AllBTNodeTypes = []ai.BTNodeType{
	// Composites (6)
	ai.BTNodeSequence,
	ai.BTNodeSelector,
	ai.BTNodeParallel,
	ai.BTNodeRandomSelector,
	ai.BTNodeRandomSequence,
	ai.BTNodeWeightedSelector,
	// Decorators (11)
	ai.BTNodeGuard,
	ai.BTNodeCooldown,
	ai.BTNodeTimeLimit,
	ai.BTNodeRetry,
	ai.BTNodeService,
	ai.BTNodeInverter,
	ai.BTNodeSucceeder,
	ai.BTNodeFailer,
	ai.BTNodeRepeater,
	ai.BTNodeUntilFail,
	ai.BTNodeBlackboardCondition,
	// Leaves (4)
	ai.BTNodeWait,
	ai.BTNodeAction,
	ai.BTNodeCondition,
	ai.BTNodeSubtree,
}

// BTNodeCategoryOf returns whether t is a composite, decorator, or leaf node.
func BTNodeCategoryOf(t ai.BTNodeType) BTNodeCategory {
	switch t {
	case ai.BTNodeSequence, ai.BTNodeSelector, ai.BTNodeParallel,
		ai.BTNodeRandomSelector, ai.BTNodeRandomSequence, ai.BTNodeWeightedSelector:
		return BTCategoryComposite
	case ai.BTNodeGuard, ai.BTNodeCooldown, ai.BTNodeTimeLimit, ai.BTNodeRetry,
		ai.BTNodeService, ai.BTNodeInverter, ai.BTNodeSucceeder, ai.BTNodeFailer,
		ai.BTNodeRepeater, ai.BTNodeUntilFail, ai.BTNodeBlackboardCondition:
		return BTCategoryDecorator
	default:
		return BTCategoryLeaf
	}
}

type btMeta struct {
	path    string
	relPath string
}

type btEditorState struct {
	doc       *ai.BehaviorTreeDoc
	meta      btMeta
	saved     []byte
	dirty     bool
	detached  []ai.BTNodeDoc
	positions map[string]GraphPos
	canvas    *NodeGraphCanvas
}

func isBehaviorTreeFile(relPath string) bool {
	lower := strings.ToLower(relPath)
	return strings.HasSuffix(lower, ".bt.yaml") || strings.HasSuffix(lower, ".bt.yml")
}

func (e *Editor) ensureBTCanvas() *NodeGraphCanvas {
	if e.bt.canvas == nil {
		e.bt.canvas = NewNodeGraphCanvas()
	}
	return e.bt.canvas
}

func btLayoutKeyFor(filePath, relPath string) string {
	if relPath != "" {
		return normalizeGraphLayoutKey(relPath)
	}
	if filePath != "" {
		return normalizeGraphLayoutKey(filePath)
	}
	return ""
}

func (e *Editor) btLayoutKey() string {
	return btLayoutKeyFor(e.bt.meta.path, e.bt.meta.relPath)
}

// BehaviorTreeOpen reports whether a *.bt.yaml document is open in the visual editor.
func (e *Editor) BehaviorTreeOpen() bool {
	return e != nil && e.bt.doc != nil
}

// BehaviorTree returns a deep clone of the open behavior tree document, or nil.
func (e *Editor) BehaviorTree() *ai.BehaviorTreeDoc {
	if e == nil || e.bt.doc == nil {
		return nil
	}
	return cloneBTDoc(e.bt.doc)
}

// BehaviorTreePath returns the OS file path of the open behavior tree, or "".
func (e *Editor) BehaviorTreePath() string {
	if e == nil {
		return ""
	}
	return e.bt.meta.path
}

// BehaviorTreeDirty reports whether the open behavior tree differs from its last opened or saved YAML.
func (e *Editor) BehaviorTreeDirty() bool {
	return e != nil && e.bt.doc != nil && e.bt.dirty
}

// BehaviorTreeCanvas returns the reusable NodeGraphCanvas backing the Behavior Tree editor.
func (e *Editor) BehaviorTreeCanvas() *NodeGraphCanvas {
	if e == nil {
		return nil
	}
	return e.ensureBTCanvas()
}

func (e *Editor) updateBTDirty() {
	if e == nil || e.bt.doc == nil {
		if e != nil {
			e.bt.dirty = false
		}
		return
	}
	if len(e.bt.detached) > 0 {
		e.bt.dirty = true
		return
	}
	data, err := ai.EncodeBehaviorTree(e.bt.doc)
	e.bt.dirty = err != nil || !bytes.Equal(data, e.bt.saved)
}

// OpenBehaviorTreeYAML parses data as a *.bt.yaml document and opens it in the visual editor.
func (e *Editor) OpenBehaviorTreeYAML(data []byte) error {
	return e.openBehaviorTree(data, "", "")
}

// OpenBehaviorTreeFile reads a *.bt.yaml file from disk and opens it in the visual editor.
func (e *Editor) OpenBehaviorTreeFile(filePath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	rel, _ := e.projectRel(filePath)
	return e.openBehaviorTree(data, filePath, rel)
}

// OpenBehaviorTreeProjectFile opens a project-relative *.bt.yaml file in the visual editor,
// refusing path traversal or symlink escapes outside the project root.
func (e *Editor) OpenBehaviorTreeProjectFile(relPath string) error {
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
	return e.openBehaviorTree(data, abs, relPath)
}

func (e *Editor) openBehaviorTree(data []byte, filePath, relPath string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	doc, err := ai.ParseBehaviorTreeWith(data, relPath)
	if err != nil {
		if filePath != "" {
			return fmt.Errorf("%s: %w", filePath, err)
		}
		return err
	}
	canonical, err := ai.EncodeBehaviorTree(doc)
	if err != nil {
		return err
	}
	label := "Open Behavior Tree"
	if relPath != "" {
		label += " " + relPath
	} else if filePath != "" {
		label += " " + filepath.Base(filePath)
	}
	beforeMeta := e.bt.meta
	afterMeta := btMeta{path: filePath, relPath: relPath}
	layoutKey := btLayoutKeyFor(filePath, relPath)
	loadedPos := e.LoadGraphLayout(layoutKey)
	e.History.Execute(&btCmd{
		ed:             e,
		label:          label,
		before:         cloneBTDoc(e.bt.doc),
		after:          cloneBTDoc(doc),
		beforeMeta:     &beforeMeta,
		afterMeta:      &afterMeta,
		beforeSaved:    slices.Clone(e.bt.saved),
		afterSaved:     canonical,
		beforePos:      cloneGraphPositions(e.bt.positions),
		afterPos:       cloneGraphPositions(loadedPos),
		beforeDetached: cloneBTNodeSlice(e.bt.detached),
		afterDetached:  nil,
	})
	c := e.ensureBTCanvas()
	c.fittedOnce = false
	c.SelectNode("root")
	e.revealPanelIfHiddenOrInactive(PanelBehaviorTree)
	e.notify()
	return nil
}

// CloseBehaviorTree closes the open behavior tree editor as an undoable command.
func (e *Editor) CloseBehaviorTree() error {
	if e == nil || e.bt.doc == nil {
		return nil
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	beforeMeta := e.bt.meta
	e.History.Execute(&btCmd{
		ed:             e,
		label:          "Close Behavior Tree",
		before:         cloneBTDoc(e.bt.doc),
		after:          nil,
		beforeMeta:     &beforeMeta,
		afterMeta:      &btMeta{},
		beforeSaved:    slices.Clone(e.bt.saved),
		afterSaved:     nil,
		beforePos:      cloneGraphPositions(e.bt.positions),
		afterPos:       nil,
		beforeDetached: cloneBTNodeSlice(e.bt.detached),
		afterDetached:  nil,
	})
	return nil
}

// SaveBehaviorTreeYAML validates and encodes the open behavior tree as canonical deterministic YAML.
// Refuses saving if detached nodes remain unconnected on the canvas so unattached work is never silently dropped.
func (e *Editor) SaveBehaviorTreeYAML() ([]byte, error) {
	if e == nil || e.bt.doc == nil {
		return nil, ErrNoBehaviorTree
	}
	if len(e.bt.detached) > 0 {
		return nil, fmt.Errorf("editor: behavior tree has %d detached node(s); connect or remove them before saving", len(e.bt.detached))
	}
	return ai.EncodeBehaviorTree(e.bt.doc)
}

// SaveBehaviorTreeFile writes the open behavior tree atomically to path and persists its layout metadata sidecar.
func (e *Editor) SaveBehaviorTreeFile(filePath string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	data, err := e.SaveBehaviorTreeYAML()
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filePath, data); err != nil {
		return err
	}
	e.bt.meta.path = filePath
	if rel, ok := e.projectRel(filePath); ok {
		e.bt.meta.relPath = rel
	}
	e.bt.saved = data
	e.bt.dirty = false
	if k := e.btLayoutKey(); k != "" && len(e.bt.positions) > 0 {
		_ = e.SaveGraphLayout(k, e.bt.positions)
	}
	e.filesRev++
	e.invalidateProjectIndex()
	e.Status = "Saved Behavior Tree " + filePath
	e.notify()
	e.CheckProblems()
	return nil
}

// SaveBehaviorTree saves the open behavior tree through OnSaveBehaviorTree or BehaviorTreePath.
func (e *Editor) SaveBehaviorTree() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	if e.OnSaveBehaviorTree != nil {
		data, err := e.SaveBehaviorTreeYAML()
		if err != nil {
			return err
		}
		if err := e.OnSaveBehaviorTree(data); err != nil {
			return err
		}
		e.bt.saved = data
		e.bt.dirty = false
		if k := e.btLayoutKey(); k != "" && len(e.bt.positions) > 0 {
			_ = e.SaveGraphLayout(k, e.bt.positions)
		}
		e.Status = "Saved Behavior Tree"
		e.notify()
		return nil
	}
	if e.bt.meta.path == "" {
		return errors.New("editor: no behavior tree path; open a *.bt.yaml file or set OnSaveBehaviorTree")
	}
	return e.SaveBehaviorTreeFile(e.bt.meta.path)
}

func (e *Editor) editBT(label string, mutate func(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.bt.doc == nil {
		return ErrNoBehaviorTree
	}
	next := cloneBTDoc(e.bt.doc)
	nextDetached := cloneBTNodeSlice(e.bt.detached)
	if err := mutate(next, &nextDetached); err != nil {
		return err
	}
	if reflect.DeepEqual(next, e.bt.doc) && reflect.DeepEqual(nextDetached, e.bt.detached) {
		return nil
	}
	e.History.Execute(&btCmd{
		ed:             e,
		label:          label,
		before:         cloneBTDoc(e.bt.doc),
		after:          next,
		beforeDetached: cloneBTNodeSlice(e.bt.detached),
		afterDetached:  nextDetached,
	})
	return nil
}

// --- Tree Path Resolution Helpers ---

func isValidPositiveWeight(w float64) bool {
	return !math.IsNaN(w) && !math.IsInf(w, 0) && w > 0
}

func btParseTopDetached(id string) (idx int, rest string, ok bool) {
	tail, hasPrefix := strings.CutPrefix(id, "detached:")
	if !hasPrefix {
		return -1, "", false
	}
	idxPart := tail
	if sep := strings.IndexByte(tail, '/'); sep >= 0 {
		idxPart = tail[:sep]
		rest = tail[sep+1:]
	}
	i, err := strconv.Atoi(idxPart)
	if err != nil || i < 0 {
		return -1, "", false
	}
	return i, rest, true
}

func btWalkSubpath(cur *ai.BTNodeDoc, rest string) *ai.BTNodeDoc {
	if cur == nil || rest == "" {
		return cur
	}
	for seg := range strings.SplitSeq(rest, "/") {
		if cur == nil {
			return nil
		}
		if seg == "c" {
			cur = cur.Child
			continue
		}
		idx, err := strconv.Atoi(seg)
		if err != nil || idx < 0 || idx >= len(cur.Children) {
			return nil
		}
		cur = &cur.Children[idx]
	}
	return cur
}

func btNodeAt(root *ai.BTNodeDoc, detached []ai.BTNodeDoc, id string) *ai.BTNodeDoc {
	if id == "root" {
		return root
	}
	if dIdx, rest, ok := btParseTopDetached(id); ok {
		if dIdx < 0 || dIdx >= len(detached) {
			return nil
		}
		return btWalkSubpath(&detached[dIdx], rest)
	}
	rest, ok := strings.CutPrefix(id, "root/")
	if !ok {
		return nil
	}
	return btWalkSubpath(root, rest)
}

func btParentOf(id string) (parentID string, childIdx int, isDecoratorChild bool, ok bool) {
	if id == "root" {
		return "", -1, false, false
	}
	sep := strings.LastIndexByte(id, '/')
	if sep <= 0 {
		// Top-level "detached:<idx>" has no parent; nested "detached:<idx>/..." has a slash and a parent.
		return "", -1, false, false
	}
	parentID = id[:sep]
	seg := id[sep+1:]
	if seg == "c" {
		return parentID, -1, true, true
	}
	idx, err := strconv.Atoi(seg)
	if err != nil || idx < 0 {
		return "", -1, false, false
	}
	return parentID, idx, false, true
}

func btIsAncestorOrSelf(ancestorID, descendantID string) bool {
	if ancestorID == descendantID {
		return true
	}
	return strings.HasPrefix(descendantID, ancestorID+"/")
}

// AddBTChildNode appends or attaches node under parentID (a composite or an empty decorator) as an undoable command,
// returning the new node's ID.
func (e *Editor) AddBTChildNode(parentID string, node ai.BTNodeDoc) (string, error) {
	var newID string
	err := e.editBT("Add BT "+string(node.Type), func(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error {
		if parentID == "" {
			parentID = "root"
		}
		parent := btNodeAt(&d.Root, *detached, parentID)
		if parent == nil {
			return fmt.Errorf("editor: BT parent node %q not found", parentID)
		}
		cat := BTNodeCategoryOf(parent.Type)
		switch cat {
		case BTCategoryComposite:
			if parent.Type == ai.BTNodeWeightedSelector && !isValidPositiveWeight(node.Weight) {
				node.Weight = 1
			}
			if parent.Type != ai.BTNodeWeightedSelector {
				node.Weight = 0
			}
			parent.Children = append(parent.Children, cloneBTNode(node))
			newID = fmt.Sprintf("%s/%d", parentID, len(parent.Children)-1)
			return nil
		case BTCategoryDecorator:
			if parent.Child != nil {
				return fmt.Errorf("editor: decorator %q already has a child (single-child limit)", parentID)
			}
			c := cloneBTNode(node)
			c.Weight = 0
			parent.Child = &c
			newID = parentID + "/c"
			return nil
		default:
			return fmt.Errorf("editor: leaf node %q cannot accept children", parentID)
		}
	})
	return newID, err
}

// AddBTDetachedNode creates a detached BT node on the canvas that can be wired to any compatible parent port.
func (e *Editor) AddBTDetachedNode(node ai.BTNodeDoc) (string, error) {
	var newID string
	err := e.editBT("Add detached BT "+string(node.Type), func(_ *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error {
		*detached = append(*detached, cloneBTNode(node))
		newID = fmt.Sprintf("detached:%d", len(*detached)-1)
		return nil
	})
	return newID, err
}

// WireBTNode connects parentID -> childID, reparenting childID's subtree under parentID while strictly enforcing
// tree acyclicity, leaf rejection, and single-child decorator limits.
func (e *Editor) WireBTNode(parentID, childID string) error {
	return e.editBT("Wire BT "+parentID+" -> "+childID, func(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error {
		if parentID == childID {
			return errors.New("editor: cannot connect a behavior tree node to itself")
		}
		if childID == "root" {
			return errors.New("editor: cannot reparent the behavior tree root")
		}
		if btIsAncestorOrSelf(childID, parentID) {
			return errors.New("editor: connection would create a cycle in the behavior tree")
		}
		parent := btNodeAt(&d.Root, *detached, parentID)
		if parent == nil {
			return fmt.Errorf("editor: BT parent node %q not found", parentID)
		}
		child := btNodeAt(&d.Root, *detached, childID)
		if child == nil {
			return fmt.Errorf("editor: BT child node %q not found", childID)
		}
		cat := BTNodeCategoryOf(parent.Type)
		if cat == BTCategoryLeaf {
			return fmt.Errorf("editor: leaf node %q cannot accept child connections", parentID)
		}
		if cat == BTCategoryDecorator && parent.Child != nil {
			return fmt.Errorf("editor: decorator %q already has a child (single-child limit)", parentID)
		}

		// Extract child subtree first, then attach under parent (re-resolving parent after slice removal).
		moved := cloneBTNode(*child)
		if dIdx, rest, isDet := btParseTopDetached(childID); isDet && rest == "" {
			*detached = slices.Delete(*detached, dIdx, dIdx+1)
			// Re-resolve parent if parent was a detached tree (or descendant) after dIdx.
			if pIdx, pRest, pIsDet := btParseTopDetached(parentID); pIsDet && pIdx > dIdx {
				if pRest == "" {
					parentID = fmt.Sprintf("detached:%d", pIdx-1)
				} else {
					parentID = fmt.Sprintf("detached:%d/%s", pIdx-1, pRest)
				}
			}
		} else {
			oldParentID, oldIdx, isDec, ok := btParentOf(childID)
			if !ok {
				return fmt.Errorf("editor: cannot detach %q", childID)
			}
			oldParent := btNodeAt(&d.Root, *detached, oldParentID)
			if oldParent == nil {
				return fmt.Errorf("editor: old parent %q not found", oldParentID)
			}
			if isDec {
				oldParent.Child = nil
			} else {
				oldParent.Children = slices.Delete(oldParent.Children, oldIdx, oldIdx+1)
				// Adjust parentID if parentID was a sibling after oldIdx under oldParentID.
				parentID = adjustBTPathAfterDelete(parentID, oldParentID, oldIdx)
			}
		}

		targetParent := btNodeAt(&d.Root, *detached, parentID)
		if targetParent == nil {
			return fmt.Errorf("editor: BT parent %q no longer valid after move", parentID)
		}
		if BTNodeCategoryOf(targetParent.Type) == BTCategoryDecorator {
			moved.Weight = 0
			targetParent.Child = &moved
		} else {
			if targetParent.Type == ai.BTNodeWeightedSelector && !isValidPositiveWeight(moved.Weight) {
				moved.Weight = 1
			} else if targetParent.Type != ai.BTNodeWeightedSelector {
				moved.Weight = 0
			}
			targetParent.Children = append(targetParent.Children, moved)
		}
		return nil
	})
}

func adjustBTPathAfterDelete(targetID, parentID string, deletedIdx int) string {
	prefix := parentID + "/"
	rest, ok := strings.CutPrefix(targetID, prefix)
	if !ok {
		return targetID
	}
	seg := rest
	tail := ""
	if sep := strings.IndexByte(rest, '/'); sep >= 0 {
		seg = rest[:sep]
		tail = rest[sep:]
	}
	idx, err := strconv.Atoi(seg)
	if err != nil || idx <= deletedIdx {
		return targetID
	}
	return fmt.Sprintf("%s/%d%s", parentID, idx-1, tail)
}

func removeBTNodeFromTree(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc, nodeID string, relinkChildren bool) error {
	if dIdx, rest, isDet := btParseTopDetached(nodeID); isDet && rest == "" {
		if dIdx < 0 || dIdx >= len(*detached) {
			return fmt.Errorf("editor: detached BT node %q not found", nodeID)
		}
		removed := (*detached)[dIdx]
		*detached = slices.Delete(*detached, dIdx, dIdx+1)
		if relinkChildren {
			if removed.Child != nil {
				c := cloneBTNode(*removed.Child)
				c.Weight = 0
				*detached = append(*detached, c)
			} else {
				for _, ch := range removed.Children {
					c := cloneBTNode(ch)
					c.Weight = 0
					*detached = append(*detached, c)
				}
			}
		}
		return nil
	}
	if nodeID == "root" {
		if relinkChildren {
			if d.Root.Child != nil {
				promoted := cloneBTNode(*d.Root.Child)
				promoted.Weight = 0
				d.Root = promoted
				return nil
			}
			if len(d.Root.Children) == 1 {
				promoted := cloneBTNode(d.Root.Children[0])
				promoted.Weight = 0
				d.Root = promoted
				return nil
			}
		}
		return errors.New("editor: cannot remove the root node without a single child to promote")
	}
	parentID, idx, isDec, ok := btParentOf(nodeID)
	if !ok {
		return fmt.Errorf("editor: invalid BT node ID %q", nodeID)
	}
	parent := btNodeAt(&d.Root, *detached, parentID)
	if parent == nil {
		return fmt.Errorf("editor: BT parent %q not found", parentID)
	}
	var removed ai.BTNodeDoc
	if isDec {
		if parent.Child == nil {
			return fmt.Errorf("editor: BT node %q not found", nodeID)
		}
		removed = *parent.Child
		if relinkChildren && removed.Child != nil {
			promoted := cloneBTNode(*removed.Child)
			promoted.Weight = 0
			parent.Child = &promoted
		} else if relinkChildren && len(removed.Children) >= 1 {
			// Promote the first child to the single-child decorator and preserve extra children as detached nodes.
			promoted := cloneBTNode(removed.Children[0])
			promoted.Weight = 0
			parent.Child = &promoted
			for _, extra := range removed.Children[1:] {
				c := cloneBTNode(extra)
				c.Weight = 0
				*detached = append(*detached, c)
			}
		} else {
			parent.Child = nil
		}
		return nil
	}
	if idx < 0 || idx >= len(parent.Children) {
		return fmt.Errorf("editor: BT node %q not found", nodeID)
	}
	removed = parent.Children[idx]
	var replacement []ai.BTNodeDoc
	if relinkChildren {
		if removed.Child != nil {
			promoted := cloneBTNode(*removed.Child)
			if parent.Type == ai.BTNodeWeightedSelector && !isValidPositiveWeight(promoted.Weight) {
				promoted.Weight = 1
			} else if parent.Type != ai.BTNodeWeightedSelector {
				promoted.Weight = 0
			}
			replacement = []ai.BTNodeDoc{promoted}
		} else if len(removed.Children) > 0 {
			replacement = make([]ai.BTNodeDoc, len(removed.Children))
			for i, ch := range removed.Children {
				c := cloneBTNode(ch)
				if parent.Type == ai.BTNodeWeightedSelector && !isValidPositiveWeight(c.Weight) {
					c.Weight = 1
				} else if parent.Type != ai.BTNodeWeightedSelector {
					c.Weight = 0
				}
				replacement[i] = c
			}
		}
	}
	next := make([]ai.BTNodeDoc, 0, len(parent.Children)-1+len(replacement))
	next = append(next, parent.Children[:idx]...)
	next = append(next, replacement...)
	next = append(next, parent.Children[idx+1:]...)
	parent.Children = next
	return nil
}

// RemoveBTNode deletes nodeID from the behavior tree as an undoable command.
// When relinkChildren is true, a deleted decorator's child or composite's children are spliced up into the parent
// (preserving excess children of a multi-child composite under a single-child decorator as detached nodes).
func (e *Editor) RemoveBTNode(nodeID string, relinkChildren bool) error {
	return e.editBT("Remove BT node "+nodeID, func(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error {
		return removeBTNodeFromTree(d, detached, nodeID, relinkChildren)
	})
}

// DetachBTNode disconnects childID from its parent and places its subtree into the canvas detached workspace.
func (e *Editor) DetachBTNode(childID string) error {
	return e.editBT("Detach BT node "+childID, func(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error {
		if childID == "root" {
			return errors.New("editor: cannot detach the behavior tree root")
		}
		parentID, idx, isDec, ok := btParentOf(childID)
		if !ok {
			return fmt.Errorf("editor: node %q is not attached to a parent", childID)
		}
		parent := btNodeAt(&d.Root, *detached, parentID)
		if parent == nil {
			return fmt.Errorf("editor: BT parent %q not found", parentID)
		}
		var moved ai.BTNodeDoc
		if isDec {
			if parent.Child == nil {
				return fmt.Errorf("editor: BT node %q not found", childID)
			}
			moved = cloneBTNode(*parent.Child)
			parent.Child = nil
		} else {
			if idx < 0 || idx >= len(parent.Children) {
				return fmt.Errorf("editor: BT node %q not found", childID)
			}
			moved = cloneBTNode(parent.Children[idx])
			parent.Children = slices.Delete(parent.Children, idx, idx+1)
		}
		moved.Weight = 0
		*detached = append(*detached, moved)
		return nil
	})
}

// ReorderBTChild moves child fromIdx to toIdx under composite parentID as an undoable command.
func (e *Editor) ReorderBTChild(parentID string, fromIdx, toIdx int) error {
	return e.editBT("Reorder BT child", func(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error {
		parent := btNodeAt(&d.Root, *detached, parentID)
		if parent == nil {
			return fmt.Errorf("editor: BT parent %q not found", parentID)
		}
		if fromIdx < 0 || fromIdx >= len(parent.Children) || toIdx < 0 || toIdx >= len(parent.Children) {
			return errors.New("editor: BT child index out of range")
		}
		if fromIdx == toIdx {
			return nil
		}
		item := parent.Children[fromIdx]
		children := slices.Delete(parent.Children, fromIdx, fromIdx+1)
		children = slices.Insert(children, toIdx, item)
		parent.Children = children
		return nil
	})
}

// UpdateBTNode applies fn to nodeID as an undoable command.
func (e *Editor) UpdateBTNode(nodeID string, fn func(*ai.BTNodeDoc)) error {
	return e.editBT("Edit BT node "+nodeID, func(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error {
		n := btNodeAt(&d.Root, *detached, nodeID)
		if n == nil {
			return fmt.Errorf("editor: BT node %q not found", nodeID)
		}
		fn(n)
		return nil
	})
}

// AddBTBlackboardKey adds a typed Blackboard key declaration as an undoable command.
func (e *Editor) AddBTBlackboardKey(entry ai.BTBlackboardKeyDoc) error {
	return e.editBT("Add Blackboard key "+entry.Key, func(d *ai.BehaviorTreeDoc, _ *[]ai.BTNodeDoc) error {
		entry.Key = strings.TrimSpace(entry.Key)
		if entry.Key == "" {
			return errors.New("editor: blackboard key must not be empty")
		}
		for _, k := range d.Blackboard {
			if k.Key == entry.Key {
				return fmt.Errorf("editor: blackboard key %q already exists", entry.Key)
			}
		}
		if _, ok := entry.Type.Kind(); !ok {
			return fmt.Errorf("editor: unknown blackboard type %q", entry.Type)
		}
		d.Blackboard = append(d.Blackboard, cloneBTBlackboardEntry(entry))
		return nil
	})
}

// UpdateBTBlackboardKey replaces blackboard entry index as an undoable command.
func (e *Editor) UpdateBTBlackboardKey(index int, entry ai.BTBlackboardKeyDoc) error {
	return e.editBT("Edit Blackboard key "+entry.Key, func(d *ai.BehaviorTreeDoc, _ *[]ai.BTNodeDoc) error {
		if index < 0 || index >= len(d.Blackboard) {
			return fmt.Errorf("editor: blackboard index %d out of range", index)
		}
		entry.Key = strings.TrimSpace(entry.Key)
		if entry.Key == "" {
			return errors.New("editor: blackboard key must not be empty")
		}
		if _, ok := entry.Type.Kind(); !ok {
			return fmt.Errorf("editor: unknown blackboard type %q", entry.Type)
		}
		for i, k := range d.Blackboard {
			if i != index && k.Key == entry.Key {
				return fmt.Errorf("editor: blackboard key %q already exists", entry.Key)
			}
		}
		d.Blackboard[index] = cloneBTBlackboardEntry(entry)
		return nil
	})
}

// RemoveBTBlackboardKey deletes blackboard key by name as an undoable command.
func (e *Editor) RemoveBTBlackboardKey(key string) error {
	return e.editBT("Remove Blackboard key "+key, func(d *ai.BehaviorTreeDoc, _ *[]ai.BTNodeDoc) error {
		idx := slices.IndexFunc(d.Blackboard, func(k ai.BTBlackboardKeyDoc) bool { return k.Key == key })
		if idx < 0 {
			return fmt.Errorf("editor: blackboard key %q not found", key)
		}
		d.Blackboard = slices.Delete(d.Blackboard, idx, idx+1)
		return nil
	})
}

// BehaviorTreeDiagnostics validates the open behavior tree and returns node-attached error/warning diagnostics.
func (e *Editor) BehaviorTreeDiagnostics() []GraphDiagnostic {
	if e == nil || e.bt.doc == nil {
		return nil
	}
	return validateBTDiagnostics(e.bt.doc, e.bt.detached, e.bt.meta.relPath)
}

func validateBTDiagnostics(doc *ai.BehaviorTreeDoc, detached []ai.BTNodeDoc, relPath string) []GraphDiagnostic {
	var diags []GraphDiagnostic
	if doc == nil {
		return nil
	}
	declaredKeys := make(map[string]ai.BlackboardKind, len(doc.Blackboard))
	for i, k := range doc.Blackboard {
		if k.Key == "" {
			diags = append(diags, GraphDiagnostic{Field: fmt.Sprintf("blackboard[%d].key", i), Severity: GraphDiagError, Message: "blackboard key must not be empty"})
			continue
		}
		if _, dup := declaredKeys[k.Key]; dup {
			diags = append(diags, GraphDiagnostic{Field: fmt.Sprintf("blackboard[%d].key", i), Severity: GraphDiagError, Message: fmt.Sprintf("duplicate blackboard key %q", k.Key)})
		}
		if kind, ok := k.Type.Kind(); ok {
			declaredKeys[k.Key] = kind
		} else {
			diags = append(diags, GraphDiagnostic{Field: fmt.Sprintf("blackboard[%d].type", i), Severity: GraphDiagError, Message: fmt.Sprintf("invalid blackboard type %q", k.Type)})
		}
	}

	var walk func(n *ai.BTNodeDoc, nodeID string, inWeighted bool)
	walk = func(n *ai.BTNodeDoc, nodeID string, inWeighted bool) {
		if n == nil {
			return
		}
		if inWeighted && !isValidPositiveWeight(n.Weight) {
			diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "weight", Severity: GraphDiagError, Message: "weighted_selector child requires positive weight"})
		}
		switch n.Type {
		case ai.BTNodeSequence, ai.BTNodeSelector, ai.BTNodeParallel, ai.BTNodeRandomSelector, ai.BTNodeRandomSequence, ai.BTNodeWeightedSelector:
			if len(n.Children) == 0 {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "children", Severity: GraphDiagError, Message: fmt.Sprintf("%s composite requires at least one child", n.Type)})
			}
			for i := range n.Children {
				walk(&n.Children[i], fmt.Sprintf("%s/%d", nodeID, i), n.Type == ai.BTNodeWeightedSelector)
			}
		case ai.BTNodeInverter, ai.BTNodeSucceeder, ai.BTNodeFailer, ai.BTNodeUntilFail:
			if n.Child == nil {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "child", Severity: GraphDiagError, Message: fmt.Sprintf("%s decorator requires a child", n.Type)})
			} else {
				walk(n.Child, nodeID+"/c", false)
			}
		case ai.BTNodeRepeater, ai.BTNodeRetry:
			if n.Count < 0 {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "count", Severity: GraphDiagError, Message: fmt.Sprintf("%s count must be >= 0", n.Type)})
			}
			if n.Child == nil {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "child", Severity: GraphDiagError, Message: fmt.Sprintf("%s decorator requires a child", n.Type)})
			} else {
				walk(n.Child, nodeID+"/c", false)
			}
		case ai.BTNodeCooldown, ai.BTNodeTimeLimit:
			if strings.TrimSpace(n.Duration) == "" {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "duration", Severity: GraphDiagError, Message: fmt.Sprintf("%s requires duration", n.Type)})
			} else if !strings.HasPrefix(n.Duration, "${") {
				d, err := time.ParseDuration(n.Duration)
				if err != nil || d < 0 || (n.Type == ai.BTNodeTimeLimit && d <= 0) {
					diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "duration", Severity: GraphDiagError, Message: fmt.Sprintf("invalid duration %q", n.Duration)})
				}
			}
			if n.Child == nil {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "child", Severity: GraphDiagError, Message: fmt.Sprintf("%s decorator requires a child", n.Type)})
			} else {
				walk(n.Child, nodeID+"/c", false)
			}
		case ai.BTNodeGuard:
			if strings.TrimSpace(n.Condition) == "" {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "condition", Severity: GraphDiagError, Message: "guard requires a condition"})
			}
			if n.Child == nil {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "child", Severity: GraphDiagError, Message: "guard decorator requires a child"})
			} else {
				walk(n.Child, nodeID+"/c", false)
			}
		case ai.BTNodeService:
			if strings.TrimSpace(n.Service) == "" {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "service", Severity: GraphDiagError, Message: "service requires a callback name"})
			}
			if n.Child == nil {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "child", Severity: GraphDiagError, Message: "service decorator requires a child"})
			} else {
				walk(n.Child, nodeID+"/c", false)
			}
		case ai.BTNodeBlackboardCondition:
			if strings.TrimSpace(n.Key) == "" {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "key", Severity: GraphDiagError, Message: "blackboard_condition requires a key"})
			} else if len(declaredKeys) > 0 {
				if _, ok := declaredKeys[n.Key]; !ok {
					diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "key", Severity: GraphDiagWarning, Message: fmt.Sprintf("unknown blackboard key %q", n.Key)})
				}
			}
			if !n.Op.Valid() {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "op", Severity: GraphDiagError, Message: fmt.Sprintf("invalid blackboard_condition op %q", n.Op)})
			} else if n.Op.NeedsValue() && n.Value == nil {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "value", Severity: GraphDiagError, Message: fmt.Sprintf("op %q requires a value", n.Op)})
			}
			if n.Child != nil {
				walk(n.Child, nodeID+"/c", false)
			}
		case ai.BTNodeWait:
			if strings.TrimSpace(n.Duration) == "" {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "duration", Severity: GraphDiagError, Message: "wait requires duration"})
			} else if !strings.HasPrefix(n.Duration, "${") {
				if d, err := time.ParseDuration(n.Duration); err != nil || d < 0 {
					diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "duration", Severity: GraphDiagError, Message: fmt.Sprintf("invalid wait duration %q", n.Duration)})
				}
			}
		case ai.BTNodeAction:
			if strings.TrimSpace(n.Action) == "" {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "action", Severity: GraphDiagError, Message: "action node requires action name"})
			}
		case ai.BTNodeCondition:
			if strings.TrimSpace(n.Condition) == "" {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "condition", Severity: GraphDiagError, Message: "condition node requires condition name"})
			}
		case ai.BTNodeSubtree:
			if strings.TrimSpace(n.Path) == "" {
				diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "path", Severity: GraphDiagError, Message: "subtree node requires path"})
			} else if relPath != "" {
				curClean := normalizeGraphLayoutKey(relPath)
				targetClean := normalizeGraphLayoutKey(n.Path)
				resolvedRel := normalizeGraphLayoutKey(path.Join(path.Dir(curClean), targetClean))
				if targetClean == curClean || resolvedRel == curClean {
					diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "path", Severity: GraphDiagError, Message: "subtree self-cycle detected"})
				}
			}
		default:
			diags = append(diags, GraphDiagnostic{NodeID: nodeID, Field: "type", Severity: GraphDiagError, Message: fmt.Sprintf("unknown BT node type %q", n.Type)})
		}
	}

	walk(&doc.Root, "root", false)
	for i := range detached {
		dID := fmt.Sprintf("detached:%d", i)
		diags = append(diags, GraphDiagnostic{
			NodeID:   dID,
			Severity: GraphDiagWarning,
			Message:  "detached node is not connected to the tree root",
		})
		walk(&detached[i], dID, false)
	}
	hasErr := false
	for _, dg := range diags {
		if dg.Severity == GraphDiagError {
			hasErr = true
			break
		}
	}
	if !hasErr {
		if err := ai.ValidateBehaviorTree(doc); err != nil {
			diags = append(diags, GraphDiagnostic{
				Severity: GraphDiagError,
				Message:  err.Error(),
			})
		}
	}
	return diags
}

// BehaviorTreeGraphModel builds the hierarchical top-down NodeGraphModel for the open Behavior Tree.
func (e *Editor) BehaviorTreeGraphModel() *NodeGraphModel {
	if e == nil || e.bt.doc == nil {
		return nil
	}
	m := &NodeGraphModel{
		LayoutDir:       GraphLayoutTopDown,
		AllowCycles:     false,
		AllowDuplicates: false,
		AllowSelfLoops:  false,
		Diagnostics:     validateBTDiagnostics(e.bt.doc, e.bt.detached, e.bt.meta.relPath),
	}

	var addTree func(n *ai.BTNodeDoc, nodeID string, isRoot bool, dimmed bool)
	addTree = func(n *ai.BTNodeDoc, nodeID string, isRoot bool, dimmed bool) {
		cat := BTNodeCategoryOf(n.Type)
		title := n.Name
		if title == "" {
			title = string(n.Type)
		}
		sub, badges, tone := btNodeVisualMeta(n, cat)
		if isRoot {
			badges = append([]GraphNodeBadge{{Text: "ROOT", Tone: GraphToneAdded}}, badges...)
		}

		var inputs []GraphPort
		if !isRoot {
			inputs = []GraphPort{{ID: "in", Label: "Parent", Dir: GraphPortIn, Kind: "bt-node", Multi: true}}
		}
		var outputs []GraphPort
		switch cat {
		case BTCategoryComposite:
			outputs = []GraphPort{{ID: "children", Label: "Children", Dir: GraphPortOut, Kind: "bt-node", Multi: true}}
		case BTCategoryDecorator:
			outputs = []GraphPort{{ID: "child", Label: "Child", Dir: GraphPortOut, Kind: "bt-node", Multi: false}}
		}

		m.Nodes = append(m.Nodes, GraphNode{
			ID:       nodeID,
			Title:    title,
			Subtitle: sub,
			Category: string(n.Type),
			Tone:     tone,
			W:        184,
			H:        76,
			Inputs:   inputs,
			Outputs:  outputs,
			Badges:   badges,
			Entry:    isRoot,
			Dimmed:   dimmed,
		})

		if n.Child != nil {
			childID := nodeID + "/c"
			addTree(n.Child, childID, false, dimmed)
			m.Edges = append(m.Edges, GraphEdge{
				ID:       "bt:" + nodeID + "->" + childID,
				FromNode: nodeID,
				FromPort: "child",
				ToNode:   childID,
				ToPort:   "in",
			})
		}
		for i := range n.Children {
			childID := fmt.Sprintf("%s/%d", nodeID, i)
			addTree(&n.Children[i], childID, false, dimmed)
			lbl := fmt.Sprintf("#%d", i+1)
			if n.Type == ai.BTNodeWeightedSelector && n.Children[i].Weight > 0 {
				lbl = fmt.Sprintf("w=%.1f", n.Children[i].Weight)
			}
			m.Edges = append(m.Edges, GraphEdge{
				ID:       "bt:" + nodeID + "->" + childID,
				FromNode: nodeID,
				FromPort: "children",
				ToNode:   childID,
				ToPort:   "in",
				Label:    lbl,
			})
		}
	}

	addTree(&e.bt.doc.Root, "root", true, false)
	for i := range e.bt.detached {
		addTree(&e.bt.detached[i], fmt.Sprintf("detached:%d", i), false, true)
	}
	ApplyGraphPositions(m, e.bt.positions)
	return m
}

func btNodeVisualMeta(n *ai.BTNodeDoc, cat BTNodeCategory) (sub string, badges []GraphNodeBadge, tone GraphTone) {
	switch cat {
	case BTCategoryComposite:
		tone = GraphToneAccent
		badges = append(badges, GraphNodeBadge{Text: "COMP", Tone: GraphToneAccent})
		sub = string(n.Type)
		if n.Type == ai.BTNodeParallel && n.Policy != "" {
			sub += " · " + string(n.Policy)
		}
	case BTCategoryDecorator:
		tone = GraphToneChanged
		badges = append(badges, GraphNodeBadge{Text: "DEC", Tone: GraphToneChanged})
		switch n.Type {
		case ai.BTNodeGuard:
			sub = "guard: " + n.Condition
		case ai.BTNodeCooldown:
			sub = "cooldown: " + n.Duration
		case ai.BTNodeTimeLimit:
			sub = "limit: " + n.Duration
		case ai.BTNodeRetry:
			sub = fmt.Sprintf("retry ×%d", n.Count)
		case ai.BTNodeRepeater:
			if n.Count == 0 {
				sub = "repeat ∞"
			} else {
				sub = fmt.Sprintf("repeat ×%d", n.Count)
			}
		case ai.BTNodeService:
			sub = "service: " + n.Service
		case ai.BTNodeBlackboardCondition:
			sub = fmt.Sprintf("bb %s %s", n.Key, n.Op)
			if n.Abort != "" && n.Abort != ai.AbortNone {
				badges = append(badges, GraphNodeBadge{Text: "ABORT:" + strings.ToUpper(string(n.Abort)), Tone: GraphToneWarning})
			}
		default:
			sub = string(n.Type)
		}
	default:
		tone = GraphToneAdded
		badges = append(badges, GraphNodeBadge{Text: "LEAF", Tone: GraphToneAdded})
		switch n.Type {
		case ai.BTNodeAction:
			sub = "action: " + n.Action
		case ai.BTNodeCondition:
			sub = "cond: " + n.Condition
		case ai.BTNodeWait:
			sub = "wait: " + n.Duration
		case ai.BTNodeSubtree:
			sub = "subtree: " + n.Path
			tone = GraphToneAgent
			badges = []GraphNodeBadge{{Text: "SUBTREE", Tone: GraphToneAgent}}
		}
	}
	return sub, badges, tone
}

// CommitBTNodePositions records a coalesced single-step undoable layout move and persists it cleanly to editor metadata.
func (e *Editor) CommitBTNodePositions(moved map[string]GraphPos) {
	if e == nil || e.bt.doc == nil || len(moved) == 0 {
		return
	}
	before := cloneGraphPositions(e.bt.positions)
	after := cloneGraphPositions(e.bt.positions)
	for id, pos := range moved {
		after[id] = pos
	}
	if graphPositionsEqual(before, after) {
		return
	}
	e.History.Execute(&graphLayoutCmd{
		ed:     e,
		label:  "Move Behavior Tree nodes",
		target: func() *map[string]GraphPos { return &e.bt.positions },
		key:    e.btLayoutKey,
		before: before,
		after:  after,
	})
}

// AutoLayoutBehaviorTree applies deterministic top-down tree layout as one undoable command.
func (e *Editor) AutoLayoutBehaviorTree() {
	if e == nil || e.bt.doc == nil || e.playing {
		return
	}
	m := e.BehaviorTreeGraphModel()
	if m == nil {
		return
	}
	after := AutoLayoutGraph(m)
	before := cloneGraphPositions(e.bt.positions)
	if graphPositionsEqual(before, after) {
		return
	}
	e.History.Execute(&graphLayoutCmd{
		ed:     e,
		label:  "Auto-layout Behavior Tree",
		target: func() *map[string]GraphPos { return &e.bt.positions },
		key:    e.btLayoutKey,
		before: before,
		after:  after,
	})
}

func (e *Editor) deleteBTSelection(nodeIDs []string, edgeID string) error {
	if edgeID != "" {
		if rest, ok := strings.CutPrefix(edgeID, "bt:"); ok {
			if _, childID, ok := strings.Cut(rest, "->"); ok && childID != "" {
				return e.DetachBTNode(childID)
			}
		}
	}
	if len(nodeIDs) == 0 {
		return nil
	}
	// Deduplicate and drop any node whose ancestor is also selected.
	var targets []string
	for _, id := range nodeIDs {
		if id == "" || slices.Contains(targets, id) {
			continue
		}
		covered := false
		for _, other := range nodeIDs {
			if other != id && btIsAncestorOrSelf(other, id) {
				covered = true
				break
			}
		}
		if !covered {
			targets = append(targets, id)
		}
	}
	// Sort deeper paths first and descending sibling/detached indices so earlier deletes never shift later paths.
	slices.SortFunc(targets, btDeleteSortOrder)
	return e.editBT("Remove BT selection", func(d *ai.BehaviorTreeDoc, detached *[]ai.BTNodeDoc) error {
		relink := len(targets) == 1
		for _, id := range targets {
			if err := removeBTNodeFromTree(d, detached, id, relink); err != nil {
				return err
			}
		}
		return nil
	})
}

func btDeleteSortOrder(a, b string) int {
	da := strings.Count(a, "/")
	db := strings.Count(b, "/")
	if da != db {
		return db - da // deeper first
	}
	if aIdx, aRest, aDet := btParseTopDetached(a); aDet && aRest == "" {
		if bIdx, bRest, bDet := btParseTopDetached(b); bDet && bRest == "" {
			return bIdx - aIdx // descending detached index
		}
	}
	pa, ia, _, oka := btParentOf(a)
	pb, ib, _, okb := btParentOf(b)
	if oka && okb && pa == pb {
		return ib - ia // descending sibling index
	}
	return strings.Compare(b, a)
}

// BehaviorTreePanelView renders the Behavior Tree visual editor panel (hierarchical tree canvas,
// quick Composite/Decorator/Leaf node creators, selected node summary, typed Blackboard panel, and live diagnostics).
func BehaviorTreePanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.BehaviorTreeOpen()
		},
		Then: func(cx *core.Scope) core.Node {
			return btPanel(cx, ed, rev)
		},
	}
}

func btPanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		header := core.View{
			TestID: "bt-header",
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
							TestID: "bt-title",
							ContentFunc: func() string {
								_ = rev.Get()
								if sp := ed.BehaviorTreePath(); sp != "" {
									return path.Base(strings.ReplaceAll(sp, `\`, "/"))
								}
								if ed.bt.doc != nil && ed.bt.doc.Name != "" {
									return ed.bt.doc.Name
								}
								return "tree.bt.yaml"
							},
							Style: core.Style{FontSize: 13, FontWeight: 600, Color: p.TextPrimary},
						},
						core.Text{
							TestID: "bt-meta",
							ContentFunc: func() string {
								_ = rev.Get()
								if ed.bt.doc == nil {
									return ""
								}
								return ed.T("bt.meta",
									l10n.Param("keys", len(ed.bt.doc.Blackboard)),
								)
							},
							Style: core.Style{FontSize: 12, Color: p.TextFaint},
						},
						core.Show{
							When: func() bool {
								_ = rev.Get()
								return ed.BehaviorTreeDirty()
							},
							Then: func(cx *core.Scope) core.Node {
								curPal := ed.Palette(cx)
								return core.View{
									TestID: "bt-dirty-dot",
									Style:  core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: curPal.Changed.Fg},
								}
							},
						},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						specButton(p, "bt-add-sequence", func() string { return ed.T("bt.addComposite") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing() || ed.bt.doc == nil
						}, func() {
							parent := ed.ensureBTCanvas().PrimarySelectedNode()
							_, err := ed.AddBTChildNode(parent, ai.BTNodeDoc{Type: ai.BTNodeSequence, Name: "Sequence"})
							ed.report(err)
						}),
						specButton(p, "bt-add-decorator", func() string { return ed.T("bt.addDecorator") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing() || ed.bt.doc == nil
						}, func() {
							parent := ed.ensureBTCanvas().PrimarySelectedNode()
							_, err := ed.AddBTChildNode(parent, ai.BTNodeDoc{Type: ai.BTNodeInverter, Name: "Inverter"})
							ed.report(err)
						}),
						specButton(p, "bt-add-leaf", func() string { return ed.T("bt.addLeaf") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing() || ed.bt.doc == nil
						}, func() {
							parent := ed.ensureBTCanvas().PrimarySelectedNode()
							_, err := ed.AddBTChildNode(parent, ai.BTNodeDoc{Type: ai.BTNodeAction, Action: "idle"})
							ed.report(err)
						}),
						specButton(p, "bt-save", func() string { return ed.T("nodeGraph.save") }, true, func() bool {
							_ = rev.Get()
							return ed.Playing()
						}, func() {
							ed.report(ed.SaveBehaviorTree())
						}),
						specButton(p, "bt-close", func() string { return ed.T("nodeGraph.close") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing()
						}, func() {
							ed.report(ed.CloseBehaviorTree())
						}),
					},
				},
			},
		}

		graphPane := nodeGraphCanvasView(cx, ed, rev, nodeGraphViewConfig{
			TestIDPrefix:  "bt",
			Canvas:        func() *NodeGraphCanvas { return ed.ensureBTCanvas() },
			Model:         func() *NodeGraphModel { return ed.BehaviorTreeGraphModel() },
			OnCommitDrag:  ed.CommitBTNodePositions,
			OnConnectWire: func(fromN, _, toN, _ string) error { return ed.WireBTNode(fromN, toN) },
			OnDelete:      ed.deleteBTSelection,
			OnAutoLayout:  ed.AutoLayoutBehaviorTree,
		})

		sidebar := btSidebar(cx, ed, rev, p)

		return core.View{
			TestID: "bt-panel",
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

func btSidebar(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], p theme.Palette) core.Node {
	content := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = rev.Get()
		curPal := ed.Palette(cx)
		doc := ed.bt.doc
		if doc == nil {
			return nil
		}
		var sections []core.Node
		selID := ed.ensureBTCanvas().PrimarySelectedNode()
		if selNode := btNodeAt(&doc.Root, ed.bt.detached, selID); selNode != nil {
			sections = append(sections,
				specSectionLabel(curPal, ed.T("bt.selectedNode")),
				core.Text{
					TestID:  "bt-selected-type",
					Content: fmt.Sprintf("%s (%s)", selNode.Type, selID),
					Style:   core.Style{FontSize: 12, FontWeight: 600, Color: curPal.TextPrimary},
				},
			)
		}

		// Typed Blackboard panel.
		sections = append(sections,
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					specSectionLabel(curPal, ed.T("bt.blackboard")),
					specPanelButton(curPal, specPanelButtonSpec{
						TestID:  "bt-bb-add",
						Icon:    lucide.Plus,
						Label:   ed.T("bt.addBlackboardKey"),
						Variant: specBtnQuiet,
						Compact: true,
						Disabled: func() bool {
							return ed.Playing()
						},
						OnPress: func() {
							used := make(map[string]bool, len(doc.Blackboard))
							for _, k := range doc.Blackboard {
								used[k.Key] = true
							}
							for n := len(doc.Blackboard) + 1; ; n++ {
								keyName := fmt.Sprintf("key_%d", n)
								if !used[keyName] {
									ed.report(ed.AddBTBlackboardKey(ai.BTBlackboardKeyDoc{Key: keyName, Type: ai.BBTypeBool}))
									return
								}
							}
						},
					}),
				},
			},
		)
		if len(doc.Blackboard) == 0 {
			sections = append(sections, core.Text{
				TestID:  "bt-bb-empty",
				Content: ed.T("bt.noBlackboard"),
				Style:   core.Style{FontSize: 11.5, Color: curPal.TextFaint},
			})
		} else {
			for i, entry := range doc.Blackboard {
				kName := entry.Key
				defStr := ""
				if entry.Default != nil {
					defStr = fmt.Sprintf(" = %v", *entry.Default)
				}
				sections = append(sections, core.View{
					TestID: fmt.Sprintf("bt-bb-row-%d", i),
					Style: core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Padding:      core.Symmetric(4, 6),
						CornerRadius: 6,
						Background:   curPal.Raised,
						Gap:          6,
					},
					Children: []core.Node{
						core.Text{Content: kName + defStr, Style: core.Style{FlexGrow: 1, FontSize: 11.5, FontWeight: 600, Color: curPal.TextPrimary}},
						core.Text{Content: string(entry.Type), Style: core.Style{FontSize: 11, FontFamily: core.FontMonospace, Color: curPal.TextMuted}},
						specPanelButton(curPal, specPanelButtonSpec{
							TestID:  fmt.Sprintf("bt-bb-del-%d", i),
							Icon:    lucide.X,
							Label:   ed.T("bt.removeBlackboardKey", l10n.Param("key", kName)),
							Variant: specBtnQuiet,
							Compact: true,
							Disabled: func() bool {
								return ed.Playing()
							},
							OnPress: func() {
								ed.report(ed.RemoveBTBlackboardKey(kName))
							},
						}),
					},
				})
			}
		}

		// Live diagnostics.
		diags := ed.BehaviorTreeDiagnostics()
		if len(diags) > 0 {
			sections = append(sections, specSectionLabel(curPal, ed.T("nodeGraph.diagnostics")))
			for i, dg := range diags {
				target := dg.NodeID
				col := curPal.Warning.Fg
				if dg.Severity == GraphDiagError {
					col = curPal.Removed.Fg
				}
				sections = append(sections, core.View{
					TestID: fmt.Sprintf("bt-diag-%d", i),
					Role:   core.RoleButton,
					OnPress: func(core.PressEvent) {
						if target != "" {
							ed.ensureBTCanvas().SelectNode(target)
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
		}
		return core.View{Style: core.Style{Gap: 8}, Children: sections}
	})

	return core.View{
		TestID: "bt-sidebar",
		Style: core.Style{
			Width:       core.Pt(300),
			Padding:     core.All(10),
			Background:  p.Panel,
			Borders:     core.Edges{Left: 1},
			BorderColor: p.Line,
		},
		Children: []core.Node{
			ui.ScrollView{
				Style:    core.Style{FlexGrow: 1},
				Children: []core.Node{content},
			},
		},
	}
}

// btCmd applies and undoes Behavior Tree edits.
type btCmd struct {
	ed             *Editor
	label          string
	before, after  *ai.BehaviorTreeDoc
	beforeMeta     *btMeta
	afterMeta      *btMeta
	beforeSaved    []byte
	afterSaved     []byte
	beforePos      map[string]GraphPos
	afterPos       map[string]GraphPos
	beforeDetached []ai.BTNodeDoc
	afterDetached  []ai.BTNodeDoc
}

func (c *btCmd) Label() string { return c.label }
func (c *btCmd) Do() {
	c.apply(c.after, c.afterMeta, c.afterSaved, c.afterPos, c.afterDetached)
}
func (c *btCmd) Undo() {
	c.apply(c.before, c.beforeMeta, c.beforeSaved, c.beforePos, c.beforeDetached)
}

func (c *btCmd) apply(doc *ai.BehaviorTreeDoc, meta *btMeta, saved []byte, pos map[string]GraphPos, detached []ai.BTNodeDoc) {
	e := c.ed
	e.bt.doc = cloneBTDoc(doc)
	e.bt.detached = cloneBTNodeSlice(detached)
	if meta != nil {
		e.bt.meta = *meta
		e.bt.saved = slices.Clone(saved)
		e.bt.positions = cloneGraphPositions(pos)
	}
	e.updateBTDirty()
	if e.bt.canvas != nil {
		e.bt.canvas.PruneSelection(e.BehaviorTreeGraphModel())
	}
	e.Status = c.label
}

func cloneBTDoc(src *ai.BehaviorTreeDoc) *ai.BehaviorTreeDoc {
	if src == nil {
		return nil
	}
	out := &ai.BehaviorTreeDoc{
		Version: src.Version,
		Name:    src.Name,
		Root:    cloneBTNode(src.Root),
	}
	if src.Params != nil {
		out.Params = cloneBTAnyMap(src.Params)
	}
	if src.Blackboard != nil {
		out.Blackboard = make([]ai.BTBlackboardKeyDoc, len(src.Blackboard))
		for i, b := range src.Blackboard {
			out.Blackboard[i] = cloneBTBlackboardEntry(b)
		}
	}
	return out
}

func cloneBTBlackboardEntry(src ai.BTBlackboardKeyDoc) ai.BTBlackboardKeyDoc {
	out := src
	if src.Default != nil {
		v := cloneBTAny(*src.Default)
		out.Default = &v
	}
	return out
}

func cloneBTNode(src ai.BTNodeDoc) ai.BTNodeDoc {
	out := src
	if src.Value != nil {
		v := cloneBTAny(*src.Value)
		out.Value = &v
	}
	if src.Params != nil {
		out.Params = cloneBTAnyMap(src.Params)
	}
	if src.Keys != nil {
		out.Keys = maps.Clone(src.Keys)
	}
	if src.Child != nil {
		c := cloneBTNode(*src.Child)
		out.Child = &c
	}
	if src.Children != nil {
		out.Children = cloneBTNodeSlice(src.Children)
	}
	return out
}

func cloneBTNodeSlice(src []ai.BTNodeDoc) []ai.BTNodeDoc {
	if src == nil {
		return nil
	}
	out := make([]ai.BTNodeDoc, len(src))
	for i := range src {
		out[i] = cloneBTNode(src[i])
	}
	return out
}

func cloneBTAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneBTAny(v)
	}
	return out
}

func cloneBTAny(v any) any {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case []any:
		cp := make([]any, len(x))
		for i := range x {
			cp[i] = cloneBTAny(x[i])
		}
		return cp
	case map[string]any:
		return cloneBTAnyMap(x)
	default:
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Slice && !rv.IsNil() {
			cp := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
			for i := 0; i < rv.Len(); i++ {
				elem := rv.Index(i)
				if elem.Kind() == reflect.Interface || elem.Kind() == reflect.Slice || elem.Kind() == reflect.Map {
					cloned := cloneBTAny(elem.Interface())
					if cloned != nil {
						cp.Index(i).Set(reflect.ValueOf(cloned))
					}
				} else {
					cp.Index(i).Set(elem)
				}
			}
			return cp.Interface()
		}
		return v
	}
}
