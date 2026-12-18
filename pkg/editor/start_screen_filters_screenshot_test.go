package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestStartScreenFilterChipsScreenshots renders the Start Screen template filter chips
// (dimension, genre, orientation and input) and localized template cards in English and Chinese.
func TestStartScreenFilterChipsScreenshots(t *testing.T) {
	parentDir := t.TempDir()

	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ed.Close() }()

	if err := ed.SetLanguage(editor.LanguageEnglish); err != nil {
		t.Fatal(err)
	}
	ed.SetProjectTemplates([]editor.ProjectTemplate{
		{
			Name:             "starter",
			Title:            "Starter",
			LocalizedTitle:   map[string]string{"en": "Starter", "zh": "入门模板"},
			Summary:          "An animated sprite on a fixed-step loop and native HUD",
			LocalizedSummary: map[string]string{"en": "An animated sprite on a fixed-step loop and native HUD", "zh": "固定步长循环上的动画精灵与原生 HUD"},
			Dimension:        "2d",
			Genre:            "starter",
			Orientation:      "landscape",
			Inputs:           []string{"keyboard", "gamepad", "touch"},
			Default:          true,
		},
		{
			Name:             "puzzle2d",
			Title:            "Puzzle",
			LocalizedTitle:   map[string]string{"en": "Puzzle", "zh": "网格解谜"},
			Summary:          "Slide a spark to light every lamp in YAML levels",
			LocalizedSummary: map[string]string{"en": "Slide a spark to light every lamp in YAML levels", "zh": "滑动火花点亮每盏灯，关卡由 YAML 定义"},
			Dimension:        "2d",
			Genre:            "puzzle",
			Orientation:      "portrait",
			Inputs:           []string{"keyboard", "gamepad", "touch", "mouse"},
		},
		{
			Name:             "coop2d",
			Title:            "Co-op Room",
			LocalizedTitle:   map[string]string{"en": "Co-op Room", "zh": "协作房间"},
			Summary:          "Authoritative rules for a 1-4 player 2D co-op room",
			LocalizedSummary: map[string]string{"en": "Authoritative rules for a 1-4 player 2D co-op room", "zh": "1 至 4 人 2D 协作房间的权威规则"},
			Dimension:        "2d",
			Genre:            "co-op",
			Orientation:      "landscape",
			Inputs:           []string{"keyboard", "gamepad", "touch"},
		},
		{
			Name:             "racing3d",
			Title:            "Racing",
			LocalizedTitle:   map[string]string{"en": "Racing", "zh": "3D 赛车"},
			Summary:          "Two laps against racing-line rivals with raycast cars",
			LocalizedSummary: map[string]string{"en": "Two laps against racing-line rivals with raycast cars", "zh": "射线车辆与沿赛车线行驶的对手比拼两圈"},
			Dimension:        "3d",
			Genre:            "racing",
			Orientation:      "landscape",
			Inputs:           []string{"keyboard", "gamepad", "touch"},
		},
	})
	ed.SetStartProjectParentDir(parentDir)
	ed.SetStartProjectName("spark-slide")
	ed.SetStartScreenOpen(true)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 900), nsgotest.Environment(core.Environment{
		OS:    core.OSMacOS,
		Idiom: core.IdiomDesktop,
		Dark:  true,
	}))
	app.Settle()

	if !app.Exists("id:start-filter-genres") || !app.Exists("id:start-filter-orientations") || !app.Exists("id:start-filter-inputs") {
		t.Fatal("expected genre, orientation, and input filter chip rows on Start Screen")
	}
	app.Screenshot("start-screen-filter-chips-all-dark")

	// Apply portrait + mouse filters so only puzzle2d remains visible.
	app.Press("id:start-filter-orientation-portrait")
	app.Press("id:start-filter-input-mouse")
	app.Settle()
	if !app.Exists("id:start-template-puzzle2d") || app.Exists("id:start-template-racing3d") {
		t.Fatal("expected portrait + mouse filter chips to isolate puzzle2d")
	}
	app.Screenshot("start-screen-filter-chips-active-dark")

	// Switch to Simplified Chinese with all templates shown to verify localized chip and card text.
	app.Post(func() {
		ed.ResetStartTemplateFilters()
		if err := ed.SetLanguage(editor.LanguageChinese); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	app.Screenshot("start-screen-filter-chips-zh-dark")
}
