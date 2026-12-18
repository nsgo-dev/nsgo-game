package editor

import (
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// NewAssetDialogView renders the modal dialog for creating a new skeletal rig (*.skel.yaml),
// 3D GridMap (*.gridmap.yaml), or YAML tileset (*.tileset.yaml) inside the open project.
func NewAssetDialogView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	pal := ed.Palette(cx)
	formatInt := func(v float64) string { return strconv.Itoa(int(math.Round(v))) }

	isOpen := func() bool {
		_ = rev.Get()
		return ed.NewAssetDialogOpen()
	}
	onClose := bindDialogFocusRestore(cx, ed, isOpen)

	kindMemo := core.NewMemo(cx, func() NewAssetKind {
		_ = rev.Get()
		return ed.NewAssetDialogKind()
	})
	tilesetSourceMemo := core.NewMemo(cx, func() string {
		_ = rev.Get()
		return ed.NewAssetDialog().TilesetSource
	})

	confirm := func() {
		if err := ed.ConfirmNewAssetDialog(); err != nil {
			ed.report(err)
		}
	}

	field := func(label string, control core.Node) core.Node {
		return core.View{
			Style: core.Style{Gap: 4},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 11.5, FontWeight: 600, Color: colors.Muted()},
				},
				control,
			},
		}
	}

	atlasOpts := func(current string) []ui.Option[string] {
		names := ed.atlasNames()
		opts := make([]ui.Option[string], 0, len(names)+1)
		listed := false
		for _, n := range names {
			listed = listed || n == current
			opts = append(opts, ui.Option[string]{Value: n, Label: n})
		}
		if current != "" && !listed {
			opts = append([]ui.Option[string]{{Value: current, Label: current}}, opts...)
		}
		return opts
	}

	modelOpts := func(current string) []ui.Option[string] {
		files := ed.ProjectModelFiles()
		opts := make([]ui.Option[string], 0, len(files)+2)
		opts = append(opts, ui.Option[string]{Value: "", Label: ed.T("newAsset.noneOption")})
		listed := current == ""
		for _, f := range files {
			listed = listed || f == current
			opts = append(opts, ui.Option[string]{Value: f, Label: f})
		}
		if current != "" && !listed {
			opts = append(opts, ui.Option[string]{Value: current, Label: current})
		}
		return opts
	}

	imageOpts := func(current string) []ui.Option[string] {
		files := ed.ProjectImageFiles()
		opts := make([]ui.Option[string], 0, len(files)+1)
		listed := false
		for _, f := range files {
			listed = listed || f == current
			opts = append(opts, ui.Option[string]{Value: f, Label: f})
		}
		if current != "" && !listed {
			opts = append([]ui.Option[string]{{Value: current, Label: current}}, opts...)
		}
		return opts
	}

	body := core.Dynamic(func(cx *core.Scope) core.Node {
		kind := kindMemo.Get()
		if kind == NewAssetNone {
			return core.View{}
		}
		var rows []core.Node
		rows = append(rows, field(ed.T("newAsset.pathLabel"), specInputField(cx, ed, ui.Input{
			TestID:    "new-asset-path",
			Label:     ed.T("newAsset.pathLabel"),
			AutoFocus: true,
			Value: func() string {
				_ = rev.Get()
				return ed.NewAssetDialog().Path
			},
			OnChange: ed.SetNewAssetPath,
			OnSubmit: func(string) { confirm() },
		})))

		switch kind {
		case NewAssetRig:
			rows = append(rows, field(ed.T("newAsset.nameLabel"), specInputField(cx, ed, ui.Input{
				TestID:      "new-asset-rig-name",
				Label:       ed.T("newAsset.nameLabel"),
				Placeholder: ed.T("newAsset.nameOptional"),
				Value: func() string {
					_ = rev.Get()
					return ed.NewAssetDialog().Name
				},
				OnChange: ed.SetNewAssetName,
				OnSubmit: func(string) { confirm() },
			})))
			var atlasControl core.Node
			if len(ed.atlasNames()) > 0 {
				atlasControl = ui.Select[string]{
					TestID:      "new-asset-rig-atlas",
					Label:       ed.T("newAsset.atlasLabel"),
					Placeholder: ed.T("newAsset.atlasPlaceholder"),
					Searchable:  true,
					Style:       core.Style{Width: core.Pct(100)},
					OptionsFunc: func() []ui.Option[string] {
						_ = rev.Get()
						return atlasOpts(ed.NewAssetDialog().Atlas)
					},
					Value: func() string {
						_ = rev.Get()
						return ed.NewAssetDialog().Atlas
					},
					OnChange: ed.SetNewAssetAtlas,
				}
			} else {
				atlasControl = specInputField(cx, ed, ui.Input{
					TestID:      "new-asset-rig-atlas",
					Label:       ed.T("newAsset.atlasLabel"),
					Placeholder: ed.T("newAsset.atlasPlaceholder"),
					Value: func() string {
						_ = rev.Get()
						return ed.NewAssetDialog().Atlas
					},
					OnChange: ed.SetNewAssetAtlas,
					OnSubmit: func(string) { confirm() },
				})
			}
			rows = append(rows, field(ed.T("newAsset.atlasLabel"), atlasControl))

		case NewAssetGridMap:
			var libControl core.Node
			if len(ed.ProjectModelFiles()) > 0 {
				libControl = ui.Select[string]{
					TestID:      "new-asset-gridmap-library",
					Label:       ed.T("newAsset.meshLibraryLabel"),
					Placeholder: ed.T("newAsset.meshLibraryPlaceholder"),
					Searchable:  true,
					Style:       core.Style{Width: core.Pct(100)},
					OptionsFunc: func() []ui.Option[string] {
						_ = rev.Get()
						return modelOpts(ed.NewAssetDialog().MeshLibrary)
					},
					Value: func() string {
						_ = rev.Get()
						return ed.NewAssetDialog().MeshLibrary
					},
					OnChange: ed.SetNewAssetMeshLibrary,
				}
			} else {
				libControl = specInputField(cx, ed, ui.Input{
					TestID:      "new-asset-gridmap-library",
					Label:       ed.T("newAsset.meshLibraryLabel"),
					Placeholder: ed.T("newAsset.meshLibraryPlaceholder"),
					Value: func() string {
						_ = rev.Get()
						return ed.NewAssetDialog().MeshLibrary
					},
					OnChange: ed.SetNewAssetMeshLibrary,
					OnSubmit: func(string) { confirm() },
				})
			}
			rows = append(rows,
				field(ed.T("newAsset.meshLibraryLabel"), libControl),
				field(ed.T("newAsset.cellSizeLabel"), core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
							ui.NumberInput{
								TestID:      "new-asset-gridmap-cell-x",
								Label:       ed.T("newAsset.cellX"),
								LeadingText: "X",
								Step:        0.5,
								Value: func() float64 {
									_ = rev.Get()
									return float64(ed.NewAssetDialog().CellSize.X)
								},
								OnChange: func(v float64) {
									cs := ed.NewAssetDialog().CellSize
									ed.SetNewAssetCellSize(math3d.Vec3{X: float32(v), Y: cs.Y, Z: cs.Z})
								},
							},
						}},
						core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
							ui.NumberInput{
								TestID:      "new-asset-gridmap-cell-y",
								Label:       ed.T("newAsset.cellY"),
								LeadingText: "Y",
								Step:        0.5,
								Value: func() float64 {
									_ = rev.Get()
									return float64(ed.NewAssetDialog().CellSize.Y)
								},
								OnChange: func(v float64) {
									cs := ed.NewAssetDialog().CellSize
									ed.SetNewAssetCellSize(math3d.Vec3{X: cs.X, Y: float32(v), Z: cs.Z})
								},
							},
						}},
						core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
							ui.NumberInput{
								TestID:      "new-asset-gridmap-cell-z",
								Label:       ed.T("newAsset.cellZ"),
								LeadingText: "Z",
								Step:        0.5,
								Value: func() float64 {
									_ = rev.Get()
									return float64(ed.NewAssetDialog().CellSize.Z)
								},
								OnChange: func(v float64) {
									cs := ed.NewAssetDialog().CellSize
									ed.SetNewAssetCellSize(math3d.Vec3{X: cs.X, Y: cs.Y, Z: float32(v)})
								},
							},
						}},
					},
				}),
			)

		case NewAssetTileset:
			rows = append(rows,
				field(ed.T("newAsset.nameLabel"), specInputField(cx, ed, ui.Input{
					TestID:      "new-asset-tileset-name",
					Label:       ed.T("newAsset.nameLabel"),
					Placeholder: ed.T("newAsset.nameOptional"),
					Value: func() string {
						_ = rev.Get()
						return ed.NewAssetDialog().Name
					},
					OnChange: ed.SetNewAssetName,
					OnSubmit: func(string) { confirm() },
				})),
				field(ed.T("newAsset.tilesetSourceLabel"), core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						ui.ToggleButton{
							TestID: "new-asset-tileset-source-image",
							Text:   ed.T("newAsset.sourceImage"),
							On:     func() bool { return tilesetSourceMemo.Get() != "atlas" },
							OnChange: func(on bool) {
								if on {
									ed.SetNewAssetTilesetSource("image")
								}
							},
						},
						ui.ToggleButton{
							TestID: "new-asset-tileset-source-atlas",
							Text:   ed.T("newAsset.sourceAtlas"),
							On:     func() bool { return tilesetSourceMemo.Get() == "atlas" },
							OnChange: func(on bool) {
								if on {
									ed.SetNewAssetTilesetSource("atlas")
								}
							},
						},
					},
				}),
				core.Dynamic(func(cx *core.Scope) core.Node {
					if tilesetSourceMemo.Get() == "atlas" {
						var atlasControl core.Node
						if len(ed.atlasNames()) > 0 {
							atlasControl = ui.Select[string]{
								TestID:      "new-asset-tileset-atlas",
								Label:       ed.T("newAsset.atlasLabel"),
								Placeholder: ed.T("newAsset.atlasPlaceholder"),
								Searchable:  true,
								Style:       core.Style{Width: core.Pct(100)},
								OptionsFunc: func() []ui.Option[string] {
									_ = rev.Get()
									return atlasOpts(ed.NewAssetDialog().Atlas)
								},
								Value: func() string {
									_ = rev.Get()
									return ed.NewAssetDialog().Atlas
								},
								OnChange: ed.SetNewAssetAtlas,
							}
						} else {
							atlasControl = specInputField(cx, ed, ui.Input{
								TestID:      "new-asset-tileset-atlas",
								Label:       ed.T("newAsset.atlasLabel"),
								Placeholder: ed.T("newAsset.atlasPlaceholder"),
								Value: func() string {
									_ = rev.Get()
									return ed.NewAssetDialog().Atlas
								},
								OnChange: ed.SetNewAssetAtlas,
								OnSubmit: func(string) { confirm() },
							})
						}
						return field(ed.T("newAsset.atlasLabel"), atlasControl)
					}
					var imageControl core.Node
					if len(ed.ProjectImageFiles()) > 0 {
						imageControl = ui.Select[string]{
							TestID:      "new-asset-tileset-image",
							Label:       ed.T("newAsset.imageLabel"),
							Placeholder: ed.T("newAsset.imagePlaceholder"),
							Searchable:  true,
							Style:       core.Style{Width: core.Pct(100)},
							OptionsFunc: func() []ui.Option[string] {
								_ = rev.Get()
								return imageOpts(ed.NewAssetDialog().TilesetImage)
							},
							Value: func() string {
								_ = rev.Get()
								return ed.NewAssetDialog().TilesetImage
							},
							OnChange: ed.SetNewAssetTilesetImage,
						}
					} else {
						imageControl = specInputField(cx, ed, ui.Input{
							TestID:      "new-asset-tileset-image",
							Label:       ed.T("newAsset.imageLabel"),
							Placeholder: ed.T("newAsset.imagePlaceholder"),
							Value: func() string {
								_ = rev.Get()
								return ed.NewAssetDialog().TilesetImage
							},
							OnChange: ed.SetNewAssetTilesetImage,
							OnSubmit: func(string) { confirm() },
						})
					}
					return core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							field(ed.T("newAsset.imageLabel"), imageControl),
							field(ed.T("newAsset.gridCountsLabel"), core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
										ui.NumberInput{
											TestID:      "new-asset-tileset-columns",
											Label:       ed.T("newAsset.columnsLabel"),
											LeadingText: ed.T("newAsset.columnsShort"),
											Step:        1,
											Min:         0,
											Format:      formatInt,
											Value: func() float64 {
												_ = rev.Get()
												return float64(ed.NewAssetDialog().Columns)
											},
											OnChange: func(v float64) {
												d := ed.NewAssetDialog()
												ed.SetNewAssetTilesetGrid(int(math.Round(v)), d.TileCount)
											},
										},
									}},
									core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
										ui.NumberInput{
											TestID:      "new-asset-tileset-count",
											Label:       ed.T("newAsset.tileCountLabel"),
											LeadingText: ed.T("newAsset.tileCountShort"),
											Step:        1,
											Min:         0,
											Format:      formatInt,
											Value: func() float64 {
												_ = rev.Get()
												return float64(ed.NewAssetDialog().TileCount)
											},
											OnChange: func(v float64) {
												d := ed.NewAssetDialog()
												ed.SetNewAssetTilesetGrid(d.Columns, int(math.Round(v)))
											},
										},
									}},
								},
							}),
						},
					}
				}),
				field(ed.T("tilemapSetup.tileSize"), core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
							ui.NumberInput{
								TestID:      "new-asset-tileset-tile-w",
								Label:       ed.T("tilemapSetup.tileWidth"),
								LeadingText: ed.T("tilemapSetup.axisW"),
								Step:        1,
								Min:         1,
								Format:      formatInt,
								Value: func() float64 {
									_ = rev.Get()
									return float64(ed.NewAssetDialog().TileWidth)
								},
								OnChange: func(v float64) {
									d := ed.NewAssetDialog()
									ed.SetNewAssetTilesetTileSize(int(math.Round(v)), d.TileHeight)
								},
							},
						}},
						core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
							ui.NumberInput{
								TestID:      "new-asset-tileset-tile-h",
								Label:       ed.T("tilemapSetup.tileHeight"),
								LeadingText: ed.T("tilemapSetup.axisH"),
								Step:        1,
								Min:         1,
								Format:      formatInt,
								Value: func() float64 {
									_ = rev.Get()
									return float64(ed.NewAssetDialog().TileHeight)
								},
								OnChange: func(v float64) {
									d := ed.NewAssetDialog()
									ed.SetNewAssetTilesetTileSize(d.TileWidth, int(math.Round(v)))
								},
							},
						}},
					},
				}),
			)
		}

		rows = append(rows, core.Show{
			When: func() bool {
				_ = rev.Get()
				return ed.NewAssetDialog().Error != ""
			},
			Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID: "new-asset-error",
					ContentFunc: func() string {
						_ = rev.Get()
						return ed.NewAssetDialog().Error
					},
					Style: core.Style{FontSize: 11.5, Color: pal.Problem().Fg},
				}
			},
		})

		return core.View{Style: core.Style{Gap: 10}, Children: rows}
	})

	return ui.Dialog{
		TestID: "new-asset-dialog",
		Open:   isOpen,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				ed.CloseNewAssetDialog()
			}
		},
		OnClose:   onClose,
		OnConfirm: confirm,
		TitleFunc: func() string {
			switch kindMemo.Get() {
			case NewAssetRig:
				return ed.T("newAsset.titleRig")
			case NewAssetGridMap:
				return ed.T("newAsset.titleGridMap")
			case NewAssetTileset:
				return ed.T("newAsset.titleTileset")
			default:
				return ""
			}
		},
		DescriptionFunc: func() string {
			switch kindMemo.Get() {
			case NewAssetRig:
				return ed.T("newAsset.descRig")
			case NewAssetGridMap:
				return ed.T("newAsset.descGridMap")
			case NewAssetTileset:
				return ed.T("newAsset.descTileset")
			default:
				return ""
			}
		},
		Children: []core.Node{body},
		Footer: []core.Node{
			ui.Button{
				TestID:  "new-asset-cancel",
				Text:    ed.T("dialog.cancel"),
				Variant: ui.ButtonSecondary,
				OnPress: ed.CloseNewAssetDialog,
			},
			ui.Button{
				TestID:  "new-asset-create",
				Text:    ed.T("dialog.create"),
				Variant: ui.ButtonPrimary,
				Disabled: func() bool {
					_ = rev.Get()
					return strings.TrimSpace(ed.NewAssetDialog().Path) == ""
				},
				OnPress: confirm,
			},
		},
	}
}
