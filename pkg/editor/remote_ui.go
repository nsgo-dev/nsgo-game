package editor

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func newRemoteSnapMemo(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) (*core.Memo[uint64], *core.Memo[*RemoteSnapshot]) {
	tick := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return ed.remoteSeq()
	})
	snap := core.NewMemo(cx, func() *RemoteSnapshot {
		_ = tick.Get()
		return ed.remoteSnapshotShared()
	})
	return tick, snap
}

type remoteTreeNodeKind int

const (
	remoteNodeLayer remoteTreeNodeKind = iota
	remoteNodeSpawnedHeader
	remoteNodeEntity
	remoteNodeTaken
)

type remoteTreeKey struct {
	kind  remoteTreeNodeKind
	id    string
	layer string
}

// remotePlayBarView renders the live Play Mode control bar below the main toolbar while connected to (or connecting to) a running game over MCP.
// It provides the live/paused status pill, Pause/Resume, Step 1, Step N, Time Scale segmented controls, Refresh, and Disconnect.
func remotePlayBarView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	remoteTick, snapMemo := newRemoteSnapMemo(cx, ed, rev)
	return core.Show{
		When: func() bool {
			snap := snapMemo.Get()
			return snap.Connected || snap.Connecting
		},
		Then: func(cx *core.Scope) core.Node {
			scaleBtn := func(scale float64, label string) core.Node {
				id := fmt.Sprintf("remote-timescale-%g", scale)
				return ui.ToggleButton{
					TestID: id,
					Text:   label,
					Label:  ed.T("remote.setTimeScaleLabel", l10n.Param("scale", label)),
					Disabled: func() bool {
						snap := snapMemo.Get()
						return !snap.Connected || snap.Loop == nil
					},
					On: func() bool {
						snap := snapMemo.Get()
						return snap.Loop != nil && math.Abs(snap.Loop.TimeScale-scale) < 1e-6
					},
					OnChange: func(on bool) {
						if on {
							ed.dispatchRemoteAction(cx, func() error {
								return ed.RemoteSetTimeScale(scale)
							})
						}
					},
				}
			}

			return core.View{
				TestID: "remote-play-bar",
				Style: core.Style{
					Direction:      core.Row,
					Wrap:           core.Wrap,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 12),
					Gap:            8,
					Borders:        core.Edges{Bottom: 1},
				},
				StyleFunc: func() core.Style {
					snap := snapMemo.Get()
					if snap.Loop != nil && snap.Loop.Paused {
						return core.Style{
							Background:  ui.Alpha(colors.Warn(), 0.08),
							BorderColor: ui.Alpha(colors.Warn(), 0.4),
						}
					}
					return core.Style{
						Background:  ui.Alpha(colors.Up(), 0.08),
						BorderColor: ui.Alpha(colors.Up(), 0.4),
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								TestID: "remote-status-pill",
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          6,
									Padding:      core.Symmetric(3, 10),
									CornerRadius: 12,
									Borders:      core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
								},
								StyleFunc: func() core.Style {
									snap := snapMemo.Get()
									if snap.Loop != nil && snap.Loop.Paused {
										return core.Style{
											Background:  ui.Alpha(colors.Warn(), 0.14),
											BorderColor: ui.Alpha(colors.Warn(), 0.5),
										}
									}
									return core.Style{
										Background:  ui.Alpha(colors.Up(), 0.14),
										BorderColor: ui.Alpha(colors.Up(), 0.5),
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
										StyleFunc: func() core.Style {
											snap := snapMemo.Get()
											if snap.Loop != nil && snap.Loop.Paused {
												return core.Style{Background: colors.Warn()}
											}
											return core.Style{Background: colors.Up()}
										},
									},
									core.Text{
										TestID: "remote-status-pill-text",
										ContentFunc: func() string {
											snap := snapMemo.Get()
											if snap.Connecting && !snap.Connected {
												return ed.T("remote.status.connecting")
											}
											if snap.Loop == nil {
												return ed.T("remote.status.connectedLive")
											}
											if snap.Loop.Paused {
												return ed.T("remote.status.pausedFrame", l10n.Param("frame", snap.Loop.Steps))
											}
											if math.Abs(snap.Loop.TimeScale-1) > 1e-6 {
												return ed.T("remote.status.playingLiveScale", l10n.Param("scale", fmt.Sprintf("%g", snap.Loop.TimeScale)))
											}
											return ed.T("remote.status.playingLive")
										},
										Style: core.Style{FontSize: 11, FontWeight: 600, Color: colors.Text()},
									},
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.Button{
								TestID: "remote-pause-resume",
								TextFunc: func() string {
									snap := snapMemo.Get()
									if snap.Loop != nil && snap.Loop.Paused {
										return ed.T("remote.resume")
									}
									return ed.T("remote.pause")
								},
								LabelFunc: func() string {
									snap := snapMemo.Get()
									if snap.Loop != nil && snap.Loop.Paused {
										return ed.T("remote.resumeLabel", l10n.Param("key", cx.KeyLabel("mod+shift+p")))
									}
									return ed.T("remote.pauseLabel", l10n.Param("key", cx.KeyLabel("mod+shift+p")))
								},
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									snap := snapMemo.Get()
									return !snap.Connected || snap.Loop == nil
								},
								OnPress: func() {
									snap := ed.remoteSnapshotShared()
									paused := snap.Loop != nil && snap.Loop.Paused
									ed.dispatchRemoteAction(cx, func() error {
										if paused {
											return ed.RemoteResume()
										}
										return ed.RemotePause()
									})
								},
							},
							ui.Button{
								TestID:  "remote-step-1",
								Text:    ed.T("remote.step"),
								Label:   ed.T("remote.stepLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									snap := snapMemo.Get()
									return !snap.Connected || snap.Loop == nil
								},
								OnPress: func() {
									ed.dispatchRemoteAction(cx, func() error {
										_, err := ed.RemoteStep(1)
										return err
									})
								},
							},
							ui.NumberInput{
								TestID: "remote-step-count",
								Label:  ed.T("remote.stepCountLabel"),
								Min:    1,
								Max:    float64(gamemcp.MaxLoopSteps),
								Step:   1,
								Style:  core.Style{Width: core.Pt(86)},
								Disabled: func() bool {
									snap := snapMemo.Get()
									return !snap.Connected || snap.Loop == nil
								},
								Value: func() float64 {
									_ = remoteTick.Get()
									return float64(ed.remoteStepCount())
								},
								OnChange: func(v float64) {
									ed.setRemoteStepCount(int(math.Round(v)))
								},
							},
							ui.Button{
								TestID:  "remote-step-n",
								Text:    ed.T("remote.stepN"),
								Label:   ed.T("remote.stepNLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									snap := snapMemo.Get()
									return !snap.Connected || snap.Loop == nil
								},
								OnPress: func() {
									n := ed.remoteStepCount()
									ed.dispatchRemoteAction(cx, func() error {
										_, err := ed.RemoteStep(n)
										return err
									})
								},
							},
							ui.ToggleGroup{
								TestID: "remote-timescale-group",
								Label:  ed.T("remote.timeScaleLabel"),
								Children: []core.Node{
									scaleBtn(0.25, "0.25×"),
									scaleBtn(0.5, "0.5×"),
									scaleBtn(1, "1×"),
									scaleBtn(2, "2×"),
								},
							},
							ui.ToggleButton{
								TestID: "remote-pick-toggle",
								Icon:   lucide.MousePointerClick,
								Text:   ed.T("remote.select"),
								Label:  ed.T("remote.selectLabel"),
								Disabled: func() bool {
									return !snapMemo.Get().Connected
								},
								On: func() bool {
									_ = remoteTick.Get()
									return ed.RemotePickMode()
								},
								OnChange: func(on bool) {
									ed.SetRemotePickMode(on)
								},
							},
							ui.ToggleButton{
								TestID: "remote-free-camera-toggle",
								Icon:   lucide.Video,
								Text:   ed.T("remote.freeCamera"),
								Label:  ed.T("remote.freeCameraLabel"),
								Disabled: func() bool {
									return !snapMemo.Get().Connected
								},
								On: func() bool {
									_ = remoteTick.Get()
									return ed.RemoteFreeCamera()
								},
								OnChange: func(on bool) {
									ed.dispatchRemoteAction(cx, func() error {
										return ed.SetRemoteFreeCamera(on)
									})
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.Button{
								TestID: "remote-movie-btn",
								Icon: func() *core.SVG {
									if snapMemo.Get().MovieRecording {
										return lucide.Square()
									}
									return lucide.Video()
								},
								TextFunc: func() string {
									if snapMemo.Get().MovieRecording {
										return ed.T("remote.movieStop")
									}
									return ed.T("remote.movieRecord")
								},
								LabelFunc: func() string {
									if snapMemo.Get().MovieRecording {
										return ed.T("remote.movieStopLabel")
									}
									return ed.T("remote.movieRecordLabel")
								},
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									snap := snapMemo.Get()
									return !snap.Connected || snap.Loop == nil
								},
								OnPress: func() {
									recording := ed.remoteSnapshotShared().MovieRecording
									ed.dispatchRemoteAction(cx, func() error {
										if recording {
											_, err := ed.RemoteStopMovie()
											return err
										}
										return ed.RemoteStartMovie("", 0, 0)
									})
								},
							},
							ui.Button{
								TestID:  "remote-mark-btn",
								Icon:    lucide.Flag,
								Label:   ed.T("remote.markLabel", l10n.Param("key", cx.KeyLabel("alt+f"))),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								TextFunc: func() string {
									_ = rev.Get()
									if n := len(ed.PlayMarks()); n > 0 {
										return ed.T("remote.markCount", l10n.Param("count", n))
									}
									return ed.T("remote.mark")
								},
								Disabled: func() bool {
									return !snapMemo.Get().Connected
								},
								OnPress: func() {
									_, err := ed.AddPlayMark()
									ed.report(err)
								},
							},
							ui.Button{
								TestID:  "remote-ask-btn",
								Icon:    lucide.Sparkles,
								Text:    ed.T("remote.askButton"),
								Label:   ed.T("remote.askButtonLabel", l10n.Param("key", cx.KeyLabel("mod+l"))),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									return !snapMemo.Get().Connected
								},
								OnPress: func() {
									ed.report(ed.OpenAskFrozenFrame())
								},
							},
							ui.Button{
								TestID:  "remote-refresh",
								Text:    ed.T("remote.refresh"),
								Icon:    lucide.RefreshCw,
								Size:    ui.SizeSmall,
								Variant: ui.ButtonGhost,
								Disabled: func() bool {
									return !snapMemo.Get().Connected
								},
								OnPress: func() {
									ed.dispatchRemoteAction(cx, func() error {
										return ed.RefreshRemote()
									})
								},
							},
							ui.Button{
								TestID:  "remote-disconnect",
								Text:    ed.T("remote.disconnect"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonOutline,
								OnPress: func() {
									ed.report(ed.DisconnectRemote())
								},
							},
						},
					},
				},
			}
		},
	}
}

type remoteTreeIndex struct {
	snap             *RemoteSnapshot
	byLayer          map[string][]gamemcp.EntitySummary
	spawned          []gamemcp.EntitySummary
	childrenByParent map[string][]gamemcp.EntitySummary
	byRef            map[string]gamemcp.EntitySummary
	layerByName      map[string]gamemcp.LayerInfo
	takenByLayer     map[string][]RemoteTakenEntity
	takenByID        map[string]RemoteTakenEntity
	entityLayer      map[string]string
	layerOrder       []string
}

func buildRemoteTreeIndex(snap *RemoteSnapshot, docIDs map[string]struct{}) *remoteTreeIndex {
	idx := &remoteTreeIndex{
		snap:             snap,
		byLayer:          make(map[string][]gamemcp.EntitySummary),
		childrenByParent: make(map[string][]gamemcp.EntitySummary),
		byRef:            make(map[string]gamemcp.EntitySummary, len(snap.Entities)),
		layerByName:      make(map[string]gamemcp.LayerInfo, len(snap.Layers)),
		takenByLayer:     make(map[string][]RemoteTakenEntity),
		takenByID:        make(map[string]RemoteTakenEntity, len(snap.Taken)),
		entityLayer:      make(map[string]string, len(snap.Entities)),
	}
	if !snap.Connected {
		return idx
	}
	for _, ent := range snap.Entities {
		idx.byRef[ent.Ref] = ent
	}
	seenLayer := make(map[string]bool, len(snap.Layers))
	for _, l := range snap.Layers {
		if l.Name != "" {
			idx.layerByName[l.Name] = l
			if !seenLayer[l.Name] {
				seenLayer[l.Name] = true
				idx.layerOrder = append(idx.layerOrder, l.Name)
			}
		}
	}
	for _, ent := range snap.Entities {
		if ent.Parent != "" {
			if _, ok := idx.byRef[ent.Parent]; ok {
				idx.childrenByParent[ent.Parent] = append(idx.childrenByParent[ent.Parent], ent)
				continue
			}
		}
		_, inDoc := docIDs[ent.Name]
		isSceneEntity := ent.Layer != "" || slices.Contains(ent.Components, "object_ref") || inDoc
		if !isSceneEntity && len(snap.Layers) > 0 {
			idx.spawned = append(idx.spawned, ent)
			idx.entityLayer[ent.Ref] = ""
			continue
		}
		layerName := ent.Layer
		if layerName == "" {
			layerName = "world"
		}
		if !seenLayer[layerName] {
			seenLayer[layerName] = true
			idx.layerOrder = append(idx.layerOrder, layerName)
		}
		idx.byLayer[layerName] = append(idx.byLayer[layerName], ent)
		idx.entityLayer[ent.Ref] = layerName
	}
	// Propagate root ancestor layer down to child entities so tree key lookup is O(1).
	var assignChildLayers func(parentRef, layerName string)
	assignChildLayers = func(parentRef, layerName string) {
		for _, child := range idx.childrenByParent[parentRef] {
			idx.entityLayer[child.Ref] = layerName
			assignChildLayers(child.Ref, layerName)
		}
	}
	for layerName, roots := range idx.byLayer {
		for _, ent := range roots {
			assignChildLayers(ent.Ref, layerName)
		}
	}
	for _, ent := range idx.spawned {
		assignChildLayers(ent.Ref, "")
	}
	for _, t := range snap.Taken {
		idx.takenByID[t.ObjectID] = t
		layerName := t.Layer
		if layerName == "" {
			layerName = "world"
		}
		if !seenLayer[layerName] {
			seenLayer[layerName] = true
			idx.layerOrder = append(idx.layerOrder, layerName)
		}
		idx.takenByLayer[layerName] = append(idx.takenByLayer[layerName], t)
	}
	return idx
}

// remoteSceneTreeView renders the Remote tab beside the local Scene Tree:
// active scenes, layers in draw order, live entity hierarchy (with Spawned at Runtime and Taken scene entities).
func remoteSceneTreeView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	selection := ui.NewSelection(cx, false)
	open := map[remoteTreeKey]bool{}
	openRev := core.NewSignal(cx, 0)
	_, snapMemo := newRemoteSnapMemo(cx, ed, rev)
	treeIdx := core.NewMemo(cx, func() *remoteTreeIndex {
		return buildRemoteTreeIndex(snapMemo.Get(), ed.remoteDocObjectIDs())
	})
	pendingSelectRef := ""

	expanded := func(k remoteTreeKey) bool {
		_ = openRev.Get()
		if v, ok := open[k]; ok {
			return v
		}
		// Expand layers, spawned group, and entities with children by default so live entities are immediately visible.
		return true
	}
	setOpen := func(k remoteTreeKey, on bool) {
		if core.Untracked(cx, func() bool { return expanded(k) }) == on {
			return
		}
		open[k] = on
		openRev.Set(openRev.GetUntracked() + 1)
	}

	roots := func() []any {
		idx := treeIdx.Get()
		if !idx.snap.Connected {
			return nil
		}
		out := make([]any, 0, len(idx.layerOrder)+1)
		for _, name := range idx.layerOrder {
			out = append(out, remoteTreeKey{kind: remoteNodeLayer, id: name, layer: name})
		}
		if len(idx.spawned) > 0 {
			out = append(out, remoteTreeKey{kind: remoteNodeSpawnedHeader, id: "__spawned__"})
		}
		return out
	}

	children := func(k remoteTreeKey) []any {
		idx := treeIdx.Get()
		if !idx.snap.Connected {
			return nil
		}
		switch k.kind {
		case remoteNodeLayer:
			ents := idx.byLayer[k.layer]
			taken := idx.takenByLayer[k.layer]
			out := make([]any, 0, len(ents)+len(taken))
			for _, ent := range ents {
				out = append(out, remoteTreeKey{kind: remoteNodeEntity, id: ent.Ref, layer: k.layer})
			}
			for _, t := range taken {
				out = append(out, remoteTreeKey{kind: remoteNodeTaken, id: t.ObjectID, layer: k.layer})
			}
			return out
		case remoteNodeSpawnedHeader:
			out := make([]any, len(idx.spawned))
			for i, ent := range idx.spawned {
				out[i] = remoteTreeKey{kind: remoteNodeEntity, id: ent.Ref}
			}
			return out
		case remoteNodeEntity:
			kids := idx.childrenByParent[k.id]
			out := make([]any, len(kids))
			for i, ent := range kids {
				out[i] = remoteTreeKey{kind: remoteNodeEntity, id: ent.Ref, layer: k.layer}
			}
			return out
		default:
			return nil
		}
	}

	// Sync tree cursor -> Editor.SelectRemoteEntity (dispatched off the UI goroutine).
	cx.Effect(func() {
		cur, _ := selection.Cursor().(remoteTreeKey)
		cx.Untrack(func() {
			if !ed.RemoteConnected() {
				pendingSelectRef = ""
				return
			}
			if cur.kind == remoteNodeEntity && cur.id != "" && selection.Has(cur) {
				if ed.SelectedRemoteEntity() != cur.id && pendingSelectRef != cur.id {
					targetRef := cur.id
					pendingSelectRef = targetRef
					ed.dispatchRemoteAction(cx, func() error {
						return ed.SelectRemoteEntity(targetRef)
					})
				}
			}
		})
	})

	// Sync Editor.SelectedRemoteEntity -> tree selection.
	cx.Effect(func() {
		idx := treeIdx.Get()
		cx.Untrack(func() {
			sel := idx.snap.SelectedRef
			cur, _ := selection.Cursor().(remoteTreeKey)
			if !idx.snap.Connected {
				pendingSelectRef = ""
			}
			if sel != "" && sel == pendingSelectRef {
				pendingSelectRef = ""
			}
			if sel == "" {
				if pendingSelectRef != "" && cur.kind == remoteNodeEntity && cur.id == pendingSelectRef && selection.Has(cur) {
					return
				}
				if selection.Len() > 0 {
					selection.Clear()
				}
				if selection.Cursor() != nil {
					selection.SetCursor(nil)
				}
				return
			}
			if cur.kind == remoteNodeEntity && cur.id == sel && selection.Has(cur) {
				return
			}
			layerName := idx.entityLayer[sel]
			selection.Set(remoteTreeKey{kind: remoteNodeEntity, id: sel, layer: layerName})
		})
	})

	row := func(cx *core.Scope, item ui.TreeItem) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			k, _ := item.Key().(remoteTreeKey)
			switch k.kind {
			case remoteNodeLayer:
				return core.View{
					TestID: "remote-layer-row-" + k.layer,
					Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, Gap: 6},
					Children: []core.Node{
						core.Text{
							Content: k.layer,
							Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Text(), FlexGrow: 1},
						},
						core.Text{
							ContentFunc: func() string {
								if l, ok := treeIdx.Get().layerByName[k.layer]; ok {
									if !l.Visible {
										return ed.T("remote.layerHidden", l10n.Param("space", l.Space))
									}
									return l.Space
								}
								return ""
							},
							Style: core.Style{FontSize: 10, Color: colors.Muted()},
						},
					},
				}
			case remoteNodeSpawnedHeader:
				return core.Text{
					TestID:  "remote-spawned-header",
					Content: ed.T("remote.spawnedHeader"),
					Style:   core.Style{FontSize: 10, FontWeight: 700, Color: colors.Muted()},
				}
			case remoteNodeTaken:
				return core.View{
					TestID: "remote-taken-row-" + k.id,
					Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, Gap: 4},
					Children: []core.Node{
						core.Text{
							Content: k.id,
							Style:   core.Style{FontSize: 12, Color: colors.Muted(), FlexGrow: 1},
						},
						core.Text{
							ContentFunc: func() string {
								if t, ok := treeIdx.Get().takenByID[k.id]; ok {
									return ed.T("remote.takenAt", l10n.Param("step", t.TakenAtStep))
								}
								return ed.T("remote.taken")
							},
							Style: core.Style{FontSize: 10, Color: colors.Muted()},
						},
					},
				}
			default:
				ref := k.id
				return core.View{
					TestID: "remote-entity-row-" + ref,
					Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, Gap: 4, MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{
							TestID: "remote-entity-label-" + ref,
							ContentFunc: func() string {
								if ent, ok := treeIdx.Get().byRef[ref]; ok {
									if ent.Name != "" {
										return ent.Name
									}
									return ent.Ref
								}
								return ref
							},
							Style: core.Style{FontSize: 12, Color: colors.Text(), FlexGrow: 1, FlexShrink: core.Shrink(1)},
						},
						core.Text{
							ContentFunc: func() string {
								if ent, ok := treeIdx.Get().byRef[ref]; ok {
									if len(ent.Tags) > 0 {
										return ent.Tags[0]
									}
									return ent.Ref
								}
								return ""
							},
							Style: core.Style{FontSize: 10, Color: colors.Muted()},
						},
					},
				}
			}
		})
	}

	return core.View{
		TestID: "remote-scene-tree-panel",
		Style:  core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 6, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					return !snapMemo.Get().Connected
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "remote-disconnected-hint",
						Style:  core.Style{Gap: 8, Padding: core.Symmetric(8, 4)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									snap := snapMemo.Get()
									if snap.Connecting {
										return ed.T("remote.connectingHint")
									}
									if snap.Error != "" {
										return ed.T("remote.errorPrefix", l10n.Param("error", snap.Error))
									}
									return ed.T("remote.disconnectedHint")
								},
								Style: core.Style{FontSize: 11, Color: colors.Muted()},
							},
							ui.ToggleButton{
								TestID: "remote-run-automation",
								Text:   ed.T("remote.autoConnect"),
								Label:  ed.T("remote.autoConnectLabel"),
								Disabled: func() bool {
									_ = rev.Get()
									return ed.Project == nil || ed.GameRunning()
								},
								On: func() bool {
									_ = rev.Get()
									return ed.RunWithAutomation()
								},
								OnChange: func(on bool) {
									ed.SetRunWithAutomation(on)
								},
							},
							ui.Button{
								TestID:  "remote-connect-btn",
								Text:    ed.T("remote.connect"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									_ = rev.Get()
									return ed.Project == nil || snapMemo.Get().Connecting
								},
								OnPress: func() {
									ed.startRemoteCommandConnect()
								},
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 6, MinHeight: core.Pt(0)},
						Children: []core.Node{
							// Scenes strip
							core.View{
								TestID: "remote-scenes-list",
								Style:  core.Style{Gap: 3},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											snap := snapMemo.Get()
											if snap.ActiveScene != "" {
												return ed.T("remote.sceneActiveHeader",
													l10n.Param("scene", snap.ActiveScene),
													l10n.Param("count", len(snap.Scenes.Scenes)),
												)
											}
											return ed.T("remote.scenesHeader", l10n.Param("count", len(snap.Scenes.Scenes)))
										},
										Style: core.Style{FontSize: 10, FontWeight: 700, Color: colors.Muted()},
									},
									core.Dynamic(func(cx *core.Scope) core.Node {
										snap := snapMemo.Get()
										if len(snap.Scenes.Scenes) <= 1 {
											return nil
										}
										var btns []core.Node
										for _, sc := range snap.Scenes.Scenes {
											name := sc.Name
											label := name
											if sc.Current {
												label += " *"
											}
											btns = append(btns, ui.ToggleButton{
												TestID: "remote-scene-btn-" + name,
												Text:   label,
												On: func() bool {
													return snapMemo.Get().ActiveScene == name
												},
												OnChange: func(on bool) {
													if on {
														ed.dispatchRemoteAction(cx, func() error {
															return ed.SelectRemoteScene(name)
														})
													}
												},
											})
										}
										return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: btns}
									}),
								},
							},
							// Live entities count header
							core.Text{
								TestID: "remote-entities-header",
								ContentFunc: func() string {
									idx := treeIdx.Get()
									if len(idx.spawned) > 0 {
										return ed.T("remote.entitiesHeaderSpawned",
											l10n.Param("count", len(idx.snap.Entities)),
											l10n.Param("spawned", len(idx.spawned)),
										)
									}
									return ed.T("remote.entitiesHeader", l10n.Param("count", len(idx.snap.Entities)))
								},
								Style: core.Style{FontSize: 10, FontWeight: 700, Color: colors.Muted()},
							},
							ui.Tree{
								TestID:   "remote-entity-tree",
								Label:    ed.T("remote.entitiesTreeLabel"),
								Roots:    roots,
								Children: func(key any) []any { k, _ := key.(remoteTreeKey); return children(k) },
								Expanded: func(key any) bool { k, _ := key.(remoteTreeKey); return expanded(k) },
								OnExpand: func(key any, on bool) {
									if k, ok := key.(remoteTreeKey); ok {
										setOpen(k, on)
									}
								},
								RowLabel: func(key any) string {
									k, _ := key.(remoteTreeKey)
									switch k.kind {
									case remoteNodeLayer:
										return ed.T("remote.rowLabel.layer", l10n.Param("layer", k.layer))
									case remoteNodeSpawnedHeader:
										return ed.T("remote.rowLabel.spawned")
									case remoteNodeTaken:
										return ed.T("remote.rowLabel.taken", l10n.Param("id", k.id))
									default:
										return k.id
									}
								},
								ToggleLabel: ed.T("remote.expand"),
								Selection:   selection,
								Row:         row,
								Style:       core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
							},
						},
					}
				},
			},
		},
	}
}

func shouldShowRemoteInspector(ed *Editor) bool {
	if ed == nil {
		return false
	}
	if ed.SceneTreeTab() != SceneTreeRemote {
		return false
	}
	return ed.RemoteConnected() || ed.RemoteConnecting() || ed.hasRemoteLiveChanges()
}

// remoteInspectorSchemaKey computes a stable structural signature for the Remote Inspector so editing values does not remount inputs and steal focus.
func remoteInspectorSchemaKey(snap *RemoteSnapshot) string {
	var b strings.Builder
	b.WriteString("remote:")
	if snap.Connected {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	b.WriteByte('|')
	b.WriteString(snap.SelectedRef)
	if snap.Inspected != nil {
		names := make([]string, 0, len(snap.Inspected.Components))
		for k := range snap.Inspected.Components {
			names = append(names, k)
		}
		slices.Sort(names)
		b.WriteString("|C:")
		for _, cn := range names {
			b.WriteString(cn)
			b.WriteByte('{')
			var m map[string]any
			if json.Unmarshal(snap.Inspected.Components[cn], &m) == nil && m != nil {
				for _, fk := range sortedMapKeys(m) {
					b.WriteString(fk)
					b.WriteByte('=')
					b.WriteString(remoteValueKindTag(m[fk]))
					b.WriteByte(',')
				}
			} else {
				var scalar any
				if json.Unmarshal(snap.Inspected.Components[cn], &scalar) == nil {
					b.WriteString(remoteValueKindTag(scalar))
				}
			}
			b.WriteByte('}')
		}
	}
	if len(snap.Tunables) > 0 {
		b.WriteString("|T:")
		for _, t := range snap.Tunables {
			b.WriteString(t.Name)
			b.WriteByte('=')
			b.WriteString(t.Type)
			b.WriteByte(',')
		}
	}
	if len(snap.Vars) > 0 {
		b.WriteString("|V:")
		for _, v := range snap.Vars {
			b.WriteString(v.Name)
			b.WriteByte('=')
			b.WriteString(v.Kind)
			b.WriteByte(',')
		}
	}
	if len(snap.SelfVars) > 0 {
		b.WriteString("|SV:")
		objIDs := make([]string, 0, len(snap.SelfVars))
		for id := range snap.SelfVars {
			objIDs = append(objIDs, id)
		}
		slices.Sort(objIDs)
		for _, id := range objIDs {
			b.WriteString(id)
			b.WriteByte('{')
			for _, k := range sortedMapKeys(snap.SelfVars[id]) {
				b.WriteString(k)
				b.WriteByte(',')
			}
			b.WriteByte('}')
		}
	}
	return b.String()
}

// remoteLiveChangesKey tracks the Live Changes tray independently of remoteInspectorSchemaKey so recording or updating a live edit never remounts focused component inputs.
func remoteLiveChangesKey(ed *Editor) string {
	changes := ed.RemoteLiveChanges()
	var b strings.Builder
	fmt.Fprintf(&b, "L:%d|", len(changes))
	for _, c := range changes {
		b.WriteString(c.EntityRef)
		b.WriteByte('.')
		b.WriteString(c.Component)
		b.WriteByte('.')
		b.WriteString(c.Field)
		b.WriteByte('=')
		b.WriteString(formatRemoteValue(c.From))
		b.WriteString("->")
		b.WriteString(formatRemoteValue(c.To))
		b.WriteByte(',')
	}
	return b.String()
}

func remoteValueKindTag(v any) string {
	switch v.(type) {
	case bool:
		return "bool"
	case float64, int, int64:
		return "number"
	case string:
		return "string"
	case map[string]any, []any:
		return "readonly"
	default:
		return "readonly"
	}
}

func isRemoteComponentReadOnly(name string) bool {
	return name == "world_transform2d" || name == "object_ref"
}

type remoteInspectorData struct {
	snap            *RemoteSnapshot
	changesByKey    map[remoteChangeKey]RemoteLiveChange
	inspectedFields map[string]map[string]any
	tunablesByName  map[string]any
	varsByName      map[string]any
}

// remoteInspectorView renders the live Remote Inspector inside InspectorView:
// selected live entity components (with game_component_set editing and "was X" indicators),
// LIVE CHANGES tray (per-row revert, Keep in scene, Discard),
// TUNABLES (game_tunable_set), and CONSOLE (game_console_exec).
func remoteInspectorView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	remoteTick, snapMemo := newRemoteSnapMemo(cx, ed, rev)
	dataMemo := core.NewMemo(cx, func() *remoteInspectorData {
		_ = remoteTick.Get()
		snap := snapMemo.Get()
		d := &remoteInspectorData{
			snap:         snap,
			changesByKey: ed.remoteLiveChangesByKey(),
		}
		if snap.Inspected != nil && len(snap.Inspected.Components) > 0 {
			fields := make(map[string]map[string]any, len(snap.Inspected.Components))
			for cn, raw := range snap.Inspected.Components {
				var m map[string]any
				if json.Unmarshal(raw, &m) == nil && m != nil {
					fields[cn] = m
				}
			}
			d.inspectedFields = fields
		}
		if len(snap.Tunables) > 0 {
			tuns := make(map[string]any, len(snap.Tunables))
			for _, t := range snap.Tunables {
				tuns[t.Name] = t.Value
			}
			d.tunablesByName = tuns
		}
		if len(snap.Vars) > 0 {
			vars := make(map[string]any, len(snap.Vars))
			for _, v := range snap.Vars {
				vars[v.Name] = v.Value
			}
			d.varsByName = vars
		}
		return d
	})
	schema := core.NewMemo(cx, func() string {
		_ = remoteTick.Get()
		return remoteInspectorSchemaKey(snapMemo.Get())
	})
	liveChangesKey := core.NewMemo(cx, func() string {
		_ = remoteTick.Get()
		return remoteLiveChangesKey(ed)
	})
	consoleDraft := core.NewSignal(cx, "")
	activeTab := core.NewMemo(cx, func() RemoteInspectorTab {
		_ = remoteTick.Get()
		return ed.RemoteInspectorTab()
	})

	runConsole := func() {
		cmd := strings.TrimSpace(consoleDraft.GetUntracked())
		if cmd == "" {
			return
		}
		consoleDraft.Set("")
		ed.dispatchRemoteAction(cx, func() error {
			_, err := ed.RemoteExecConsole(cmd)
			return err
		})
	}

	tabBtn := func(testID string, tab RemoteInspectorTab, labelKey string) core.Node {
		return ui.ToggleButton{
			TestID: testID,
			Text:   ed.T(labelKey),
			On: func() bool {
				return activeTab.Get() == tab
			},
			OnChange: func(on bool) {
				if on {
					ed.SetRemoteInspectorTab(tab)
				}
			},
		}
	}

	return core.View{
		TestID: "remote-inspector",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			ui.ToggleGroup{
				TestID: "remote-inspector-tabs",
				Label:  ed.T("remote.tabsLabel"),
				Children: []core.Node{
					tabBtn("remote-inspector-tab-entity", RemoteTabEntity, "remote.tab.entity"),
					tabBtn("remote-inspector-tab-ai", RemoteTabAI, "remote.tab.ai"),
					tabBtn("remote-inspector-tab-network", RemoteTabNetwork, "remote.tab.network"),
				},
			},
			core.Show{
				When: func() bool { return activeTab.Get() == RemoteTabEntity },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 10},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								_ = schema.Get()
								return remoteInspectorDynamicBody(cx, ed, snapMemo, dataMemo, liveChangesKey)
							}),
							// Console section stays outside the dynamic schema block so typing never loses focus on refresh.
							core.Show{
								When: func() bool {
									snap := snapMemo.Get()
									return snap.Connected && snap.HasConsole
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "remote-console-section",
										Style: core.Style{
											Gap:         6,
											Padding:     core.Edges{Top: 8},
											Borders:     core.Edges{Top: 1},
											BorderColor: colors.Line(),
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
												Children: []core.Node{
													core.Text{
														Content: ed.T("remote.consoleTitle"),
														Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
													},
													ui.Button{
														TestID:  "remote-console-clear",
														Text:    ed.T("remote.consoleClear"),
														Size:    ui.SizeSmall,
														Variant: ui.ButtonGhost,
														OnPress: func() { ed.ClearRemoteConsole() },
													},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
												Children: []core.Node{
													specInputField(cx, ed, ui.Input{
														TestID:      "remote-console-input",
														Label:       ed.T("remote.consoleInputLabel"),
														Placeholder: ed.T("remote.consolePlaceholder"),
														Value:       consoleDraft.Get,
														OnChange:    func(s string) { consoleDraft.Set(s) },
														OnSubmit:    func(s string) { consoleDraft.Set(s); runConsole() },
														Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
													}),
													ui.Button{
														TestID:  "remote-console-run",
														Text:    ed.T("remote.consoleRun"),
														Size:    ui.SizeSmall,
														Variant: ui.ButtonSecondary,
														OnPress: runConsole,
													},
												},
											},
											core.View{
												TestID: "remote-console-output",
												Style: core.Style{
													Gap:          3,
													Padding:      core.All(6),
													Background:   colors.Surface(),
													CornerRadius: 6,
													Borders:      core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
													BorderColor:  colors.Line(),
												},
												Children: []core.Node{
													core.Dynamic(func(cx *core.Scope) core.Node {
														_ = remoteTick.Get()
														hist := ed.RemoteConsoleHistory()
														if len(hist) == 0 {
															return core.Text{
																Content: ed.T("remote.consoleEmpty"),
																Style:   core.Style{FontSize: 11, Color: colors.Muted()},
															}
														}
														start := 0
														if len(hist) > 12 {
															start = len(hist) - 12
														}
														var rows []core.Node
														for i := start; i < len(hist); i++ {
															entry := hist[i]
															rows = append(rows, core.Text{
																Content: "> " + entry.Command,
																Style:   core.Style{FontSize: 11, FontWeight: 600, Color: colors.Text()},
															})
															if entry.Output != "" {
																rows = append(rows, core.Text{
																	Content: entry.Output,
																	Style:   core.Style{FontSize: 11, Color: colors.Muted()},
																})
															}
															if !entry.OK && entry.Error != "" {
																rows = append(rows, core.Text{
																	Content: entry.Error,
																	Style:   core.Style{FontSize: 11, Color: colors.Danger()},
																})
															}
														}
														return core.View{Style: core.Style{Gap: 2}, Children: rows}
													}),
												},
											},
										},
									}
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return activeTab.Get() == RemoteTabAI },
				Then: func(cx *core.Scope) core.Node {
					return remoteAIInspectorView(cx, ed, remoteTick, snapMemo)
				},
			},
			core.Show{
				When: func() bool { return activeTab.Get() == RemoteTabNetwork },
				Then: func(cx *core.Scope) core.Node {
					return remoteNetInspectorView(cx, ed, snapMemo)
				},
			},
		},
	}
}

func remoteInspectorDynamicBody(
	cx *core.Scope,
	ed *Editor,
	snapMemo *core.Memo[*RemoteSnapshot],
	dataMemo *core.Memo[*remoteInspectorData],
	liveChangesKey *core.Memo[string],
) core.Node {
	colors := ui.ColorsOf(cx)
	snap := ed.remoteSnapshotShared()

	sectionHeader := func(title, tag string) core.Node {
		children := []core.Node{
			core.Text{
				Content: title,
				Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
			},
		}
		if tag != "" {
			children = append(children, core.Text{
				Content: tag,
				Style:   core.Style{FontSize: 10, Color: colors.Muted()},
			})
		}
		return core.View{
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
			Children: children,
		}
	}

	var nodes []core.Node

	if snap.Connected {
		if snap.Inspected == nil {
			nodes = append(nodes, core.Text{
				TestID:  "remote-inspector-empty",
				Content: ed.T("remote.inspectorEmpty"),
				Style:   core.Style{FontSize: 12, Color: colors.Muted()},
			})
		} else {
			ins := snap.Inspected
			title := ins.Name
			if title == "" {
				title = ins.Ref
			}
			_, objectID := remoteEntityIdentity(ins, ins.Ref)
			docIDs := ed.remoteDocObjectIDs()
			_, inDoc := docIDs[ins.Name]
			isSpawned := objectID == "" && !inDoc
			badgeText := ed.T("remote.badge.live")
			if isSpawned {
				badgeText = ed.T("remote.badge.spawned")
			}
			sub := ins.Ref
			if ins.Layer != "" {
				sub = ins.Layer + " · " + ins.Ref
			}
			if isSpawned {
				sub = ed.T("remote.spawnedSubtitle", l10n.Param("ref", ins.Ref))
			}
			nodes = append(nodes, core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Text{
								TestID:  "remote-inspector-entity-name",
								Content: title,
								Style:   core.Style{FontSize: 13, FontWeight: 700, Color: colors.Text()},
							},
							core.Text{
								Content: sub,
								Style:   core.Style{FontSize: 11, Color: colors.Muted()},
							},
						},
					},
					ui.Badge{
						Text:    badgeText,
						Variant: ui.BadgeNeutral,
					},
				},
			})

			compNames := make([]string, 0, len(ins.Components))
			for cn := range ins.Components {
				compNames = append(compNames, cn)
			}
			slices.Sort(compNames)

			for _, cn := range compNames {
				compName := cn
				raw := ins.Components[compName]
				readOnlyComp := isRemoteComponentReadOnly(compName)
				tag := "game_component_set"
				if readOnlyComp {
					tag = ed.T("remote.readOnlyTag")
				}
				nodes = append(nodes, sectionHeader(strings.ToUpper(compName), tag))

				var fieldMap map[string]any
				if err := json.Unmarshal(raw, &fieldMap); err == nil && fieldMap != nil {
					for _, fk := range sortedMapKeys(fieldMap) {
						fieldKey := fk
						sample := fieldMap[fieldKey]
						nodes = append(nodes, remoteFieldRow(cx, ed, dataMemo, ins.Ref, compName, fieldKey, sample, readOnlyComp))
					}
				} else {
					var scalar any
					_ = json.Unmarshal(raw, &scalar)
					nodes = append(nodes, remoteScalarComponentRow(cx, ed, snapMemo, ins.Ref, compName, scalar, readOnlyComp))
				}
			}

			if isSpawned {
				nodes = append(nodes, core.Text{
					Content: ed.T("remote.spawnedNote"),
					Style:   core.Style{FontSize: 11, Color: colors.Muted()},
				})
			}
		}
	}

	// LIVE CHANGES tray updates independently so recording a live edit never remounts focused component inputs.
	nodes = append(nodes, core.Dynamic(func(cx *core.Scope) core.Node {
		_ = liveChangesKey.Get()
		return remoteLiveChangesSection(cx, ed)
	}))

	// TUNABLES section.
	if snap.Connected && len(snap.Tunables) > 0 {
		nodes = append(nodes, remoteTunablesSection(cx, ed, dataMemo, snap.Tunables))
	}

	// VARIABLES section (shared flow.Vars store).
	if snap.Connected && (len(snap.Vars) > 0 || len(snap.SelfVars) > 0) {
		nodes = append(nodes, remoteVarsSection(cx, ed, dataMemo, snap.Vars, snap.SelfVars))
	}

	return core.View{
		Style:    core.Style{Gap: 8},
		Children: nodes,
	}
}

func remoteFieldRow(
	cx *core.Scope,
	ed *Editor,
	dataMemo *core.Memo[*remoteInspectorData],
	ref, compName, fieldKey string,
	sample any,
	readOnly bool,
) core.Node {
	colors := ui.ColorsOf(cx)
	testID := "remote-comp-" + compName + "-" + fieldKey
	changeKey := remoteChangeKey{entityRef: ref, component: compName, field: fieldKey}

	getVal := func() any {
		d := dataMemo.Get()
		if d.snap.Inspected == nil || d.snap.Inspected.Ref != ref {
			return sample
		}
		if d.inspectedFields != nil {
			if m := d.inspectedFields[compName]; m != nil {
				return m[fieldKey]
			}
		}
		return nil
	}

	wasText := func() string {
		if d := dataMemo.Get(); d.changesByKey != nil {
			if c, ok := d.changesByKey[changeKey]; ok {
				return ed.T("remote.wasValue", l10n.Param("value", formatRemoteValue(c.From)))
			}
		}
		return ""
	}

	var ctrl core.Node
	if readOnly {
		ctrl = core.Text{
			TestID: testID,
			ContentFunc: func() string {
				return formatRemoteValue(getVal())
			},
			Style: core.Style{FontSize: 11, Color: colors.Text()},
		}
	} else {
		switch sample.(type) {
		case bool:
			ctrl = ui.Checkbox{
				TestID: testID,
				Label:  compName + "." + fieldKey,
				Checked: func() bool {
					b, _ := getVal().(bool)
					return b
				},
				OnChange: func(checked bool) {
					ed.dispatchRemoteAction(cx, func() error {
						return ed.SetRemoteComponentField(ref, compName, fieldKey, checked)
					})
				},
			}
		case float64, int, int64:
			step := 1.0
			if f, ok := asFloat64(sample); ok && math.Trunc(f) != f {
				step = 0.1
			}
			// Check component registry for step/min/max hints when available.
			var minVal, maxVal float64
			isIntField := false
			if t, ok := ed.lookupComponentType(compName); ok {
				for _, f := range t.Fields {
					if f.Name == fieldKey {
						if f.Kind == sceneformat.FieldInt {
							isIntField = true
						}
						if f.Step > 0 {
							step = f.Step
						}
						if f.Min != nil && f.Max != nil && *f.Max > *f.Min {
							minVal, maxVal = *f.Min, *f.Max
						}
						break
					}
				}
			}
			ctrl = ui.NumberInput{
				TestID: testID,
				Label:  compName + "." + fieldKey,
				Min:    minVal,
				Max:    maxVal,
				Step:   step,
				Format: func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) },
				Value: func() float64 {
					f, _ := asFloat64(getVal())
					return f
				},
				OnChange: func(v float64) {
					val := any(v)
					if isIntField {
						val = int(math.Round(v))
					}
					ed.dispatchRemoteAction(cx, func() error {
						return ed.SetRemoteComponentField(ref, compName, fieldKey, val)
					})
				},
			}
		case string:
			ctrl = ui.Input{
				TestID: testID,
				Label:  compName + "." + fieldKey,
				Value: func() string {
					if v := getVal(); v != nil {
						return fmt.Sprint(v)
					}
					return ""
				},
				OnChange: func(text string) {
					ed.dispatchRemoteAction(cx, func() error {
						return ed.SetRemoteComponentField(ref, compName, fieldKey, text)
					})
				},
			}
		default:
			ctrl = core.Text{
				TestID: testID,
				ContentFunc: func() string {
					return formatRemoteValue(getVal())
				},
				Style: core.Style{FontSize: 11, Color: colors.Muted()},
			}
		}
	}

	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(88), Gap: 1},
				Children: []core.Node{
					core.Text{
						Content: fieldKey,
						Style:   core.Style{FontSize: 11, Color: colors.Text()},
					},
					core.Text{
						ContentFunc: wasText,
						Style:       core.Style{FontSize: 10, Color: colors.Warn()},
					},
				},
			},
			core.View{
				Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{ctrl},
			},
		},
	}
}

func remoteScalarComponentRow(cx *core.Scope, ed *Editor, snapMemo *core.Memo[*RemoteSnapshot], ref, compName string, sample any, readOnly bool) core.Node {
	colors := ui.ColorsOf(cx)
	testID := "remote-comp-" + compName
	getVal := func() any {
		snap := snapMemo.Get()
		if snap.Inspected == nil || snap.Inspected.Ref != ref {
			return sample
		}
		var v any
		_ = json.Unmarshal(snap.Inspected.Components[compName], &v)
		return v
	}
	if readOnly {
		return core.Text{
			TestID:      testID,
			ContentFunc: func() string { return formatRemoteValue(getVal()) },
			Style:       core.Style{FontSize: 11, Color: colors.Text()},
		}
	}
	switch sample.(type) {
	case bool:
		return ui.Checkbox{
			TestID:  testID,
			Label:   compName,
			Checked: func() bool { b, _ := getVal().(bool); return b },
			OnChange: func(checked bool) {
				ed.dispatchRemoteAction(cx, func() error {
					return ed.SetRemoteComponentValue(ref, compName, checked, true)
				})
			},
		}
	case float64, int, int64:
		return ui.NumberInput{
			TestID: testID,
			Label:  compName,
			Step:   1,
			Value:  func() float64 { f, _ := asFloat64(getVal()); return f },
			OnChange: func(v float64) {
				ed.dispatchRemoteAction(cx, func() error {
					return ed.SetRemoteComponentValue(ref, compName, v, true)
				})
			},
		}
	case string:
		return ui.Input{
			TestID: testID,
			Label:  compName,
			Value:  func() string { return fmt.Sprint(getVal()) },
			OnChange: func(text string) {
				ed.dispatchRemoteAction(cx, func() error {
					return ed.SetRemoteComponentValue(ref, compName, text, true)
				})
			},
		}
	default:
		return core.Text{
			TestID:      testID,
			ContentFunc: func() string { return formatRemoteValue(getVal()) },
			Style:       core.Style{FontSize: 11, Color: colors.Muted()},
		}
	}
}

func remoteLiveChangesSection(cx *core.Scope, ed *Editor) core.Node {
	colors := ui.ColorsOf(cx)
	changes := ed.RemoteLiveChanges()

	children := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
			Children: []core.Node{
				core.Text{
					Content: ed.T("remote.liveChangesTitle", l10n.Param("count", len(changes))),
					Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
				},
				core.Text{
					Content: ed.T("remote.appliedWithoutRestart"),
					Style:   core.Style{FontSize: 10, Color: colors.Muted()},
				},
			},
		},
	}

	if len(changes) == 0 {
		children = append(children, core.Text{
			TestID:  "remote-live-changes-empty",
			Content: ed.T("remote.liveChangesEmpty"),
			Style:   core.Style{FontSize: 11, Color: colors.Muted()},
		})
	} else {
		for i, c := range changes {
			idx := i
			ref, comp, field := c.EntityRef, c.Component, c.Field
			path := c.Component
			if c.Field != "" {
				path += "." + c.Field
			}
			children = append(children, core.View{
				TestID: fmt.Sprintf("remote-change-%d", idx),
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          6,
					Padding:      core.Symmetric(4, 6),
					CornerRadius: 6,
					Background:   colors.Surface(),
					Borders:      core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
					BorderColor:  colors.Line(),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
						Children: []core.Node{
							core.Text{
								Content: fmt.Sprintf("%s · %s", c.EntityName, path),
								Style:   core.Style{FontSize: 11, FontWeight: 600, Color: colors.Text()},
							},
							core.Text{
								Content: fmt.Sprintf("%s → %s", formatRemoteValue(c.From), formatRemoteValue(c.To)),
								Style:   core.Style{FontSize: 10, Color: colors.Warn()},
							},
						},
					},
					ui.Button{
						TestID:  fmt.Sprintf("remote-change-revert-%s-%s-%s", ref, comp, field),
						Text:    ed.T("remote.undo"),
						Label:   ed.T("remote.undoLabel"),
						Size:    ui.SizeSmall,
						Variant: ui.ButtonGhost,
						OnPress: func() {
							ed.dispatchRemoteAction(cx, func() error {
								return ed.revertRemoteLiveChangeByKey(ref, comp, field)
							})
						},
					},
				},
			})
		}
		children = append(children, core.View{
			Style: core.Style{Direction: core.Row, Gap: 6},
			Children: []core.Node{
				ui.Button{
					TestID:  "remote-changes-keep",
					Text:    ed.T("remote.keepInScene"),
					Size:    ui.SizeSmall,
					Variant: ui.ButtonPrimary,
					Style:   core.Style{FlexGrow: 1},
					OnPress: func() {
						_, err := ed.KeepRemoteLiveChangesInScene()
						ed.report(err)
					},
				},
				ui.Button{
					TestID:  "remote-changes-discard",
					Text:    ed.T("remote.discard"),
					Size:    ui.SizeSmall,
					Variant: ui.ButtonOutline,
					OnPress: func() {
						ed.dispatchRemoteAction(cx, func() error {
							return ed.DiscardRemoteLiveChanges()
						})
					},
				},
			},
		})
		children = append(children, core.Text{
			Content: ed.T("remote.liveChangesNote"),
			Style:   core.Style{FontSize: 10, Color: colors.Muted()},
		})
	}

	return core.View{
		TestID: "remote-live-changes",
		Style: core.Style{
			Gap:         6,
			Padding:     core.Edges{Top: 8},
			Borders:     core.Edges{Top: 1},
			BorderColor: colors.Line(),
		},
		Children: children,
	}
}

func remoteTunablesSection(cx *core.Scope, ed *Editor, dataMemo *core.Memo[*remoteInspectorData], tunables []gamemcp.TunableResult) core.Node {
	colors := ui.ColorsOf(cx)
	rows := []core.Node{
		core.Text{
			Content: ed.T("remote.tunablesTitle", l10n.Param("count", len(tunables))),
			Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
		},
	}

	for _, t := range tunables {
		tun := t
		testID := "remote-tunable-" + tun.Name
		getVal := func() any {
			if d := dataMemo.Get(); d.tunablesByName != nil {
				if v, ok := d.tunablesByName[tun.Name]; ok {
					return v
				}
			}
			return tun.Value
		}

		var ctrl core.Node
		switch tun.Type {
		case "bool":
			ctrl = ui.Checkbox{
				TestID: testID,
				Label:  tun.Name,
				Checked: func() bool {
					b, _ := getVal().(bool)
					return b
				},
				OnChange: func(checked bool) {
					ed.dispatchRemoteAction(cx, func() error {
						_, err := ed.RemoteSetTunable(tun.Name, checked, false)
						return err
					})
				},
			}
		case "int":
			lo, hi := tunableBounds(tun)
			ctrl = ui.NumberInput{
				TestID: testID,
				Label:  tun.Name,
				Min:    lo,
				Max:    hi,
				Step:   1,
				Value: func() float64 {
					f, _ := asFloat64(getVal())
					return f
				},
				OnChange: func(v float64) {
					iv := int(math.Round(v))
					ed.dispatchRemoteAction(cx, func() error {
						_, err := ed.RemoteSetTunable(tun.Name, iv, true)
						return err
					})
				},
			}
		case "float":
			lo, hi := tunableBounds(tun)
			ctrl = ui.NumberInput{
				TestID: testID,
				Label:  tun.Name,
				Min:    lo,
				Max:    hi,
				Step:   0.1,
				Format: func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) },
				Value: func() float64 {
					f, _ := asFloat64(getVal())
					return f
				},
				OnChange: func(v float64) {
					ed.dispatchRemoteAction(cx, func() error {
						_, err := ed.RemoteSetTunable(tun.Name, v, true)
						return err
					})
				},
			}
		default:
			ctrl = ui.Input{
				TestID: testID,
				Label:  tun.Name,
				Value: func() string {
					if v := getVal(); v != nil {
						return fmt.Sprint(v)
					}
					return ""
				},
				OnChange: func(text string) {
					ed.dispatchRemoteAction(cx, func() error {
						_, err := ed.RemoteSetTunable(tun.Name, text, false)
						return err
					})
				},
			}
		}

		rows = append(rows, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
			Children: []core.Node{
				core.Text{
					Content: tun.Name,
					Style:   core.Style{Width: core.Pt(92), FontSize: 11, Color: colors.Text()},
				},
				core.View{
					Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{ctrl},
				},
			},
		})
	}

	return core.View{
		TestID: "remote-tunables-section",
		Style: core.Style{
			Gap:         6,
			Padding:     core.Edges{Top: 8},
			Borders:     core.Edges{Top: 1},
			BorderColor: colors.Line(),
		},
		Children: rows,
	}
}

func tunableBounds(t gamemcp.TunableResult) (lo, hi float64) {
	minV, okMin := asFloat64(t.Min)
	maxV, okMax := asFloat64(t.Max)
	if okMin && okMax && maxV > minV {
		return minV, maxV
	}
	return 0, 0
}

func varBounds(v gamemcp.VarResult) (lo, hi float64) {
	if v.Min != nil && v.Max != nil && *v.Max > *v.Min {
		return *v.Min, *v.Max
	}
	return 0, 0
}

func remoteVarsSection(cx *core.Scope, ed *Editor, dataMemo *core.Memo[*remoteInspectorData], vars []gamemcp.VarResult, selfVars map[string]map[string]any) core.Node {
	colors := ui.ColorsOf(cx)
	rows := []core.Node{
		core.Text{
			Content: ed.T("remote.varsTitle", l10n.Param("count", len(vars))),
			Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
		},
	}

	for _, entry := range vars {
		v := entry
		testID := "remote-var-" + v.Name
		getVal := func() any {
			if d := dataMemo.Get(); d.varsByName != nil {
				if val, ok := d.varsByName[v.Name]; ok {
					return val
				}
			}
			return v.Value
		}

		var ctrl core.Node
		switch v.Kind {
		case "bool":
			ctrl = ui.Checkbox{
				TestID: testID,
				Label:  v.Name,
				Checked: func() bool {
					b, _ := getVal().(bool)
					return b
				},
				OnChange: func(checked bool) {
					ed.dispatchRemoteAction(cx, func() error {
						_, err := ed.RemoteSetVar(v.Name, checked, false)
						return err
					})
				},
			}
		case "int":
			lo, hi := varBounds(v)
			ctrl = ui.NumberInput{
				TestID: testID,
				Label:  v.Name,
				Min:    lo,
				Max:    hi,
				Step:   1,
				Value: func() float64 {
					f, _ := asFloat64(getVal())
					return f
				},
				OnChange: func(val float64) {
					iv := int(math.Round(val))
					ed.dispatchRemoteAction(cx, func() error {
						_, err := ed.RemoteSetVar(v.Name, iv, true)
						return err
					})
				},
			}
		case "float":
			lo, hi := varBounds(v)
			ctrl = ui.NumberInput{
				TestID: testID,
				Label:  v.Name,
				Min:    lo,
				Max:    hi,
				Step:   0.1,
				Format: func(val float64) string { return strconv.FormatFloat(val, 'g', -1, 64) },
				Value: func() float64 {
					f, _ := asFloat64(getVal())
					return f
				},
				OnChange: func(val float64) {
					ed.dispatchRemoteAction(cx, func() error {
						_, err := ed.RemoteSetVar(v.Name, val, true)
						return err
					})
				},
			}
		default:
			ctrl = ui.Input{
				TestID: testID,
				Label:  v.Name,
				Value: func() string {
					if val := getVal(); val != nil {
						return fmt.Sprint(val)
					}
					return ""
				},
				OnChange: func(text string) {
					ed.dispatchRemoteAction(cx, func() error {
						_, err := ed.RemoteSetVar(v.Name, text, false)
						return err
					})
				},
			}
		}

		rows = append(rows, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
			Children: []core.Node{
				core.Text{
					Content: "$" + v.Name,
					Style:   core.Style{Width: core.Pt(92), FontSize: 11, Color: colors.Text()},
				},
				core.View{
					Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{ctrl},
				},
			},
		})
	}

	if len(selfVars) > 0 {
		objIDs := make([]string, 0, len(selfVars))
		for id := range selfVars {
			objIDs = append(objIDs, id)
		}
		slices.Sort(objIDs)
		rows = append(rows, core.Text{
			Content: ed.T("remote.selfVarsTitle", l10n.Param("count", len(objIDs))),
			Style:   core.Style{FontSize: 10, FontWeight: 700, Color: colors.Muted()},
		})
		for _, id := range objIDs {
			objID := id
			for _, key := range sortedMapKeys(selfVars[objID]) {
				k := key
				rows = append(rows, core.Text{
					TestID: "remote-selfvar-" + objID + "-" + k,
					ContentFunc: func() string {
						snap := dataMemo.Get().snap
						var val any
						if snap.SelfVars != nil && snap.SelfVars[objID] != nil {
							val = snap.SelfVars[objID][k]
						}
						return fmt.Sprintf("%s.%s = %s", objID, k, formatRemoteValue(val))
					},
					Style: core.Style{FontSize: 11, Color: colors.Muted()},
				})
			}
		}
	}

	return core.View{
		TestID: "remote-vars-section",
		Style: core.Style{
			Gap:         6,
			Padding:     core.Edges{Top: 8},
			Borders:     core.Edges{Top: 1},
			BorderColor: colors.Line(),
		},
		Children: rows,
	}
}

func formatRemoteValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case bool:
		return strconv.FormatBool(x)
	case string:
		return x
	default:
		b, err := json.Marshal(x)
		if err == nil {
			return string(b)
		}
		return fmt.Sprint(x)
	}
}

func remoteStatusView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	_, snapMemo := newRemoteSnapMemo(cx, ed, rev)
	return core.Show{
		When: func() bool {
			return snapMemo.Get().Connected
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Text{
				TestID: "status-remote",
				ContentFunc: func() string {
					snap := snapMemo.Get()
					var parts []string
					if snap.Loop != nil {
						if snap.Loop.Paused {
							parts = append(parts, ed.T("remote.bar.paused"))
						} else if snap.HasFPS {
							parts = append(parts, fmt.Sprintf("%.0f fps", snap.FPS))
						} else {
							parts = append(parts, ed.T("remote.bar.live"))
						}
						parts = append(parts, ed.T("remote.bar.frame", l10n.Param("frame", snap.Loop.Steps)))
						parts = append(parts, fmt.Sprintf("%.2fs", snap.Loop.GameTimeSeconds))
						parts = append(parts, fmt.Sprintf("%g×", snap.Loop.TimeScale))
					} else {
						parts = append(parts, ed.T("remote.bar.remote"))
					}
					parts = append(parts, ed.T("remote.bar.entities", l10n.Param("count", len(snap.Entities))))
					return ed.T("remote.bar.summary", l10n.Param("details", strings.Join(parts, " · ")))
				},
				Style: core.Style{FontSize: 11, Color: colors.Muted()},
			}
		},
	}
}

func remoteAIInspectorView(cx *core.Scope, ed *Editor, remoteTick *core.Memo[uint64], snapMemo *core.Memo[*RemoteSnapshot]) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "remote-ai-panel",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = remoteTick.Get()
				snap := snapMemo.Get()
				if !snap.Connected {
					return core.Text{
						TestID:  "remote-ai-disconnected",
						Content: ed.T("remote.ai.disconnected"),
						Style:   core.Style{FontSize: 12, Color: colors.Muted()},
					}
				}
				if snap.AI == nil || !snap.AI.Configured || len(snap.AI.Agents) == 0 {
					if snap.AIError != "" {
						return core.Text{
							TestID:  "remote-ai-error",
							Content: snap.AIError,
							Style:   core.Style{FontSize: 11.5, Color: colors.Danger()},
						}
					}
					return core.Text{
						TestID:  "remote-ai-empty",
						Content: ed.T("remote.ai.empty"),
						Style:   core.Style{FontSize: 12, Color: colors.Muted()},
					}
				}

				selectedName := ed.SelectedRemoteAIAgent()
				agent := snap.AI.Agents[0]
				for _, a := range snap.AI.Agents {
					if a.Agent == selectedName {
						agent = a
						break
					}
				}

				var nodes []core.Node
				if snap.AIError != "" {
					nodes = append(nodes, core.Text{
						TestID:  "remote-ai-error",
						Content: snap.AIError,
						Style:   core.Style{FontSize: 11, Color: colors.Danger()},
					})
				}
				if len(snap.AI.Agents) > 1 {
					btns := make([]core.Node, 0, len(snap.AI.Agents))
					for i, a := range snap.AI.Agents {
						name := a.Agent
						label := name
						testID := "remote-ai-agent-" + name
						if label == "" {
							label = ed.T("remote.ai.unnamedAgent")
							testID = fmt.Sprintf("remote-ai-agent-%d", i)
						}
						btns = append(btns, ui.ToggleButton{
							TestID: testID,
							Text:   label,
							On: func() bool {
								return agent.Agent == name
							},
							OnChange: func(on bool) {
								if on {
									ed.SetSelectedRemoteAIAgent(name)
								}
							},
						})
					}
					nodes = append(nodes, core.View{
						Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4},
						Children: btns,
					})
				}

				headerTitle := ed.T("remote.ai.agentHeader", l10n.Param("agent", agent.Agent))
				if agent.Agent == "" {
					headerTitle = ed.T("remote.ai.unnamedAgent")
				}
				nodes = append(nodes, core.Text{
					TestID:  "remote-ai-agent-title",
					Content: headerTitle,
					Style:   core.Style{FontSize: 12.5, FontWeight: 700, Color: colors.Text()},
				})

				if len(agent.ActivePath) > 0 {
					nodes = append(nodes, core.View{
						TestID: "remote-ai-active-path",
						Style: core.Style{
							Padding:      core.Symmetric(4, 8),
							CornerRadius: 6,
							Background:   ui.Alpha(colors.Up(), 0.12),
							Borders:      core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
							BorderColor:  ui.Alpha(colors.Up(), 0.35),
						},
						Children: []core.Node{
							core.Text{
								Content: strings.Join(agent.ActivePath, " → "),
								Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11, Color: colors.Up()},
							},
						},
					})
				}

				if len(agent.Tree) > 0 {
					treeRows := make([]core.Node, 0, len(agent.Tree)+1)
					treeRows = append(treeRows, core.Text{
						Content: ed.T("remote.ai.treeTitle", l10n.Param("count", len(agent.Tree))),
						Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
					})
					for i, n := range agent.Tree {
						label := n.Kind
						if n.Name != "" {
							label += " " + strconv.Quote(n.Name)
						}
						indent := core.Points(max(0, n.Depth)*12 + 4)
						rowBg := core.Color(0)
						labelColor := colors.Text()
						statusColor := colors.Muted()
						switch n.Status {
						case "Running":
							statusColor = colors.Up()
						case "Success":
							statusColor = colors.Accent()
						case "Failure":
							statusColor = colors.Danger()
						}
						if n.Active {
							rowBg = ui.Alpha(colors.Up(), 0.14)
							labelColor = colors.Up()
						}
						treeRows = append(treeRows, core.View{
							TestID: fmt.Sprintf("remote-ai-node-%d", i),
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Gap:            6,
								Padding:        core.Edges{Top: 2, Bottom: 2, Left: indent, Right: 6},
								CornerRadius:   4,
								Background:     rowBg,
							},
							Children: []core.Node{
								core.Text{
									Content: label,
									Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11, Color: labelColor, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								},
								core.Text{
									Content: n.Status,
									Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, FontWeight: 600, Color: statusColor, FlexShrink: core.NoShrink},
								},
							},
						})
					}
					nodes = append(nodes, core.View{
						TestID:   "remote-ai-tree",
						Style:    core.Style{Gap: 2, Padding: core.Edges{Top: 6}, Borders: core.Edges{Top: 1}, BorderColor: colors.Line()},
						Children: treeRows,
					})
				}

				if agent.Machine != nil {
					m := agent.Machine
					mRows := []core.Node{
						core.Text{
							Content: ed.T("remote.ai.machineTitle"),
							Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
						},
						core.View{
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Gap:            6,
								Padding:        core.Symmetric(4, 8),
								CornerRadius:   6,
								Background:     ui.Alpha(colors.Up(), 0.12),
								Borders:        core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
								BorderColor:    ui.Alpha(colors.Up(), 0.35),
							},
							Children: []core.Node{
								core.Text{
									TestID:  "remote-ai-machine-current",
									Content: m.Current,
									Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11.5, FontWeight: 700, Color: colors.Up()},
								},
								core.Text{
									Content: ed.T("remote.ai.machineMeta",
										l10n.Param("step", m.Step),
										l10n.Param("ms", fmt.Sprintf("%.1f", sanitizeNonNegRemoteFloat(m.TimeInStateMs))),
									),
									Style: core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, Color: colors.Muted()},
								},
							},
						},
					}
					if m.HasPrevious {
						mRows = append(mRows, core.Text{
							Content: ed.T("remote.ai.machinePrev", l10n.Param("state", m.Previous)),
							Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11, Color: colors.Muted()},
						})
					}
					if len(m.History) > 0 {
						mRows = append(mRows, core.Text{
							Content: ed.T("remote.ai.machineHistoryTitle", l10n.Param("count", len(m.History))),
							Style:   core.Style{FontSize: 10.5, FontWeight: 700, Color: colors.Muted()},
						})
						start := 0
						if len(m.History) > 10 {
							start = len(m.History) - 10
						}
						for i := len(m.History) - 1; i >= start; i-- {
							tr := m.History[i]
							line := fmt.Sprintf("#%d  %s → %s", tr.Step, tr.From, tr.To)
							if tr.Transition != "" {
								line += " (" + tr.Transition + ")"
							}
							mRows = append(mRows, core.Text{
								Content: line,
								Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, Color: colors.Text()},
							})
						}
					}
					nodes = append(nodes, core.View{
						TestID:   "remote-ai-machine",
						Style:    core.Style{Gap: 4, Padding: core.Edges{Top: 6}, Borders: core.Edges{Top: 1}, BorderColor: colors.Line()},
						Children: mRows,
					})
				}

				if len(agent.Blackboard) > 0 {
					bbSorted := slices.Clone(agent.Blackboard)
					slices.SortFunc(bbSorted, func(a, b gamemcp.AIBlackboardEntryInfo) int {
						return cmp.Compare(a.Key, b.Key)
					})
					bbRows := make([]core.Node, 0, len(bbSorted)+1)
					bbRows = append(bbRows, core.Text{
						Content: ed.T("remote.ai.blackboardTitle", l10n.Param("count", len(bbSorted))),
						Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
					})
					for i, entry := range bbSorted {
						bbRows = append(bbRows, core.View{
							TestID: fmt.Sprintf("remote-ai-bb-%d", i),
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Gap:            6,
								Padding:        core.Symmetric(2, 6),
								CornerRadius:   4,
								Background:     colors.Surface(),
							},
							Children: []core.Node{
								core.Text{
									Content: entry.Key,
									Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11, Color: colors.Text(), FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								},
								core.Text{
									Content: entry.Kind,
									Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 10, Color: colors.Muted(), FlexShrink: core.NoShrink},
								},
								core.Text{
									Content: entry.Value,
									Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11, FontWeight: 600, Color: colors.Accent(), FlexShrink: core.NoShrink},
								},
							},
						})
					}
					nodes = append(nodes, core.View{
						TestID:   "remote-ai-blackboard",
						Style:    core.Style{Gap: 3, Padding: core.Edges{Top: 6}, Borders: core.Edges{Top: 1}, BorderColor: colors.Line()},
						Children: bbRows,
					})
				}

				return core.View{Style: core.Style{Gap: 8}, Children: nodes}
			}),
		},
	}
}

func remoteNetInspectorView(cx *core.Scope, ed *Editor, snapMemo *core.Memo[*RemoteSnapshot]) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "remote-net-panel",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				snap := snapMemo.Get()
				if !snap.Connected {
					return core.Text{
						TestID:  "remote-net-disconnected",
						Content: ed.T("remote.net.disconnected"),
						Style:   core.Style{FontSize: 12, Color: colors.Muted()},
					}
				}
				if snap.Net == nil || !snap.Net.Configured {
					if snap.NetError != "" {
						return core.Text{
							TestID:  "remote-net-error",
							Content: snap.NetError,
							Style:   core.Style{FontSize: 11.5, Color: colors.Danger()},
						}
					}
					return core.Text{
						TestID:  "remote-net-empty",
						Content: ed.T("remote.net.empty"),
						Style:   core.Style{FontSize: 12, Color: colors.Muted()},
					}
				}
				net := snap.Net
				var nodes []core.Node
				if snap.NetError != "" {
					nodes = append(nodes, core.Text{
						TestID:  "remote-net-error",
						Content: snap.NetError,
						Style:   core.Style{FontSize: 11, Color: colors.Danger()},
					})
				}

				// Bandwidth & Inbox summary.
				inboxColor := colors.Text()
				if net.Inbox.UnreliableDropped > 0 || net.Inbox.ReliableRefused > 0 || net.Inbox.ReliableBacklog {
					inboxColor = colors.Warn()
				}
				nodes = append(nodes, core.View{
					TestID: "remote-net-summary",
					Style: core.Style{
						Gap:          4,
						Padding:      core.All(8),
						CornerRadius: 6,
						Background:   colors.Surface(),
						Borders:      core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
						BorderColor:  colors.Line(),
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
							Children: []core.Node{
								core.Text{
									Content: ed.T("remote.net.bandwidthTitle"),
									Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
								},
								core.Text{
									Content: ed.T("remote.net.bandwidthLine",
										l10n.Param("tx", formatRemoteBytesPerSec(net.TotalTxBps)),
										l10n.Param("rx", formatRemoteBytesPerSec(net.TotalRxBps)),
									),
									Style: core.Style{FontFamily: core.FontMonospace, FontSize: 11, FontWeight: 600, Color: colors.Text()},
								},
							},
						},
						core.Text{
							Content: ed.T("remote.net.inboxLine",
								l10n.Param("rel", net.Inbox.Reliable),
								l10n.Param("unrel", net.Inbox.Unreliable),
								l10n.Param("drop", net.Inbox.UnreliableDropped),
								l10n.Param("refused", net.Inbox.ReliableRefused),
							),
							Style: core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, Color: inboxColor},
						},
					},
				})

				// Peers section.
				peerRows := []core.Node{
					core.Text{
						Content: ed.T("remote.net.peersTitle", l10n.Param("count", len(net.Peers))),
						Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
					},
				}
				if len(net.Peers) == 0 {
					peerRows = append(peerRows, core.Text{
						Content: ed.T("remote.net.peersEmpty"),
						Style:   core.Style{FontSize: 11, Color: colors.Muted()},
					})
				} else {
					peersSorted := slices.Clone(net.Peers)
					slices.SortFunc(peersSorted, func(a, b gamemcp.NetPeerInfo) int {
						return cmp.Compare(a.ID, b.ID)
					})
					for i, peer := range peersSorted {
						rttMs := sanitizeNonNegRemoteFloat(peer.RTTMs)
						jitterMs := sanitizeNonNegRemoteFloat(peer.JitterMs)
						lossPct := sanitizeNonNegRemoteFloat(peer.LossPct)
						lossColor := colors.Muted()
						if lossPct >= 5 {
							lossColor = colors.Danger()
						} else if lossPct > 0 {
							lossColor = colors.Warn()
						}
						metricsLine := ed.T("remote.net.peerBandwidth",
							l10n.Param("tx", formatRemoteBytesPerSec(peer.TxBytesPerSec)),
							l10n.Param("rx", formatRemoteBytesPerSec(peer.RxBytesPerSec)),
						)
						if peer.HasLink {
							metricsLine = ed.T("remote.net.peerLink",
								l10n.Param("rtt", fmt.Sprintf("%.1f", rttMs)),
								l10n.Param("jitter", fmt.Sprintf("%.1f", jitterMs)),
								l10n.Param("loss", fmt.Sprintf("%.1f", lossPct)),
							) + " · " + metricsLine
						}
						peerRows = append(peerRows, core.View{
							TestID: fmt.Sprintf("remote-net-peer-%d", i),
							Style: core.Style{
								Gap:          2,
								Padding:      core.Symmetric(4, 6),
								CornerRadius: 6,
								Background:   colors.Surface(),
								Borders:      core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
								BorderColor:  colors.Line(),
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
									Children: []core.Node{
										core.Text{
											Content: peer.Label,
											Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11, FontWeight: 600, Color: colors.Text()},
										},
										core.Text{
											Content: peer.State,
											Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 10, Color: colors.Up()},
										},
									},
								},
								core.Text{
									Content: metricsLine,
									Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, Color: lossColor},
								},
							},
						})
					}
				}
				nodes = append(nodes, core.View{
					TestID:   "remote-net-peers",
					Style:    core.Style{Gap: 4, Padding: core.Edges{Top: 6}, Borders: core.Edges{Top: 1}, BorderColor: colors.Line()},
					Children: peerRows,
				})

				// Channels section.
				if len(net.Channels) > 0 {
					chRows := []core.Node{
						core.Text{
							Content: ed.T("remote.net.channelsTitle", l10n.Param("count", len(net.Channels))),
							Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
						},
					}
					chsSorted := slices.Clone(net.Channels)
					slices.SortFunc(chsSorted, func(a, b gamemcp.NetChannelInfo) int {
						return cmp.Compare(a.Channel, b.Channel)
					})
					for i, ch := range chsSorted {
						chRows = append(chRows, core.View{
							TestID: fmt.Sprintf("remote-net-channel-%d", i),
							Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
							Children: []core.Node{
								core.Text{
									Content: ch.Channel,
									Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11, Color: colors.Text()},
								},
								core.Text{
									Content: ed.T("remote.net.channelRate",
										l10n.Param("bytes", formatRemoteBytesPerSec(ch.BytesPerSec)),
										l10n.Param("packets", fmt.Sprintf("%.1f", sanitizeNonNegRemoteFloat(ch.PacketsPerSec))),
									),
									Style: core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, Color: colors.Muted()},
								},
							},
						})
					}
					nodes = append(nodes, core.View{
						TestID:   "remote-net-channels",
						Style:    core.Style{Gap: 3, Padding: core.Edges{Top: 6}, Borders: core.Edges{Top: 1}, BorderColor: colors.Line()},
						Children: chRows,
					})
				}

				// Replication section.
				rep := net.Replication
				repRows := []core.Node{
					core.Text{
						Content: ed.T("remote.net.replicationTitle"),
						Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
					},
					core.Text{
						Content: ed.T("remote.net.replicationCounts",
							l10n.Param("entities", rep.Entities),
							l10n.Param("snaps", rep.SnapshotsSent),
							l10n.Param("deltas", rep.DeltasSent),
							l10n.Param("deferred", rep.SnapshotsDeferred),
						),
						Style: core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, Color: colors.Text()},
					},
				}
				if rep.Rollbacks > 0 || rep.Mispredictions > 0 || rep.Desyncs > 0 {
					rbCol := colors.Warn()
					if rep.Desyncs > 0 {
						rbCol = colors.Danger()
					}
					repRows = append(repRows, core.Text{
						Content: ed.T("remote.net.rollbackLine",
							l10n.Param("rollbacks", rep.Rollbacks),
							l10n.Param("depth", rep.RollbackDepth),
							l10n.Param("mispred", rep.Mispredictions),
							l10n.Param("desyncs", rep.Desyncs),
						),
						Style: core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, Color: rbCol},
					})
				}
				nodes = append(nodes, core.View{
					TestID:   "remote-net-replication",
					Style:    core.Style{Gap: 3, Padding: core.Edges{Top: 6}, Borders: core.Edges{Top: 1}, BorderColor: colors.Line()},
					Children: repRows,
				})

				// Recent decoded messages.
				if len(net.Recent) > 0 {
					recRows := []core.Node{
						core.Text{
							Content: ed.T("remote.net.recentTitle", l10n.Param("count", len(net.Recent))),
							Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
						},
					}
					start := 0
					if len(net.Recent) > 8 {
						start = len(net.Recent) - 8
					}
					for i := len(net.Recent) - 1; i >= start; i-- {
						ev := net.Recent[i]
						recRows = append(recRows, core.Text{
							Content: fmt.Sprintf("%s #%d %s (%d B)", ev.Dir, ev.Peer, ev.Type, ev.Bytes),
							Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 10.5, Color: colors.Muted()},
						})
					}
					nodes = append(nodes, core.View{
						TestID:   "remote-net-recent",
						Style:    core.Style{Gap: 2, Padding: core.Edges{Top: 6}, Borders: core.Edges{Top: 1}, BorderColor: colors.Line()},
						Children: recRows,
					})
				}

				return core.View{Style: core.Style{Gap: 8}, Children: nodes}
			}),
		},
	}
}

func sanitizeNonNegRemoteFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

func formatRemoteBytesPerSec(bps float64) string {
	bps = sanitizeNonNegRemoteFloat(bps)
	switch {
	case bps >= 1<<20:
		return fmt.Sprintf("%.2f MiB/s", bps/float64(1<<20))
	case bps >= 1<<10:
		return fmt.Sprintf("%.1f KiB/s", bps/float64(1<<10))
	default:
		return fmt.Sprintf("%.0f B/s", bps)
	}
}
