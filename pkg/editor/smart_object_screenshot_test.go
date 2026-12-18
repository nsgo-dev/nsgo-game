package editor_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestSmartObjectSlotsScreenshots(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		Name:            "Hollowbrook",
		VirtualWidth:    640,
		VirtualHeight:   360,
		BackgroundColor: "#15181D",
		Camera: &sceneformat.CameraDoc{
			X: 320,
			Y: 180,
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "Town",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:   "pond_bench",
						Name: "Pond Bench",
						X:    280,
						Y:    180,
					},
					{
						ID:   "anvil_station",
						Name: "Forge Anvil",
						X:    420,
						Y:    180,
					},
				},
			},
		},
	}

	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	_ = ed.SetAppearance(editor.AppearanceDark)
	_ = ed.SetLanguage(editor.LanguageEnglish)
	ed.SelectObject("pond_bench")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	// Before screenshot: plain objects without smart_object slots.
	app.Screenshot("smart-object-slots-before")

	// Attach smart_object slots to both objects on the UI thread.
	var slotErr error
	app.Post(func() {
		if err := ed.AddSmartSlot("pond_bench", sceneformat.SmartSlotDoc{
			ID:       "left",
			Offset:   [2]float64{-36, 14},
			Facing:   math.Pi / 2,
			Tags:     []string{"activity.rest.sit"},
			Behavior: "sit",
		}); err != nil {
			slotErr = err
			return
		}
		if err := ed.AddSmartSlot("pond_bench", sceneformat.SmartSlotDoc{
			ID:       "right",
			Offset:   [2]float64{36, 14},
			Facing:   math.Pi / 2,
			Tags:     []string{"activity.rest.sit"},
			Behavior: "sit",
		}); err != nil {
			slotErr = err
			return
		}
		if err := ed.AddSmartSlot("anvil_station", sceneformat.SmartSlotDoc{
			ID:       "smith",
			Offset:   [2]float64{0, 26},
			Facing:   -math.Pi / 2,
			Tags:     []string{"activity.work.craft"},
			Behavior: "craft",
		}); err != nil {
			slotErr = err
			return
		}
	})
	app.Settle()
	if slotErr != nil {
		t.Fatalf("AddSmartSlot: %v", slotErr)
	}

	// After screenshot: smart_object slots drawn with markers, facing arrows, labels, and inspector.
	app.Screenshot("smart-object-slots-after")
}
