package editor

import (
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/internal/keyname"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

type nodeGraphViewConfig struct {
	TestIDPrefix  string
	Canvas        func() *NodeGraphCanvas
	Model         func() *NodeGraphModel
	OnCommitDrag  func(moved map[string]GraphPos)
	OnConnectWire func(fromNode, fromPort, toNode, toPort string) error
	OnDelete      func(nodeIDs []string, edgeID string) error
	OnAutoLayout  func()
}

func graphToneRole(p theme.Palette, tone GraphTone) theme.Role {
	switch tone {
	case GraphToneAccent:
		return p.Accent
	case GraphToneAdded:
		return p.Added
	case GraphToneChanged:
		return p.Changed
	case GraphToneWarning:
		return p.Warning
	case GraphToneRemoved:
		return p.Removed
	case GraphToneAgent:
		return p.Agent
	default:
		return theme.Role{
			Fg:     p.TextSecondary,
			Fill:   p.Raised,
			Edge:   p.LineRaised,
			OnFill: p.TextPrimary,
		}
	}
}

func graphEdgeDefaultColor(p theme.Palette) core.Color {
	return theme.CompositeOver(ui.Alpha(p.TextFaint, 0.55), p.Viewport)
}

func nodeGraphCanvasView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], cfg nodeGraphViewConfig) core.Node {
	canvasRef := &core.Ref{}
	localRev := core.NewSignal(cx, uint64(0))
	bumpLocal := func() {
		localRev.Set(localRev.GetUntracked() + 1)
	}
	if cx != nil {
		cx.Cleanup(func() {
			if c := cfg.Canvas(); c != nil {
				c.CancelInteraction()
			}
		})
	}

	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		prefix := cfg.TestIDPrefix

		toolbar := core.View{
			TestID: prefix + "-canvas-toolbar",
			Style: core.Style{
				Height:         core.Pt(32),
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(0, 8),
				Gap:            6,
				Background:     p.Panel,
				Borders:        core.Edges{Bottom: 1},
				BorderColor:    p.Line,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
					Children: []core.Node{
						specPanelButton(p, specPanelButtonSpec{
							TestID:  prefix + "-zoom-out",
							Icon:    lucide.ZoomOut,
							Label:   ed.T("nodeGraph.zoomOut"),
							Variant: specBtnQuiet,
							Compact: true,
							OnPress: func() {
								c := cfg.Canvas()
								if c == nil {
									return
								}
								c.ZoomAt(0.85, float32(c.ViewSize.Width)/2, float32(c.ViewSize.Height)/2)
								bumpLocal()
							},
						}),
						core.Text{
							TestID: prefix + "-zoom-label",
							ContentFunc: func() string {
								_ = rev.Get()
								_ = localRev.Get()
								c := cfg.Canvas()
								if c == nil {
									return "100%"
								}
								c.ensureDefaults()
								return fmt.Sprintf("%.0f%%", c.Zoom*100)
							},
							Style: core.Style{
								FontFamily: core.FontMonospace,
								FontSize:   11,
								Color:      p.TextMuted,
								MinWidth:   core.Pt(40),
								TextAlign:  core.TextAlignCenter,
							},
						},
						specPanelButton(p, specPanelButtonSpec{
							TestID:  prefix + "-zoom-in",
							Icon:    lucide.ZoomIn,
							Label:   ed.T("nodeGraph.zoomIn"),
							Variant: specBtnQuiet,
							Compact: true,
							OnPress: func() {
								c := cfg.Canvas()
								if c == nil {
									return
								}
								c.ZoomAt(1.18, float32(c.ViewSize.Width)/2, float32(c.ViewSize.Height)/2)
								bumpLocal()
							},
						}),
						specPanelButton(p, specPanelButtonSpec{
							TestID:  prefix + "-fit",
							Text:    ed.T("nodeGraph.fit"),
							Label:   ed.T("nodeGraph.fit"),
							Variant: specBtnQuiet,
							Compact: true,
							OnPress: func() {
								c := cfg.Canvas()
								m := cfg.Model()
								if c == nil || m == nil {
									return
								}
								c.FitAll(m, float32(c.ViewSize.Width), float32(c.ViewSize.Height))
								bumpLocal()
							},
						}),
						specPanelButton(p, specPanelButtonSpec{
							TestID:  prefix + "-auto-layout",
							Text:    ed.T("nodeGraph.autoLayout"),
							Label:   ed.T("nodeGraph.autoLayout"),
							Variant: specBtnQuiet,
							Compact: true,
							Disabled: func() bool {
								_ = rev.Get()
								return ed.Playing()
							},
							OnPress: func() {
								if cfg.OnAutoLayout != nil {
									cfg.OnAutoLayout()
								}
								c := cfg.Canvas()
								m := cfg.Model()
								if c != nil && m != nil {
									c.FitAll(m, float32(c.ViewSize.Width), float32(c.ViewSize.Height))
								}
								bumpLocal()
							},
						}),
					},
				},
				// Validation error/warning summary badge.
				core.Text{
					TestID: prefix + "-diag-summary",
					ContentFunc: func() string {
						_ = rev.Get()
						m := cfg.Model()
						if m == nil {
							return ""
						}
						errs := m.ErrorCount()
						warns := m.WarningCount()
						if errs == 0 && warns == 0 {
							return ed.T("nodeGraph.valid")
						}
						return ed.T("nodeGraph.diagSummary",
							l10n.Param("errors", errs),
							l10n.Param("warnings", warns),
						)
					},
					StyleFunc: func() core.Style {
						_ = rev.Get()
						curPal := ed.Palette(cx)
						col := curPal.Added.Fg
						if m := cfg.Model(); m != nil {
							if m.ErrorCount() > 0 {
								col = curPal.Removed.Fg
							} else if m.WarningCount() > 0 {
								col = curPal.Warning.Fg
							}
						}
						return core.Style{FontSize: 11.5, FontWeight: 500, Color: col}
					},
				},
			},
		}

		canvasWrap := core.View{
			TestID:    prefix + "-canvas-wrap",
			Ref:       canvasRef,
			Focusable: func() bool { return true },
			Style: core.Style{
				FlexGrow:   1,
				FlexBasis:  core.Pt(0),
				MinHeight:  core.Pt(0),
				Position:   core.Relative,
				Background: p.Viewport,
				Overflow:   core.Hidden,
			},
			OnLayout: func(b core.Bounds) {
				c := cfg.Canvas()
				if c == nil {
					return
				}
				c.ViewSize = b.Size
				if !c.fittedOnce && b.Size.Width > 0 && b.Size.Height > 0 {
					if m := cfg.Model(); m != nil && len(m.Nodes) > 0 {
						c.FitAll(m, float32(b.Size.Width), float32(b.Size.Height))
						bumpLocal()
					}
				}
			},
			OnKeyDown: func(ev core.KeyEvent) bool {
				c := cfg.Canvas()
				if c == nil {
					return false
				}
				hasMod := ev.Modifiers.Platform || ev.Modifiers.Control || ev.Modifiers.Alt
				switch keyname.Latin(ev) {
				case "escape":
					if c.CancelInteraction() {
						bumpLocal()
						ed.notify()
						return true
					}
				case "delete", "backspace":
					if hasMod || ed.Playing() || cfg.OnDelete == nil {
						return false
					}
					if len(c.SelectedNodes) > 0 || c.SelectedEdge != "" {
						ed.report(cfg.OnDelete(slices.Clone(c.SelectedNodes), c.SelectedEdge))
						bumpLocal()
						return true
					}
				case "f":
					if hasMod {
						return false
					}
					if m := cfg.Model(); m != nil {
						c.FitAll(m, float32(c.ViewSize.Width), float32(c.ViewSize.Height))
						bumpLocal()
						return true
					}
				}
				return false
			},
			OnWheel: func(ev core.WheelEvent) bool {
				c := cfg.Canvas()
				if c == nil {
					return true
				}
				if ev.Touchpad && !ev.Modifiers.Control && !ev.Modifiers.Platform {
					c.PanBy(-float32(ev.Delta.X), -float32(ev.Delta.Y))
					bumpLocal()
					return true
				}
				if ev.Delta.Y == 0 {
					return true
				}
				factor := float32(math.Pow(1.0015, float64(-ev.Delta.Y)))
				c.ZoomAt(factor, float32(ev.Position.X), float32(ev.Position.Y))
				bumpLocal()
				return true
			},
			OnBlur: func() {
				if c := cfg.Canvas(); c != nil && c.CancelInteraction() {
					bumpLocal()
					ed.notify()
				}
			},
			OnMouseDown: func(ev core.MouseButtonEvent) {
				canvasRef.Focus()
				c := cfg.Canvas()
				m := cfg.Model()
				if c == nil || m == nil || c.Dragging() {
					return
				}
				sx, sy := float32(ev.Position.X), float32(ev.Position.Y)
				vw, vh := float32(c.ViewSize.Width), float32(c.ViewSize.Height)

				// 1. Minimap click-pan.
				if ev.Button == core.MouseButtonLeft {
					if mmX, mmY, mmW, mmH, vis := c.MinimapRect(vw, vh); vis {
						if sx >= mmX && sx <= mmX+mmW && sy >= mmY && sy <= mmY+mmH {
							c.BeginMinimapDrag(m, sx, sy, vw, vh)
							bumpLocal()
							return
						}
					}
				}

				// 2. Middle button or Alt+Left pans.
				if ev.Button == core.MouseButtonMiddle || (ev.Button == core.MouseButtonLeft && ev.Modifiers.Alt) {
					c.Panning = true
					c.panLastSX = sx
					c.panLastSY = sy
					bumpLocal()
					return
				}
				if ev.Button != core.MouseButtonLeft {
					return
				}

				wx, wy := c.ScreenToWorld(sx, sy)
				portHitR := graphPortHitR / max(c.Zoom, 0.5)

				// 3. Output port starts wire drag.
				if !ed.Playing() {
					if nodeID, portID, ok := c.HitTestPort(m, wx, wy, GraphPortOut, portHitR); ok {
						if c.BeginWireDrag(m, nodeID, portID, wx, wy) {
							bumpLocal()
							ed.notify()
							return
						}
					}
				}

				// 4. Node card selects and starts single/multi-node drag.
				if nodeID := c.HitTestNode(m, wx, wy); nodeID != "" {
					if ev.Modifiers.Shift {
						c.ToggleSelectNode(nodeID)
						ed.notify()
						bumpLocal()
						return
					}
					if !c.IsNodeSelected(nodeID) {
						c.SelectNode(nodeID)
					}
					if !ed.Playing() {
						c.BeginNodeDrag(m, nodeID, wx, wy)
					}
					ed.notify()
					bumpLocal()
					return
				}

				// 5. Edge selection.
				edgeTol := float32(8) / max(c.Zoom, 0.5)
				if edgeID := c.HitTestEdge(m, wx, wy, edgeTol); edgeID != "" {
					c.SelectEdge(edgeID)
					ed.notify()
					bumpLocal()
					return
				}

				// 6. Empty canvas background starts box-select marquee.
				c.BeginBoxSelect(wx, wy, ev.Modifiers.Shift)
				bumpLocal()
			},
			OnMouseMove: func(ev core.MouseEvent) {
				c := cfg.Canvas()
				m := cfg.Model()
				if c == nil || m == nil || !c.Dragging() {
					return
				}
				sx, sy := float32(ev.Position.X), float32(ev.Position.Y)
				vw, vh := float32(c.ViewSize.Width), float32(c.ViewSize.Height)
				if ev.PressedButton == core.MouseButtonNone {
					// Pointer released outside view: finalize gracefully.
					if c.NodeDrag.Active {
						if moved, changed := c.EndNodeDrag(); changed && cfg.OnCommitDrag != nil && !ed.Playing() {
							cfg.OnCommitDrag(moved)
						}
					}
					c.CancelInteraction()
					bumpLocal()
					return
				}
				switch {
				case c.MinimapDrag:
					c.PanFromMinimapPoint(m, sx, sy, vw, vh)
					bumpLocal()
				case c.Panning:
					c.PanBy(sx-c.panLastSX, sy-c.panLastSY)
					c.panLastSX = sx
					c.panLastSY = sy
					bumpLocal()
				case c.WireDrag.Active:
					wx, wy := c.ScreenToWorld(sx, sy)
					c.UpdateWireDrag(m, wx, wy)
					bumpLocal()
				case c.NodeDrag.Active:
					wx, wy := c.ScreenToWorld(sx, sy)
					c.UpdateNodeDrag(wx, wy)
					bumpLocal()
				case c.BoxSelectOp.Active:
					wx, wy := c.ScreenToWorld(sx, sy)
					c.UpdateBoxSelect(wx, wy)
					bumpLocal()
				}
			},
			OnMouseUp: func(ev core.MouseButtonEvent) {
				c := cfg.Canvas()
				m := cfg.Model()
				if c == nil || m == nil {
					return
				}
				switch {
				case c.MinimapDrag:
					c.EndMinimapDrag()
					bumpLocal()
				case c.Panning:
					c.Panning = false
					bumpLocal()
				case c.WireDrag.Active:
					fromN, fromP, toN, toP, ok, reason := c.EndWireDrag(m)
					if ok && cfg.OnConnectWire != nil && !ed.Playing() {
						ed.report(cfg.OnConnectWire(fromN, fromP, toN, toP))
					} else if reason != "" {
						ed.Status = reason
						ed.notify()
					}
					bumpLocal()
				case c.NodeDrag.Active:
					if moved, changed := c.EndNodeDrag(); changed && cfg.OnCommitDrag != nil && !ed.Playing() {
						cfg.OnCommitDrag(moved)
					}
					bumpLocal()
				case c.BoxSelectOp.Active:
					c.EndBoxSelect(m)
					ed.notify()
					bumpLocal()
				}
			},
			Children: []core.Node{
				core.Show{
					When: func() bool {
						_ = rev.Get()
						_ = localRev.Get()
						c := cfg.Canvas()
						return c != nil && c.Dragging()
					},
					Then: func(cx *core.Scope) core.Node {
						cx.OnKey("escape", func() {
							if c := cfg.Canvas(); c != nil && c.CancelInteraction() {
								bumpLocal()
								ed.notify()
							}
						})
						return core.View{PointerEvents: core.PointerEventsNone}
					},
				},
				core.Canvas{
					TestID: prefix + "-canvas",
					Label:  ed.T("nodeGraph.canvasLabel"),
					Style: core.Style{
						Width:  core.Pct(100),
						Height: core.Pct(100),
					},
					Draw: func(d *core.Drawing, size core.Size) {
						_ = rev.Get()
						_ = localRev.Get()
						c := cfg.Canvas()
						m := cfg.Model()
						if c != nil {
							c.ViewSize = size
						}
						drawNodeGraphCanvas(d, size, ed.Palette(cx), c, m)
					},
				},
			},
		}

		return core.View{
			TestID: prefix + "-graph-pane",
			Style: core.Style{
				FlexGrow:  1,
				FlexBasis: core.Pt(0),
				MinHeight: core.Pt(0),
				Overflow:  core.Hidden,
			},
			Children: []core.Node{
				toolbar,
				canvasWrap,
			},
		}
	})
}

func drawNodeGraphCanvas(d *core.Drawing, size core.Size, p theme.Palette, c *NodeGraphCanvas, m *NodeGraphModel) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	// Spec dot-grid background aligned to world space pan/zoom.
	d.SetFillColor(p.Viewport).FillRect(0, 0, w, h)
	if c == nil {
		return
	}
	c.ensureDefaults()
	gridStep := 20 * c.Zoom
	for gridStep < 12 {
		gridStep *= 2
	}
	for gridStep > 40 {
		gridStep /= 2
	}
	startX := float32(math.Mod(float64(c.PanX), float64(gridStep)))
	if startX < 0 {
		startX += gridStep
	}
	startY := float32(math.Mod(float64(c.PanY), float64(gridStep)))
	if startY < 0 {
		startY += gridStep
	}
	d.SetFillColor(p.ViewportDot)
	for gy := startY; gy < h; gy += gridStep {
		for gx := startX; gx < w; gx += gridStep {
			d.FillRect(gx, gy, 1.5, 1.5)
		}
	}

	if m == nil {
		return
	}

	edgeFont := core.Font{Size: 10.5}
	titleFont := core.Font{Size: core.Points(clampFloat32(12*c.Zoom, 9, 16)), Weight: core.FontWeightSemibold}
	subFont := core.Font{Size: core.Points(clampFloat32(10.5*c.Zoom, 8.5, 14))}
	badgeFont := core.Font{Size: 9.5, Weight: core.FontWeightSemibold}

	// 1. Edges (smooth cubic Béziers with directional arrowheads and labels).
	defaultEdgeCol := graphEdgeDefaultColor(p)
	for _, e := range m.Edges {
		wx1, wy1, ok1 := c.edgePortPos(m, e.FromNode, e.FromPort, GraphPortOut)
		wx2, wy2, ok2 := c.edgePortPos(m, e.ToNode, e.ToPort, GraphPortIn)
		if !ok1 || !ok2 {
			continue
		}
		sx1, sy1 := c.WorldToScreen(wx1, wy1)
		sx2, sy2 := c.WorldToScreen(wx2, wy2)
		wc1x, wc1y, wc2x, wc2y := bezierControlPoints(wx1, wy1, wx2, wy2, m.LayoutDir)
		sc1x, sc1y := c.WorldToScreen(wc1x, wc1y)
		sc2x, sc2y := c.WorldToScreen(wc2x, wc2y)

		col := defaultEdgeCol
		if e.Tone != GraphToneNeutral {
			col = graphToneRole(p, e.Tone).Fg
		}
		if e.Invalid {
			col = p.Removed.Fg
		}
		lw := float32(1.6)
		if c.SelectedEdge == e.ID {
			col = p.Accent.Fg
			lw = 2.4
		}
		d.Save()
		d.SetStrokeColor(col).SetLineWidth(lw)
		if e.Dashed || e.Invalid {
			d.SetLineDash(5, 4)
		}
		d.BeginPath().MoveTo(sx1, sy1).CubicTo(sc1x, sc1y, sc2x, sc2y, sx2, sy2).Stroke()
		d.Restore()
		drawArrowHead(d, sc2x, sc2y, sx2, sy2, col)

		if e.Label != "" && c.Zoom >= 0.55 {
			mx, my := evalCubicBezier(sx1, sy1, sc1x, sc1y, sc2x, sc2y, sx2, sy2, 0.5)
			lbl := truncateGraphText(e.Label, 24)
			pillW := float32(utf8.RuneCountInString(lbl))*6.2 + 12
			pillH := float32(18)
			d.SetFillColor(p.Bg).FillRect(mx-pillW/2, my-pillH/2, pillW, pillH)
			d.SetStrokeColor(p.LineRaised).SetLineWidth(1).StrokeRect(mx-pillW/2, my-pillH/2, pillW, pillH)
			d.SetFillColor(p.TextMuted).FillText(lbl, mx-pillW/2+6, my+4, edgeFont)
		}
	}

	// 2. Live wire drag preview Bézier.
	if c.WireDrag.Active {
		if wx1, wy1, ok := c.edgePortPos(m, c.WireDrag.FromNode, c.WireDrag.FromPort, GraphPortOut); ok {
			wx2, wy2 := c.WireDrag.CursorWorldX, c.WireDrag.CursorWorldY
			if c.WireDrag.HoverNode != "" && c.WireDrag.HoverPort != "" {
				if hx, hy, hok := c.edgePortPos(m, c.WireDrag.HoverNode, c.WireDrag.HoverPort, GraphPortIn); hok {
					wx2, wy2 = hx, hy
				}
			}
			sx1, sy1 := c.WorldToScreen(wx1, wy1)
			sx2, sy2 := c.WorldToScreen(wx2, wy2)
			wc1x, wc1y, wc2x, wc2y := bezierControlPoints(wx1, wy1, wx2, wy2, m.LayoutDir)
			sc1x, sc1y := c.WorldToScreen(wc1x, wc1y)
			sc2x, sc2y := c.WorldToScreen(wc2x, wc2y)
			col := p.Accent.Fg
			if c.WireDrag.HoverNode != "" && !c.WireDrag.Valid {
				col = p.Removed.Fg
			}
			d.Save()
			d.SetStrokeColor(col).SetLineWidth(2).SetLineDash(6, 4)
			d.BeginPath().MoveTo(sx1, sy1).CubicTo(sc1x, sc1y, sc2x, sc2y, sx2, sy2).Stroke()
			d.Restore()
		}
	}

	// 3. Node cards with header, badges, ports, selection ring, and validation badges.
	for i := range m.Nodes {
		n := &m.Nodes[i]
		wx, wy := c.NodePosition(n)
		nw, nh := n.effectiveSize()
		sx, sy := c.WorldToScreen(wx, wy)
		sw, sh := nw*c.Zoom, nh*c.Zoom
		if sx+sw < -20 || sy+sh < -20 || sx > w+20 || sy > h+20 {
			continue
		}
		diags := m.NodeDiagnostics(n.ID)
		hasErr, hasWarn := false, false
		for _, dg := range diags {
			if dg.Severity == GraphDiagError {
				hasErr = true
			} else {
				hasWarn = true
			}
		}

		role := graphToneRole(p, n.Tone)
		selected := c.IsNodeSelected(n.ID)
		cardBg := p.Raised
		if n.Dimmed {
			cardBg = p.Inset
		} else if selected || n.Highlight {
			cardBg = theme.CompositeOver(ui.Alpha(p.Accent.Fg, 0.12), p.Raised)
		}
		borderCol := p.LineRaised
		borderW := float32(1)
		if hasErr {
			borderCol = p.Removed.Fg
			borderW = 2
		} else if hasWarn {
			borderCol = p.Warning.Fg
			borderW = 1.6
		}
		if selected {
			borderCol = p.Accent.Fg
			borderW = 2.2
		}

		d.SetFillColor(cardBg).FillRect(sx, sy, sw, sh)
		// Top accent header bar.
		headerH := min(22*c.Zoom, sh*0.42)
		headerBg := theme.CompositeOver(ui.Alpha(role.Fg, 0.16), p.Panel)
		d.SetFillColor(headerBg).FillRect(sx, sy, sw, headerH)
		d.SetStrokeColor(borderCol).SetLineWidth(borderW).StrokeRect(sx, sy, sw, sh)

		if c.Zoom >= 0.45 {
			titleCol := p.TextPrimary
			if n.Dimmed {
				titleCol = p.TextFaint
			}
			maxChars := max(int((sw-16)/6.8), 6)
			d.SetFillColor(titleCol).FillText(truncateGraphText(n.Title, maxChars), sx+8*c.Zoom, sy+headerH*0.72, titleFont)
			if n.Subtitle != "" && sh > headerH+16 {
				d.SetFillColor(p.TextMuted).FillText(truncateGraphText(n.Subtitle, maxChars+2), sx+8*c.Zoom, sy+headerH+16*c.Zoom, subFont)
			}
			// Compact badges row.
			if len(n.Badges) > 0 && sh > headerH+32 {
				bx := sx + 8*c.Zoom
				by := sy + sh - 18*c.Zoom
				for _, b := range n.Badges {
					if bx > sx+sw-24 {
						break
					}
					br := graphToneRole(p, b.Tone)
					txt := truncateGraphText(b.Text, 12)
					bw := float32(utf8.RuneCountInString(txt))*5.6 + 8
					bh := float32(14)
					d.SetFillColor(br.Fill).FillRect(bx, by, bw, bh)
					d.SetStrokeColor(br.Edge).SetLineWidth(1).StrokeRect(bx, by, bw, bh)
					d.SetFillColor(br.Fg).FillText(txt, bx+4, by+10.5, badgeFont)
					bx += bw + 4
				}
			}
		}

		// Validation error/warning badge at top-right corner of the node.
		if hasErr || hasWarn {
			badgeRole := p.Warning
			badgeText := fmt.Sprintf("!%d", len(diags))
			if hasErr {
				badgeRole = p.Removed
			}
			bw := float32(utf8.RuneCountInString(badgeText))*6.4 + 10
			bh := float32(16)
			bx := sx + sw - bw - 4
			by := sy - bh/2
			d.SetFillColor(badgeRole.Fg).FillRect(bx, by, bw, bh)
			d.SetFillColor(badgeRole.OnFill).FillText(badgeText, bx+5, by+12, badgeFont)
		}

		// Input and output port sockets.
		pr := clampFloat32(graphPortRadius*c.Zoom, 3.5, 8)
		drawPort := func(port GraphPort, dir GraphPortDir) {
			pwx, pwy, ok := c.edgePortPos(m, n.ID, port.ID, dir)
			if !ok {
				return
			}
			psx, psy := c.WorldToScreen(pwx, pwy)
			fill := p.Panel
			stroke := p.TextMuted
			if c.WireDrag.Active && dir == GraphPortIn && c.WireDrag.HoverNode == n.ID && c.WireDrag.HoverPort == port.ID {
				if c.WireDrag.Valid {
					fill = p.Accent.Fg
					stroke = p.TextPrimary
				} else {
					fill = p.Removed.Fg
					stroke = p.TextPrimary
				}
			} else if c.WireDrag.Active && dir == GraphPortOut && c.WireDrag.FromNode == n.ID && c.WireDrag.FromPort == port.ID {
				fill = p.Accent.Fg
				stroke = p.TextPrimary
			}
			d.SetFillColor(fill).BeginPath().Arc(psx, psy, pr, 0, float32(2*math.Pi), false).Fill()
			d.SetStrokeColor(stroke).SetLineWidth(1.5).BeginPath().Arc(psx, psy, pr, 0, float32(2*math.Pi), false).Stroke()
		}
		for _, pt := range n.Inputs {
			drawPort(pt, GraphPortIn)
		}
		for _, pt := range n.Outputs {
			drawPort(pt, GraphPortOut)
		}
	}

	// 4. Box-select marquee rectangle.
	if c.BoxSelectOp.Active {
		x0, y0 := c.WorldToScreen(c.BoxSelectOp.StartWX, c.BoxSelectOp.StartWY)
		x1, y1 := c.WorldToScreen(c.BoxSelectOp.EndWX, c.BoxSelectOp.EndWY)
		rx, ry := min(x0, x1), min(y0, y1)
		rw, rh := float32(math.Abs(float64(x1-x0))), float32(math.Abs(float64(y1-y0)))
		if rw > 1 || rh > 1 {
			d.SetFillColor(ui.Alpha(p.Accent.Fg, 0.14)).FillRect(rx, ry, rw, rh)
			d.Save()
			d.SetStrokeColor(p.Accent.Fg).SetLineWidth(1.2).SetLineDash(4, 3).StrokeRect(rx, ry, rw, rh)
			d.Restore()
		}
	}

	// 5. Minimap overlay in the bottom-right corner.
	if mmX, mmY, mmW, mmH, scale, wMinX, wMinY, ok := c.minimapTransform(m, w, h); ok && scale > 0 {
		const innerPad float32 = 6
		d.SetFillColor(ui.Alpha(p.Panel, 0.92)).FillRect(mmX, mmY, mmW, mmH)
		d.SetStrokeColor(p.LineRaised).SetLineWidth(1).StrokeRect(mmX, mmY, mmW, mmH)
		for i := range m.Nodes {
			n := &m.Nodes[i]
			nx, ny := c.NodePosition(n)
			nw, nh := n.effectiveSize()
			rx := mmX + innerPad + (nx-wMinX)*scale
			ry := mmY + innerPad + (ny-wMinY)*scale
			rw := max(nw*scale, 3)
			rh := max(nh*scale, 2.5)
			col := p.TextFaint
			if c.IsNodeSelected(n.ID) {
				col = p.Accent.Fg
			} else if nDiags := m.NodeDiagnostics(n.ID); len(nDiags) > 0 {
				hasErr := false
				for _, dg := range nDiags {
					if dg.Severity == GraphDiagError {
						hasErr = true
						break
					}
				}
				if hasErr {
					col = p.Removed.Fg
				} else {
					col = p.Warning.Fg
				}
			} else if n.Tone != GraphToneNeutral {
				col = graphToneRole(p, n.Tone).Fg
			}
			d.SetFillColor(col).FillRect(rx, ry, rw, rh)
		}
		// Viewport indicator rectangle.
		vx0, vy0 := c.ScreenToWorld(0, 0)
		vx1, vy1 := c.ScreenToWorld(w, h)
		ivx := mmX + innerPad + (vx0-wMinX)*scale
		ivy := mmY + innerPad + (vy0-wMinY)*scale
		ivw := max((vx1-vx0)*scale, 6)
		ivh := max((vy1-vy0)*scale, 6)
		d.SetFillColor(ui.Alpha(p.Accent.Fg, 0.12)).FillRect(ivx, ivy, ivw, ivh)
		d.SetStrokeColor(p.Accent.Fg).SetLineWidth(1.2).StrokeRect(ivx, ivy, ivw, ivh)
	}
}

func truncateGraphText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return string(r[:1])
	}
	return string(r[:maxRunes-1]) + "…"
}
