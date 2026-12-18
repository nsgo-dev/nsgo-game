package editor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// SetObjectGroups replaces objectID's group list through History (single undoable step).
// Every group name is validated with sceneformat.ValidGroupName; valid names are sorted and deduplicated.
// When objectID names an instanced or inherited object, it records an override on its instance or inheriting scene.
func (e *Editor) SetObjectGroups(objectID string, groups []string) error {
	if e.playing {
		return ErrPlaying
	}
	if err := e.checkAgentTouchLock(objectID); err != nil {
		return err
	}
	if err := e.checkObjectNotPausedByPlan(objectID); err != nil {
		return err
	}
	norm, err := normalizeEditorGroups(groups)
	if err != nil {
		return err
	}
	obj, _, _ := e.FindObject(objectID)
	if obj == nil {
		if info := e.ObjectOverrideInfo(objectID); info.Origin != ObjectLocal {
			return e.editObjectOverride(objectID, e.T("inspectorExtra.cmdSetGroups", l10n.Param("id", objectID)), 2, func(ov *sceneformat.ObjectOverride, resolved, _ *sceneformat.ObjectDoc) error {
				cur, _ := normalizeEditorGroups(resolved.Groups)
				if slices.Equal(cur, norm) {
					return nil
				}
				ov.Groups = sceneformat.Strings(norm...)
				return nil
			})
		}
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	oldNorm, _ := normalizeEditorGroups(obj.Groups)
	if slices.Equal(oldNorm, norm) && slices.Equal(obj.Groups, norm) {
		return nil
	}
	e.History.Execute(&setObjectGroupsCmd{
		ed:        e,
		objectID:  objectID,
		oldGroups: slices.Clone(obj.Groups),
		newGroups: norm,
	})
	return nil
}

// AddObjectGroup adds group to objectID's group list through History (single undoable step).
// It rejects malformed group names with an error and is a no-op if objectID already carries group.
func (e *Editor) AddObjectGroup(objectID, group string) error {
	if !sceneformat.ValidGroupName(group) {
		return fmt.Errorf("editor: invalid group name %q (start with an ASCII letter or underscore; use letters, digits, underscores, or hyphens)", group)
	}
	o, _ := e.FindResolvedObject(objectID)
	if o == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	if slices.Contains(o.Groups, group) {
		return nil
	}
	next := append(slices.Clone(o.Groups), group)
	return e.SetObjectGroups(objectID, next)
}

// RemoveObjectGroup removes group from objectID's group list through History (single undoable step).
// It is a no-op if objectID does not carry group.
func (e *Editor) RemoveObjectGroup(objectID, group string) error {
	o, _ := e.FindResolvedObject(objectID)
	if o == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	if !slices.Contains(o.Groups, group) {
		return nil
	}
	next := make([]string, 0, len(o.Groups)-1)
	for _, g := range o.Groups {
		if g != group {
			next = append(next, g)
		}
	}
	return e.SetObjectGroups(objectID, next)
}

func normalizeEditorGroups(groups []string) ([]string, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		if !sceneformat.ValidGroupName(g) {
			return nil, fmt.Errorf("editor: invalid group name %q (start with an ASCII letter or underscore; use letters, digits, underscores, or hyphens)", g)
		}
		out = append(out, g)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

type setObjectGroupsCmd struct {
	ed        *Editor
	objectID  string
	oldGroups []string
	newGroups []string
}

func (c *setObjectGroupsCmd) Label() string {
	return c.ed.T("inspectorExtra.cmdSetGroups", l10n.Param("id", c.objectID))
}

func (c *setObjectGroupsCmd) Do() {
	obj, _, _ := c.ed.FindObject(c.objectID)
	if obj == nil {
		return
	}
	obj.Groups = slices.Clone(c.newGroups)
	c.ed.Status = c.ed.T("inspectorExtra.statusUpdatedGroups", l10n.Param("id", c.objectID))
}

func (c *setObjectGroupsCmd) Undo() {
	obj, _, _ := c.ed.FindObject(c.objectID)
	if obj == nil {
		return
	}
	obj.Groups = slices.Clone(c.oldGroups)
}

func inspectorGroupsSection(
	cx *core.Scope,
	ed *Editor,
	rev *core.Signal[uint64],
	objID string,
	obj *sceneformat.ObjectDoc,
	filtering bool,
	filterQuery string,
	disabled func() bool,
	controlWithRevert func(overrideKey, fieldLabel string, ctrl core.Node) core.Node,
) core.Node {
	if obj == nil {
		return nil
	}
	spec := ed.Palette(cx)
	sectionTitle := ed.T("inspector.section.groups")
	groups := slices.Clone(obj.Groups)
	slices.Sort(groups)
	groups = slices.Compact(groups)

	matchTokens := make([]string, 0, len(groups)+3)
	matchTokens = append(matchTokens, "group", "groups", ed.T("inspector.groups"))
	matchTokens = append(matchTokens, groups...)
	if filtering && !matchesInspectorFilter(filterQuery, sectionTitle, "", matchTokens...) {
		return nil
	}

	var rows []core.Node
	if len(groups) == 0 {
		rows = append(rows, core.Text{
			TestID:  "inspector-groups-empty",
			Content: ed.T("inspector.noGroups"),
			Style: core.Style{
				FontSize: 12,
				Color:    spec.TextFaint,
			},
		})
	} else {
		var chips []core.Node
		for _, g := range groups {
			groupName := g
			del := removeButton(
				"inspector-group-"+groupName+"-remove",
				ed.T("inspector.removeGroup", l10n.Param("name", groupName)),
				disabled,
				func() { ed.report(ed.RemoveObjectGroup(objID, groupName)) },
			)
			chips = append(chips, core.View{
				TestID: "inspector-group-" + groupName,
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          4,
					Padding:      core.Edges{Left: 8, Right: 4, Top: 2, Bottom: 2},
					Background:   spec.Raised,
					BorderWidth:  theme.BorderWidth,
					BorderColor:  spec.LineRaised,
					CornerRadius: theme.RadiusControl,
				},
				Children: []core.Node{
					core.Text{
						Content:  groupName,
						MaxLines: 1,
						Style: core.Style{
							FontSize: 12,
							Color:    spec.TextPrimary,
						},
					},
					del,
				},
			})
		}
		rows = append(rows, core.View{
			TestID:   "inspector-groups-list",
			Children: []core.Node{ui.Wrap{Children: chips}},
		})
	}

	addRow := addGroupRow(cx, ed, objID, disabled)
	rows = append(rows, controlWithRevert("groups", ed.T("inspector.groups"), addRow))

	return inspectorTitledSection(
		cx, ed, rev, "groups", "inspector-groups", sectionTitle, "", len(groups),
		func() int {
			if _, bad := ed.inspectorFieldProblemFor(objID, "", "groups"); bad {
				return 1
			}
			return 0
		},
		func() int {
			if _, ok := ed.inspectorReviewChangeFor(objID, "", "groups"); ok {
				return 1
			}
			return 0
		},
		nil, filtering, rows,
	)
}

func addGroupRow(cx *core.Scope, ed *Editor, objID string, disabled func() bool) core.Node {
	spec := ed.Palette(cx)
	draft := core.NewSignal(cx, "")
	errText := core.NewSignal(cx, "")
	add := func() {
		name := strings.TrimSpace(draft.Get())
		if err := ed.AddObjectGroup(objID, name); err != nil {
			errText.Set(err.Error())
			ed.report(err)
			return
		}
		draft.Set("")
		errText.Set("")
	}
	return core.View{
		Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							ui.Input{
								TestID:      "inspector-add-group-name",
								Label:       ed.T("inspector.newGroupName"),
								Placeholder: ed.T("inspector.newGroup"),
								Disabled:    disabled,
								Value:       draft.Get,
								OnChange: func(v string) {
									draft.Set(v)
									if errText.Get() != "" {
										errText.Set("")
									}
								},
								OnSubmit: func(string) { add() },
							},
						},
					},
					ui.IconButton{
						TestID:   "inspector-add-group",
						Icon:     lucide.Plus,
						Label:    ed.T("inspector.addGroup"),
						Disabled: disabled,
						OnPress:  add,
					},
				},
			},
			core.Dynamic(func(*core.Scope) core.Node {
				msg := errText.Get()
				if msg == "" {
					return nil
				}
				return core.Text{
					TestID:  "inspector-add-group-error",
					Content: msg,
					Style: core.Style{
						FontSize: 11,
						Color:    spec.Problem().Fg,
					},
				}
			}),
		},
	}
}
