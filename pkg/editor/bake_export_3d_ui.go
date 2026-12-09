package editor

import (
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// BakeExport3DPanelView renders the docked 3D Bake, Path-Trace Render & GLB Export panel
// exposing real lightbake.BakeScene, scenemodel.BakeCSG, scenemodel.EncodeGLB, and
// lightbake.RenderCameraImage / scenemodel.RenderImage directly inside the editor.
func BakeExport3DPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	open := func() bool {
		_ = rev.Get()
		return ed.BakeExport3DOpen() && ed.Doc != nil && !ed.Playing()
	}
	return core.Show{
		When: open,
		Then: func(cx *core.Scope) core.Node {
			fmtI := func(v float64) string { return strconv.Itoa(int(math.Round(v))) }
			row := func(label string, ctrl core.Node) core.Node {
				return core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.Text{Content: label, Style: core.Style{Width: core.Pt(104), FontSize: 12, Color: colors.Muted(), FlexShrink: core.NoShrink}},
						core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{ctrl}},
					},
				}
			}
			secHdr := func(t string) core.Node {
				return core.Text{Content: t, Style: core.Style{FontSize: 11, FontWeight: 700, LetterSpacing: 0.6, Color: colors.Muted()}}
			}

			colStyle := core.Style{FlexGrow: 1, MinWidth: core.Pt(230), Gap: 6}

			// Column 1: Lightmap & CSG Baking
			bakeCol := core.View{
				Style: colStyle,
				Children: []core.Node{
					secHdr(ed.T("bake3d.section.bake")),
					row(ed.T("bake3d.lmResolution"), ui.Select[string]{
						TestID: "bake3d-lm-res",
						Label:  ed.T("bake3d.lmResolution"),
						Options: []ui.Option[string]{
							{Value: "256", Label: "256"},
							{Value: "512", Label: "512"},
							{Value: "1024", Label: "1024"},
							{Value: "2048", Label: "2048"},
						},
						Value: func() string {
							_ = rev.Get()
							return strconv.Itoa(ed.bakeExport3D.lmRes)
						},
						OnChange: func(v string) {
							if n, err := strconv.Atoi(v); err == nil {
								ed.bakeExport3D.lmRes = n
								ed.notify()
							}
						},
					}),
					row(ed.T("bake3d.samples"), ui.NumberInput{
						TestID: "bake3d-lm-samples",
						Label:  ed.T("bake3d.samples"),
						Min:    1,
						Max:    256,
						Step:   8,
						Format: fmtI,
						Value: func() float64 {
							_ = rev.Get()
							return float64(ed.bakeExport3D.lmSamples)
						},
						OnChange: func(v float64) {
							ed.bakeExport3D.lmSamples = max(1, int(math.Round(v)))
							ed.notify()
						},
					}),
					row(ed.T("bake3d.bounces"), ui.NumberInput{
						TestID: "bake3d-lm-bounces",
						Label:  ed.T("bake3d.bounces"),
						Min:    0,
						Max:    8,
						Step:   1,
						Format: fmtI,
						Value: func() float64 {
							_ = rev.Get()
							return float64(ed.bakeExport3D.lmBounces)
						},
						OnChange: func(v float64) {
							ed.bakeExport3D.lmBounces = max(0, int(math.Round(v)))
							ed.notify()
						},
					}),
					ui.HStack{
						Gap: 6,
						Children: []core.Node{
							ui.Button{
								TestID:  "bake3d-run-lightmaps",
								Text:    ed.T("bake3d.bakeLightmaps"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonPrimary,
								Disabled: func() bool {
									_ = rev.Get()
									return ed.Project == nil
								},
								OnPress: func() {
									_, err := ed.BakeLightmaps3D(lightbake.Options{
										Resolution: ed.bakeExport3D.lmRes,
										Samples:    ed.bakeExport3D.lmSamples,
										Bounces:    ed.bakeExport3D.lmBounces,
									})
									ed.report(err)
								},
							},
							ui.Button{
								TestID:  "bake3d-run-csg",
								Text:    ed.T("bake3d.bakeCSG"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonOutline,
								Disabled: func() bool {
									_ = rev.Get()
									obj, _, _ := ed.FindObject(ed.SelectedID)
									return ed.Project == nil || obj == nil || obj.CSG == nil
								},
								OnPress: func() {
									_, _, err := ed.BakeSelectedCSG3D()
									ed.report(err)
								},
							},
						},
					},
				},
			}

			// Column 2: Still / Path-Trace Offline Render
			renderCol := core.View{
				Style: colStyle,
				Children: []core.Node{
					secHdr(ed.T("bake3d.section.render")),
					row(ed.T("bake3d.renderer"), ui.Select[string]{
						TestID: "bake3d-renderer",
						Label:  ed.T("bake3d.renderer"),
						Options: []ui.Option[string]{
							{Value: "raster", Label: ed.T("bake3d.rendererRaster")},
							{Value: "pathtrace", Label: ed.T("bake3d.rendererPathTrace")},
						},
						Value: func() string {
							_ = rev.Get()
							if ed.bakeExport3D.pathtrace {
								return "pathtrace"
							}
							return "raster"
						},
						OnChange: func(v string) {
							ed.bakeExport3D.pathtrace = v == "pathtrace"
							ed.notify()
						},
					}),
					row(ed.T("bake3d.samples"), ui.NumberInput{
						TestID: "bake3d-render-spp",
						Label:  ed.T("bake3d.samples"),
						Min:    1,
						Max:    256,
						Step:   8,
						Format: fmtI,
						Value: func() float64 {
							_ = rev.Get()
							return float64(ed.bakeExport3D.spp)
						},
						OnChange: func(v float64) {
							ed.bakeExport3D.spp = max(1, int(math.Round(v)))
							ed.notify()
						},
					}),
					ui.Button{
						TestID:  "bake3d-run-render",
						Text:    ed.T("bake3d.renderStill"),
						Size:    ui.SizeSmall,
						Variant: ui.ButtonPrimary,
						OnPress: func() {
							_, _, err := ed.RenderStill3D(
								ed.bakeExport3D.pathtrace,
								ed.bakeExport3D.renderW,
								ed.bakeExport3D.renderH,
								ed.bakeExport3D.spp,
								ed.bakeExport3D.bounces,
							)
							ed.report(err)
						},
					},
				},
			}

			// Column 3: GLB Scene & Cutscene Export
			exportCol := core.View{
				Style: colStyle,
				Children: []core.Node{
					secHdr(ed.T("bake3d.section.exportGLB")),
					row(ed.T("bake3d.glbOutput"), ui.Input{
						TestID:      "bake3d-glb-out",
						Label:       ed.T("bake3d.glbOutput"),
						Placeholder: "exports/scene.glb",
						Value: func() string {
							_ = rev.Get()
							return ed.bakeExport3D.glbOut
						},
						OnChange: func(v string) {
							ed.bakeExport3D.glbOut = strings.TrimSpace(v)
							ed.notify()
						},
					}),
					row(ed.T("bake3d.includeCutscene"), SpecSwitch{
						TestID: "bake3d-glb-cutscene",
						Label:  ed.T("bake3d.includeCutscene"),
						Checked: func() bool {
							_ = rev.Get()
							return ed.bakeExport3D.glbWithCut
						},
						OnChange: func(on bool) {
							ed.bakeExport3D.glbWithCut = on
							ed.notify()
						},
					}),
					ui.Button{
						TestID:  "bake3d-run-glb",
						Text:    ed.T("bake3d.exportGLB"),
						Size:    ui.SizeSmall,
						Variant: ui.ButtonPrimary,
						Disabled: func() bool {
							_ = rev.Get()
							return ed.Project == nil
						},
						OnPress: func() {
							_, err := ed.ExportSceneGLB3D(ed.bakeExport3D.glbOut, ed.bakeExport3D.glbWithCut, ed.bakeExport3D.glbFPS)
							ed.report(err)
						},
					},
				},
			}

			// Optional live render preview thumbnail
			previewBox := core.Show{
				When: func() bool {
					_ = rev.Get()
					return ed.bakeExport3D.previewImg != nil
				},
				Then: func(cx *core.Scope) core.Node {
					return core.Canvas{
						TestID: "bake3d-preview-canvas",
						Style: core.Style{
							Width:        core.Pt(240),
							Height:       core.Pt(135),
							CornerRadius: 6,
							BorderWidth:  1,
							BorderColor:  colors.Line(),
							FlexShrink:   core.NoShrink,
						},
						Draw: func(d *core.Drawing, sz core.Size) {
							_ = rev.Get()
							img := ed.bakeExport3D.previewImg
							if img == nil {
								return
							}
							b := img.Bounds()
							iw, ih := float32(b.Dx()), float32(b.Dy())
							d.DrawImageFrom(core.ImageSource{
								Pixels:  img,
								Size:    core.Size{Width: core.Points(iw), Height: core.Points(ih)},
								Version: ed.bakeExport3D.previewVer,
							}, 0, 0, iw, ih, 0, 0, float32(sz.Width), float32(sz.Height))
						},
					}
				},
			}

			return core.View{
				TestID: "bake-export-3d-panel",
				Style: dockedStyle(cx, core.Style{
					Height:      core.Pt(236),
					Background:  colors.Inset(),
					Borders:     core.Edges{Top: 1},
					BorderColor: colors.Line(),
					Padding:     core.All(10),
					Gap:         8,
				}),
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
								Children: []core.Node{
									core.Text{
										TestID:  "bake-export-3d-title",
										Content: ed.T("bake3d.title"),
										Style:   core.Style{FontSize: 13, FontWeight: 700, Color: colors.Text()},
									},
									core.Text{
										TestID: "bake-export-3d-status",
										ContentFunc: func() string {
											_ = rev.Get()
											if ed.bakeExport3D.lastErr != "" {
												return ed.bakeExport3D.lastErr
											}
											return ed.bakeExport3D.status
										},
										Style: core.Style{FontSize: 11.5, Color: colors.Muted()},
									},
								},
							},
							ui.Button{
								TestID:  "bake3d-close",
								Text:    ed.T("envPanel.close"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonGhost,
								OnPress: func() { ed.SetBakeExport3DOpen(false) },
							},
						},
					},
					ui.ScrollView{
						Style:        core.Style{FlexGrow: 1},
						EdgeColor:    colors.Inset,
						ContentStyle: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 16},
						Children: []core.Node{
							bakeCol,
							renderCol,
							exportCol,
							previewBox,
						},
					},
				},
			}
		},
	}
}
