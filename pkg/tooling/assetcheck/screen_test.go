package assetcheck_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/screenbind"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckScreenReportsOverflowTouchMissingKeyAndContrast(t *testing.T) {
	hudScreen := `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: floor_label
    type: label
    anchor: top_center
    sizeMode: fit_text
    height: 18
    textKey: hud.floor
    textColor: '#8a7d62'
    background: '#1c2230'
  - id: hint
    type: label
    anchor: bottom_center
    offset:
      "y": 70
    width: 160
    height: 22
    padding:
      left: 6
      right: 6
    textKey: hud.hint.lever
    textColor: '#ffffff'
    background: rgba(16,18,22,0.78)
  - id: only_en
    type: label
    anchor: top_left
    sizeMode: fit_text
    height: 16
    textKey: hud.only_en
  - id: attack
    type: touch_button
    anchor: bottom_right
    offset:
      x: 92
      "y": 20
    width: 36
    height: 36
    touchHitSize: 36
    deviceClasses:
      - phone
      - tablet
  - id: hearts
    type: sprite_row
    anchor: top_left
    width: 52
    height: 14
    sprite: art/missing_heart.png
    spriteCount: 3
  - id: boss_bar
    type: image_progress
    anchor: top_center
    width: 300
    height: 24
    under: art/ui/bar_back.png
    progress: art/missing_fill.png
    fill: clockwise
    startAngle: -90
`
	enTable := `version: 1
locale: en
strings:
  hud.floor: Floor 1
  hud.hint.lever: Jump at levers to pull
  hud.only_en: English only
`
	zhTable := `version: 1
locale: zh
strings:
  hud.floor: 第一层 · 地窖
  hud.hint.lever: 靠近拉杆时按下跳跃键即可拉动
`
	fsys := fstest.MapFS{
		"game.yaml":               {Data: []byte("version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"screens/hud.screen.yaml": {Data: []byte(hudScreen)},
		"locales/en.yaml":         {Data: []byte(enTable)},
		"locales/zh.yaml":         {Data: []byte(zhTable)},
		"art/ui/bar_back.png":     {Data: pngBytes(t, 16, 16)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if report.Screens != 1 {
		t.Fatalf("Screens = %d, want 1", report.Screens)
	}

	var lines []string
	for _, p := range report.Problems {
		lines = append(lines, p.String())
	}
	joined := strings.Join(lines, "\n")

	wants := []struct {
		desc string
		sub  string
	}{
		{"chinese overflow with file, line, node and locale", `screens/hud.screen.yaml:20: node "hint" (locale "zh"): text for key "hud.hint.lever" overflows 160 pt box`},
		{"touch area under 44 pt with file, line and node", `screens/hud.screen.yaml:42: node "attack": touch area is 36 pt (minimum 44 pt`},
		{"missing key in zh with file, line and node", `screens/hud.screen.yaml:33: node "only_en" (locale "zh"): textKey "hud.only_en" is missing from locale "zh"`},
		{"low contrast with file, line and node", `screens/hud.screen.yaml:13: node "floor_label": text contrast`},
		{"missing sprite file", `screens/hud.screen.yaml:51: sprite "art/missing_heart.png": not found`},
		{"missing image_progress progress layer", `screens/hud.screen.yaml:59: progress "art/missing_fill.png": not found`},
	}
	for _, w := range wants {
		if !strings.Contains(joined, w.sub) {
			t.Errorf("missing %s (%q) in problems:\n%s", w.desc, w.sub, joined)
		}
	}
}

func TestCheckScreenPassesWhenClean(t *testing.T) {
	hudScreen := `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: hearts
    type: sprite_row
    anchor: top_left
    offset:
      x: 12
      "y": 12
    width: 52
    height: 14
    sprite: art/heart.png
    spriteCount: 3
  - id: hint
    type: label
    anchor: bottom_center
    offset:
      "y": 70
    sizeMode: fit_text
    height: 22
    padding:
      left: 6
      right: 6
    textKey: hud.hint.lever
    textColor: '#ffffff'
    background: '#101216'
  - id: jump
    type: touch_button
    anchor: bottom_right
    offset:
      x: 24
      "y": 28
    width: 52
    height: 52
    touchHitSize: 64
    deviceClasses:
      - phone
      - tablet
`
	fsys := fstest.MapFS{
		"screens/hud.screen.yaml": {Data: []byte(hudScreen)},
		"art/heart.png":           {Data: pngBytes(t, 16, 16)},
		"locales/en.yaml":         {Data: []byte("version: 1\nlocale: en\nstrings:\n  hud.hint.lever: Jump at levers to pull\n")},
		"locales/zh.yaml":         {Data: []byte("version: 1\nlocale: zh\nstrings:\n  hud.hint.lever: 靠近拉杆时按下跳跃键即可拉动\n")},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !report.OK() {
		t.Fatalf("expected no problems, got:\n%v", report.Problems)
	}
	if !strings.Contains(report.Summary(), "1 screen") {
		t.Fatalf("Summary = %q, want 1 screen", report.Summary())
	}
}

func TestCheckReportsUnusedPluralFormsInLocaleTables(t *testing.T) {
	enTable := `version: 1
locale: en
plurals:
  coins:
    zero: No coins
    one: '{count} coin'
    few: '{count} coins (dead)'
    other: '{count} coins'
`
	csTable := `version: 1
locale: cs
plurals:
  coins:
    one: '{count} mince'
    few: '{count} mince'
    many: '{count} mince (decimal only)'
    other: '{count} mincí'
`
	ruTable := `version: 1
locale: ru
plurals:
  coins:
    one: '{count} монета'
    few: '{count} монеты'
    many: '{count} монет'
    other: '{count} монет'
`
	fsys := fstest.MapFS{
		"locales/en.yaml": {Data: []byte(enTable)},
		"locales/cs.yaml": {Data: []byte(csTable)},
		"locales/ru.yaml": {Data: []byte(ruTable)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(report.Problems) != 2 {
		t.Fatalf("got %d problems, want 2:\n%v", len(report.Problems), report.Problems)
	}
	got := report.Problems[0].String() + "\n" + report.Problems[1].String()
	for _, sub := range []string{
		`locales/cs.yaml:7: plural "coins" (locale "cs"): CLDR category "many" is never selected for integer counts`,
		`locales/en.yaml:7: plural "coins" (locale "en"): CLDR category "few" is never selected for integer counts`,
	} {
		if !strings.Contains(got, sub) {
			t.Errorf("missing expected problem %q in:\n%s", sub, got)
		}
	}
}

func TestCheckScreenValidatesPromptActionsAgainstOwningProject(t *testing.T) {
	const hud = `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hint
    type: prompt
    action: leap
  - id: shortcuts
    type: action_bar
    actions:
      - jump
      - pause
`
	fsys := fstest.MapFS{
		"game.yaml":               {Data: []byte(gameHead + "input:\n  actions:\n    - name: leap\n    - name: pause\n")},
		"demo/game.yaml":          {Data: []byte(gameHead + "input:\n  actions:\n    - name: jump\n")},
		"demo/ui/hud.screen.yaml": {Data: []byte(hud)},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, problem := range report.Problems {
		got = append(got, problem.String())
	}
	want := []string{
		`demo/ui/hud.screen.yaml:7: node "hint": input action "leap" is not declared in game.yaml input.actions`,
		`demo/ui/hud.screen.yaml:12: node "shortcuts": input action "pause" is not declared in game.yaml input.actions`,
	}
	for _, issue := range want {
		if !slices.Contains(got, issue) {
			t.Errorf("missing %q in %v", issue, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("problems = %v, want %d", got, len(want))
	}
}
func TestCheckScreenContrastUsesOutlineColor(t *testing.T) {
	const screenYAML = `version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: good_outlined
    type: label
    anchor: top_left
    offset:
      x: 12
      y: 40
    width: 140
    height: 24
    textKey: hud.score
    textColor: "#ffffff"
    background: "#eef4ff"
    outline: 2
    outlineColor: "#000000"
  - id: bad_outlined
    type: label
    anchor: bottom_left
    offset:
      x: 12
      y: 12
    width: 140
    height: 24
    textKey: hud.score
    textColor: "#222222"
    background: "#ffffff"
    outline: 2
    outlineColor: "#000000"
`
	fsys := fstest.MapFS{
		"locales/en.yaml":    {Data: []byte("version: 1\nlocale: en\nstrings:\n  hud.score: Score\n")},
		"ui/hud.screen.yaml": {Data: []byte(screenYAML)},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 1 {
		t.Fatalf("problems = %v, want 1 (only bad_outlined)", report.Problems)
	}
	if !strings.Contains(report.Problems[0].Message, `node "bad_outlined"`) || !strings.Contains(report.Problems[0].Message, "outline") {
		t.Fatalf("unexpected problem: %v", report.Problems[0])
	}
}

func TestCheckScreenImageNineSliceInsets(t *testing.T) {
	imgBytes := pngBytes(t, 64, 32)
	atlasJSON := []byte(`{
		"frames": {
			"panel.png": {"frame": {"x": 0, "y": 0, "w": 32, "h": 24}, "sourceSize": {"w": 32, "h": 24}},
			"icon.png": {"frame": {"x": 32, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
		},
		"meta": {
			"image": "ui.png",
			"size": {"w": 64, "h": 32},
			"scale": "1",
			"slices": [
				{
					"name": "panel.png",
					"keys": [{"frame": 0, "bounds": {"x": 0, "y": 0, "w": 32, "h": 24}, "center": {"x": 10, "y": 6, "w": 12, "h": 12}}]
				}
			]
		}
	}`)

	// Valid screen: panel.png has atlas meta.slices, raw_panel.png has nineSlice sidecar, icon.png uses simple/tile.
	validScreen := []byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: atlas_panel
    type: image
    sprite: art/ui/ui.atlas.json
    spriteFrame: panel.png
    scale: nine_slice
    width: 320
    height: 200
  - id: raw_panel
    type: image
    sprite: art/ui/raw_panel.png
    scale: nine_slice
    width: 200
    height: 120
  - id: icon_simple
    type: image
    sprite: art/ui/ui.atlas.json
    spriteFrame: icon.png
    scale: simple
    width: 32
    height: 32
  - id: icon_tile
    type: image
    sprite: art/ui/ui.atlas.json
    spriteFrame: icon.png
    scale: tile
    width: 64
    height: 64
`)
	fsys := fstest.MapFS{
		"game.yaml":                        {Data: []byte(gameHead)},
		"art/ui/ui.png":                    {Data: imgBytes},
		"art/ui/ui.atlas.json":             {Data: atlasJSON},
		"art/ui/raw_panel.png":             {Data: imgBytes},
		"art/ui/raw_panel.png.import.yaml": {Data: []byte("version: 1\nimage:\n  nineSlice: {left: 8, top: 6, right: 8, bottom: 6}\n")},
		"screens/ok.screen.yaml":           {Data: validScreen},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check(valid): %v", err)
	}
	if !report.OK() {
		t.Fatalf("expected no problems for valid nine_slice screen, got:\n%v", report.Problems)
	}

	// Missing insets on an atlas frame, missing spriteFrame on an atlas, and missing sidecar on a PNG
	// are all reported with file, line, and node ID.
	badScreen := []byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: bad_atlas_frame
    type: image
    sprite: art/ui/ui.atlas.json
    spriteFrame: icon.png
    scale: nine_slice
    width: 120
    height: 80
  - id: bad_atlas_no_frame
    type: image
    sprite: art/ui/ui.atlas.json
    scale: nine_slice
    width: 120
    height: 80
  - id: bad_png
    type: image
    sprite: art/ui/plain.png
    scale: nine_slice
    width: 120
    height: 80
`)
	badFS := fstest.MapFS{
		"game.yaml":               {Data: []byte(gameHead)},
		"art/ui/ui.png":           {Data: imgBytes},
		"art/ui/ui.atlas.json":    {Data: atlasJSON},
		"art/ui/plain.png":        {Data: imgBytes},
		"screens/bad.screen.yaml": {Data: badScreen},
	}
	badReport, err := assetcheck.Check(badFS)
	if err != nil {
		t.Fatalf("Check(bad): %v", err)
	}
	var got []string
	for _, pr := range badReport.Problems {
		got = append(got, pr.String())
	}
	want := []string{
		`screens/bad.screen.yaml:9: node "bad_atlas_frame": scale "nine_slice" requires nine-slice insets, but frame "icon.png" in atlas "art/ui/ui.atlas.json" has none`,
		`screens/bad.screen.yaml:15: node "bad_atlas_no_frame": scale "nine_slice" on atlas "art/ui/ui.atlas.json" requires spriteFrame with nine-slice insets`,
		`screens/bad.screen.yaml:21: node "bad_png": scale "nine_slice" requires nine-slice insets, but "art/ui/plain.png" has no art/ui/plain.png.import.yaml sidecar`,
	}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("missing problem %q in:\n%s", w, strings.Join(got, "\n"))
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d problems, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
}

func TestCheckReportsPlaceholderStyleMismatchesAcrossLocales(t *testing.T) {
	enTable := `version: 1
locale: en
strings:
  hud.gold: 'Gold: {gold, number}'
  hud.crit: 'Crit {chance, percent, 0}'
plurals:
  coins:
    one: '{count, number} coin'
    other: '{count, number} coins'
`
	deTable := `version: 1
locale: de
strings:
  hud.gold: 'Gold: {gold, percent}'
  hud.crit: 'Krit {chance, percent, 1}'
plurals:
  coins:
    one: '{count} Münze'
    other: '{count, number} Münzen'
`
	arTable := `version: 1
locale: ar
strings:
  hud.gold: 'الذهب: {gold, number, latin}'
`
	fsys := fstest.MapFS{
		"locales/en.yaml": {Data: []byte(enTable)},
		"locales/de.yaml": {Data: []byte(deTable)},
		"locales/ar.yaml": {Data: []byte(arTable)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(report.Problems) != 2 {
		t.Fatalf("got %d problems, want 2:\n%v", len(report.Problems), report.Problems)
	}
	got := report.Problems[0].String() + "\n" + report.Problems[1].String()
	for _, sub := range []string{
		`locales/de.yaml:4: string "hud.gold" (locale "de"): placeholder "gold" uses style "percent", want "number" (from locale "en")`,
		`locales/de.yaml:8: plural "coins" form "one" (locale "de"): placeholder "count" uses style "plain", want "number" (from locale "en")`,
	} {
		if !strings.Contains(got, sub) {
			t.Errorf("missing expected problem %q in:\n%s", sub, got)
		}
	}
}

func TestCheckReportsMessagePlaceholderSelectAndRefMismatches(t *testing.T) {
	enTable := `version: 1
locale: en
strings:
  item.sword: Iron Sword
  loot: '{player} found {coins, plural, =0 {no coins} one {# coin} other {# coins}} and {gems, plural, one {# gem} other {# gems}}'
  team: '{g, select, female {{name} joined her team} male {{name} joined his team} other {{name} joined their team}}'
  req: 'Requires {@item.sword}'
`
	jaTable := `version: 1
locale: ja
strings:
  item.sword: 鉄の剣
  loot: '{player}はコイン{coins}枚と宝石{gems}個を見つけた'
  team: '{g, select, female {{name}が参加} male {{name}が参加} other {{name}が参加}}'
  req: '必要: {@item.sword}'
`
	frTable := `version: 1
locale: fr
strings:
  loot: '{player} a trouvé {coins, plural, one {# pièce} other {# pièces}} et {bonus}'
  team: '{g, select, female {{name} a rejoint} neuter {{name} a rejoint} other {{name} a rejoint}}'
  req: 'Nécessite {@item.unknown}'
`
	fsys := fstest.MapFS{
		"locales/en.yaml": {Data: []byte(enTable)},
		"locales/ja.yaml": {Data: []byte(jaTable)},
		"locales/fr.yaml": {Data: []byte(frTable)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	var lines []string
	for _, p := range report.Problems {
		lines = append(lines, p.String())
	}
	joined := strings.Join(lines, "\n")

	wants := []string{
		`locales/fr.yaml:4: string "loot" (locale "fr"): extra placeholder "bonus" (not in locale "en")`,
		`locales/fr.yaml:4: string "loot" (locale "fr"): missing placeholder "gems" (present in locale "en")`,
		`locales/fr.yaml:5: string "team" (locale "fr"): select "g" has extra key "neuter" (not in locale "en")`,
		`locales/fr.yaml:5: string "team" (locale "fr"): select "g" is missing key "male" (present in locale "en")`,
		`locales/fr.yaml:6: string "req" (locale "fr"): references unknown key "item.unknown"`,
	}
	if len(report.Problems) != len(wants) {
		t.Fatalf("got %d problems, want %d:\n%s", len(report.Problems), len(wants), joined)
	}
	for _, w := range wants {
		if !strings.Contains(joined, w) {
			t.Errorf("missing expected problem %q in:\n%s", w, joined)
		}
	}

	// Cross-file {@key} reference cycle in the same locale is also caught.
	cycleFS := fstest.MapFS{
		"locales/en_a.yaml": {Data: []byte("version: 1\nlocale: en\nstrings:\n  a: '{@b}'\n")},
		"locales/en_b.yaml": {Data: []byte("version: 1\nlocale: en\nstrings:\n  b: '{@a}'\n")},
	}
	cycleRep, err := assetcheck.Check(cycleFS)
	if err != nil {
		t.Fatalf("Check(cycle): %v", err)
	}
	if len(cycleRep.Problems) != 1 || !strings.Contains(cycleRep.Problems[0].Message, "cyclic message reference a -> b -> a") {
		t.Fatalf("cycle problems = %v, want 1 cyclic reference problem", cycleRep.Problems)
	}
}

func TestCheckScreenAnimations(t *testing.T) {
	validScreen := []byte(`version: 1
name: reward
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
nodes:
  - id: title
    type: label
    anchor: top_center
    width: 200
    height: 36
    textKey: reward.title
`)
	validClip := []byte(`type: animation
version: 1
name: reward_in
length: 0.5
tracks:
  - target: title
    property: alpha
    keys:
      - time: 0
        value: 0
        interp: back_out
      - time: 0.5
        value: 1
  - target: title
    property: scaleX
    keys:
      - time: 0
        value: 0.5
        interp: expo_out
      - time: 0.5
        value: 1
`)
	okFS := fstest.MapFS{
		"game.yaml":                      {Data: []byte(gameHead)},
		"screens/reward.screen.yaml":     {Data: validScreen},
		"anims/reward_in.animation.yaml": {Data: validClip},
	}
	report, err := assetcheck.Check(okFS)
	if err != nil {
		t.Fatalf("Check(valid): %v", err)
	}
	if !report.OK() {
		t.Fatalf("expected valid screen animation to pass, got:\n%v", report.Problems)
	}

	// Bad target, bad property, empty target, and out-of-range alpha are reported with exact file and line.
	badClip := []byte(`type: animation
version: 1
name: broken
length: 0.5
tracks:
  - target: ghost_node
    property: alpha
    keys:
      - time: 0
        value: 0
  - target: title
    property: flipX
    keys:
      - time: 0
        value: 1
  - property: x
    keys:
      - time: 0
        value: 10
  - target: title
    property: alpha
    keys:
      - time: 0
        value: 2
`)
	badFS := fstest.MapFS{
		"game.yaml":                      {Data: []byte(gameHead)},
		"screens/reward.screen.yaml":     {Data: validScreen},
		"anims/reward_in.animation.yaml": {Data: badClip},
	}
	badReport, err := assetcheck.Check(badFS)
	if err != nil {
		t.Fatalf("Check(bad): %v", err)
	}
	var got []string
	for _, pr := range badReport.Problems {
		got = append(got, pr.String())
	}
	wantSubstrings := []struct {
		file string
		line int
		sub  string
	}{
		{"anims/reward_in.animation.yaml", 6, `targets unknown screen node "ghost_node"`},
		{"anims/reward_in.animation.yaml", 12, `property "flipX"`},
		{"anims/reward_in.animation.yaml", 16, `must name a target screen node id`},
		{"anims/reward_in.animation.yaml", 24, `above the maximum 1`},
	}
	if len(badReport.Problems) != len(wantSubstrings) {
		t.Fatalf("got %d problems, want %d:\n%s", len(badReport.Problems), len(wantSubstrings), strings.Join(got, "\n"))
	}
	for _, w := range wantSubstrings {
		matched := false
		for _, pr := range badReport.Problems {
			if pr.File == w.file && pr.Line == w.line && strings.Contains(pr.Message, w.sub) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("missing problem %s:%d containing %q in:\n%s", w.file, w.line, w.sub, strings.Join(got, "\n"))
		}
	}
}

func TestCheckScreenFragmentsCyclesMissingAndOverrides(t *testing.T) {
	const gameHead = "version: 2\nname: FragCheck\nid: dev.nsgo.fragcheck\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"
	const bigBtn = `version: 1
designWidth: 200
designHeight: 48
nodes:
  - id: frame
    type: button
    anchor: fill
    width: 180
    height: 44
    background: '#22304a'
  - id: label
    type: label
    anchor: center
    height: 20
    textKey: ui.ok
    textColor: '#ffffff'
`
	const validMenu = `version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: play
    screen: screens/parts/big_button.screen.yaml
    anchor: bottom_center
    offset:
      "y": 24
    overrides:
      label:
        textKey: menu.play
      frame:
        width: 220
`
	enTable := "version: 1\nlocale: en\nstrings:\n  ui.ok: OK\n  menu.play: Play\n"

	// Clean project passes.
	cleanFS := fstest.MapFS{
		"game.yaml":                            {Data: []byte(gameHead)},
		"screens/parts/big_button.screen.yaml": {Data: []byte(bigBtn)},
		"screens/menu.screen.yaml":             {Data: []byte(validMenu)},
		"locales/en.yaml":                      {Data: []byte(enTable)},
	}
	cleanRep, err := assetcheck.Check(cleanFS)
	if err != nil {
		t.Fatalf("Check(clean): %v", err)
	}
	if !cleanRep.OK() {
		t.Fatalf("expected clean report, got:\n%v", cleanRep.Problems)
	}

	// Cycle is refused with file and line.
	cycleFS := fstest.MapFS{
		"game.yaml":             {Data: []byte(gameHead)},
		"screens/a.screen.yaml": {Data: []byte("version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: b\n    screen: screens/b.screen.yaml\n")},
		"screens/b.screen.yaml": {Data: []byte("version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    screen: screens/a.screen.yaml\n")},
	}
	cycleRep, err := assetcheck.Check(cycleFS)
	if err != nil {
		t.Fatalf("Check(cycle): %v", err)
	}
	var foundCycle bool
	for _, pr := range cycleRep.Problems {
		if pr.File == "screens/a.screen.yaml" && pr.Line == 6 && strings.Contains(pr.Message, "screen cycle") {
			foundCycle = true
		}
	}
	if !foundCycle {
		t.Fatalf("expected cycle problem at screens/a.screen.yaml:6, got:\n%v", cycleRep.Problems)
	}

	// Missing fragment file is refused with file and line.
	missingFS := fstest.MapFS{
		"game.yaml":                {Data: []byte(gameHead)},
		"screens/menu.screen.yaml": {Data: []byte("version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/gone.screen.yaml\n")},
	}
	missingRep, err := assetcheck.Check(missingFS)
	if err != nil {
		t.Fatalf("Check(missing): %v", err)
	}
	if len(missingRep.Problems) != 1 || missingRep.Problems[0].File != "screens/menu.screen.yaml" || missingRep.Problems[0].Line != 6 || !strings.Contains(missingRep.Problems[0].Message, "not found") {
		t.Fatalf("expected single missing file problem at line 6, got:\n%v", missingRep.Problems)
	}

	// Unknown override ID is refused with file and line.
	unknownOvYAML := `version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: play
    screen: screens/parts/big_button.screen.yaml
    overrides:
      ghost:
        textKey: menu.play
`
	unknownOvFS := fstest.MapFS{
		"game.yaml":                            {Data: []byte(gameHead)},
		"screens/parts/big_button.screen.yaml": {Data: []byte(bigBtn)},
		"screens/menu.screen.yaml":             {Data: []byte(unknownOvYAML)},
		"locales/en.yaml":                      {Data: []byte(enTable)},
	}
	unknownOvRep, err := assetcheck.Check(unknownOvFS)
	if err != nil {
		t.Fatalf("Check(unknown override): %v", err)
	}
	var foundUnknownOv bool
	for _, pr := range unknownOvRep.Problems {
		if pr.File == "screens/menu.screen.yaml" && pr.Line == 8 && strings.Contains(pr.Message, `overrides unknown node "ghost"`) {
			foundUnknownOv = true
		}
	}
	if !foundUnknownOv {
		t.Fatalf("expected unknown override problem at screens/menu.screen.yaml:8, got:\n%v", unknownOvRep.Problems)
	}

	// Overridden missing textKey is reported at the override textKey line.
	missingKeyYAML := `version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: play
    screen: screens/parts/big_button.screen.yaml
    overrides:
      label:
        textKey: menu.missing_key
`
	missingKeyFS := fstest.MapFS{
		"game.yaml":                            {Data: []byte(gameHead)},
		"screens/parts/big_button.screen.yaml": {Data: []byte(bigBtn)},
		"screens/menu.screen.yaml":             {Data: []byte(missingKeyYAML)},
		"locales/en.yaml":                      {Data: []byte(enTable)},
	}
	missingKeyRep, err := assetcheck.Check(missingKeyFS)
	if err != nil {
		t.Fatalf("Check(missing override key): %v", err)
	}
	var foundMissingKey bool
	for _, pr := range missingKeyRep.Problems {
		if pr.File == "screens/menu.screen.yaml" && pr.Line == 9 && strings.Contains(pr.Message, `menu.missing_key`) {
			foundMissingKey = true
		}
	}
	if !foundMissingKey {
		t.Fatalf("expected missing textKey problem at screens/menu.screen.yaml:9, got:\n%v", missingKeyRep.Problems)
	}
}

func TestCheckScreenReportsOutsideSafeAreaOnPortraitAndRespectsLandscapeOrientation(t *testing.T) {
	wideMenu := `version: 1
name: pause
designWidth: 640
designHeight: 360
nodes:
  - id: panel
    type: vbox
    anchor: center
    width: 506
    height: 200
    background: '#171a21'
`
	rep, err := assetcheck.Check(fstest.MapFS{
		"screens/pause.screen.yaml": {Data: []byte(wideMenu)},
	})
	if err != nil {
		t.Fatalf("Check(wideMenu): %v", err)
	}
	var lines []string
	for _, pr := range rep.Problems {
		lines = append(lines, pr.String())
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		`screens/pause.screen.yaml:9: node "panel" (Phone 9:19.5 (portrait)): extends outside safe area`,
		`screens/pause.screen.yaml:9: node "panel" (Phone 9:19.5 (mobile browser)): extends outside safe area`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in problems:\n%s", want, joined)
		}
	}

	landscapeMenu := strings.Replace(wideMenu, "designHeight: 360\n", "designHeight: 360\norientation: landscape\n", 1)
	landscapeRep, err := assetcheck.Check(fstest.MapFS{
		"screens/pause.screen.yaml": {Data: []byte(landscapeMenu)},
	})
	if err != nil {
		t.Fatalf("Check(landscapeMenu): %v", err)
	}
	if !landscapeRep.OK() {
		t.Fatalf("expected landscape-only screen to pass assetcheck, got:\n%v", landscapeRep.Problems)
	}
}

func TestCheckGeneratedScreenBindings(t *testing.T) {
	gameYAML := "version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"
	screenV1 := `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: pause_button
    type: button
    anchor: top_right
    offset:
      x: 12
      "y": 40
    width: 44
    height: 44
    textKey: hud.pause
    touchHitSize: 44
    textColor: '#ffffff'
    background: '#161b26'
`
	screenV2 := strings.ReplaceAll(screenV1, "id: pause_button", "id: menu_button")
	enYAML := "version: 1\nlocale: en\nstrings:\n  hud.pause: P\n"

	doc, err := gameui.ParseScreen([]byte(screenV1))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	genBytes, err := screenbind.Generate(doc, screenbind.Options{
		Package: "main",
		Source:  "screens/hud.screen.yaml",
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	t.Run("fresh generated bindings pass", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml":               {Data: []byte(gameYAML)},
			"main.go":                 {Data: []byte("package main\nfunc main() {}\n")},
			"hud_screen_gen.go":       {Data: genBytes},
			"screens/hud.screen.yaml": {Data: []byte(screenV1)},
			"locales/en.yaml":         {Data: []byte(enYAML)},
		}
		report, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !report.OK() {
			t.Fatalf("expected clean report, got: %v", report.Problems)
		}
	})

	t.Run("stale against edited screen reports screen path", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml":               {Data: []byte(gameYAML)},
			"hud_screen_gen.go":       {Data: genBytes},
			"screens/hud.screen.yaml": {Data: []byte(screenV2)},
			"locales/en.yaml":         {Data: []byte(enYAML)},
		}
		report, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(report.Problems) != 1 {
			t.Fatalf("got %d problems, want 1: %v", len(report.Problems), report.Problems)
		}
		p := report.Problems[0]
		if p.File != "hud_screen_gen.go" || !strings.Contains(p.Message, "screens/hud.screen.yaml") || !strings.Contains(p.Message, "stale") {
			t.Fatalf("unexpected problem: %+v", p)
		}
	})

	t.Run("hand-edited generated file reports stale", func(t *testing.T) {
		edited := append([]byte(nil), genBytes...)
		edited = append(edited, []byte("\n// hand edit\n")...)
		fsys := fstest.MapFS{
			"game.yaml":               {Data: []byte(gameYAML)},
			"hud_screen_gen.go":       {Data: edited},
			"screens/hud.screen.yaml": {Data: []byte(screenV1)},
			"locales/en.yaml":         {Data: []byte(enYAML)},
		}
		report, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(report.Problems) != 1 || !strings.Contains(report.Problems[0].Message, "screens/hud.screen.yaml") {
			t.Fatalf("problems = %v, want 1 stale problem naming screens/hud.screen.yaml", report.Problems)
		}
	})

	t.Run("missing screen file reports screen path", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml":         {Data: []byte(gameYAML)},
			"hud_screen_gen.go": {Data: genBytes},
		}
		report, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(report.Problems) != 1 || !strings.Contains(report.Problems[0].Message, "screens/hud.screen.yaml") || !strings.Contains(report.Problems[0].Message, "missing") {
			t.Fatalf("problems = %v, want 1 missing screen problem", report.Problems)
		}
	})

	t.Run("invalid source extension and subpackage regen hint", func(t *testing.T) {
		badHeader := []byte(screenbind.Header + "\n" + screenbind.SourcePrefix + "game.yaml\n\npackage main\n")
		fsys := fstest.MapFS{
			"game.yaml":         {Data: []byte(gameYAML)},
			"bad_screen_gen.go": {Data: badHeader},
		}
		report, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(report.Problems) != 1 || report.Problems[0].Line != 2 || !strings.Contains(report.Problems[0].Message, "invalid screen path") {
			t.Fatalf("problems = %v, want 1 invalid screen path problem on line 2", report.Problems)
		}

		subGen, err := screenbind.Generate(doc, screenbind.Options{
			Package: "ui",
			Source:  "screens/hud.screen.yaml",
		})
		if err != nil {
			t.Fatalf("Generate subpackage: %v", err)
		}
		staleSubFS := fstest.MapFS{
			"game.yaml":               {Data: []byte(gameYAML)},
			"ui/hud_screen_gen.go":    {Data: subGen},
			"screens/hud.screen.yaml": {Data: []byte(screenV2)},
			"locales/en.yaml":         {Data: []byte(enYAML)},
		}
		subRep, err := assetcheck.Check(staleSubFS)
		if err != nil {
			t.Fatalf("Check subpackage: %v", err)
		}
		if len(subRep.Problems) != 1 || !strings.Contains(subRep.Problems[0].Message, "go tool game generate -in ui screen screens/hud.screen.yaml") {
			t.Fatalf("subpackage problems = %v, want -in ui regen hint", subRep.Problems)
		}
	})

	t.Run("oversized generated header file is capped safely", func(t *testing.T) {
		huge := make([]byte, 5<<20)
		prefix := screenbind.Header + "\n" + screenbind.SourcePrefix + "screens/hud.screen.yaml\n\npackage main\n//"
		copy(huge, prefix)
		for i := len(prefix); i < len(huge); i++ {
			huge[i] = 'a'
		}
		unrelated := make([]byte, 5<<20)
		copy(unrelated, "package main\n//")
		fsys := fstest.MapFS{
			"game.yaml":          {Data: []byte(gameYAML)},
			"huge_screen_gen.go": {Data: huge},
			"unrelated_big.go":   {Data: unrelated},
		}
		report, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(report.Problems) != 1 || report.Problems[0].File != "huge_screen_gen.go" || !strings.Contains(report.Problems[0].Message, "exceed") {
			t.Fatalf("problems = %v, want 1 size cap problem on huge_screen_gen.go only", report.Problems)
		}
	})
}
func TestCheckScreenCustomNodes(t *testing.T) {
	screenYAML := `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: radar
    type: custom
    kind: minimap
    anchor: top_right
    offset:
      x: 16
      "y": 40
    width: 64
    height: 64
    focusOrder: 1
`
	missingKindYAML := `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: radar
    type: custom
    width: 64
    height: 64
`

	fsys := fstest.MapFS{
		"game.yaml":               {Data: []byte("version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"screens/hud.screen.yaml": {Data: []byte(screenYAML)},
	}

	// Registered custom kind passes CheckWith.
	repOK, err := assetcheck.CheckWith(fsys, assetcheck.Options{
		Custom: map[string]func(gameui.ScreenNodeDoc) gameui.CustomWidget{
			"minimap": func(gameui.ScreenNodeDoc) gameui.CustomWidget { return nil },
		},
	})
	if err != nil {
		t.Fatalf("CheckWith(ok): %v", err)
	}
	if !repOK.OK() {
		t.Fatalf("expected clean report for registered custom kind, got: %v", repOK.Problems)
	}

	// Unregistered custom kind is reported with file, line, node, and kind when Custom registry is supplied.
	repUnknown, err := assetcheck.CheckWith(fsys, assetcheck.Options{
		Custom: map[string]func(gameui.ScreenNodeDoc) gameui.CustomWidget{},
	})
	if err != nil {
		t.Fatalf("CheckWith(unknown): %v", err)
	}
	if len(repUnknown.Problems) != 1 {
		t.Fatalf("got %d problems, want 1: %v", len(repUnknown.Problems), repUnknown.Problems)
	}
	prob := repUnknown.Problems[0]
	if prob.File != "screens/hud.screen.yaml" || prob.Line != 9 || !strings.Contains(prob.Message, `unknown custom widget kind "minimap"`) {
		t.Fatalf("unexpected problem: %+v", prob)
	}

	// Missing kind on a custom node is always reported by Check.
	repMissing, err := assetcheck.Check(fstest.MapFS{
		"screens/bad.screen.yaml": {Data: []byte(missingKindYAML)},
	})
	if err != nil {
		t.Fatalf("Check(missing kind): %v", err)
	}
	if len(repMissing.Problems) != 1 || !strings.Contains(repMissing.Problems[0].Message, "kind") {
		t.Fatalf("missing-kind problems = %v, want 1 problem mentioning kind", repMissing.Problems)
	}
}

func TestCheckScreenOverrunWarningAndOverflowError(t *testing.T) {
	const gameHead = "version: 2\nname: OverrunTest\nid: dev.nsgo.overrun\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"
	const enTable = "version: 1\nlocale: en\nstrings:\n  hud.status: Offline.\n"
	const deTable = "version: 1\nlocale: de\nstrings:\n  hud.status: Offline – gespeicherte Bestenliste wird angezeigt.\n"

	// 1. Overrun ellipsis produces a Warning (Report.Warnings), NOT an Error (Report.OK() == true).
	const warnScreen = `version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: label
    anchor: top_center
    width: 140
    textKey: hud.status
    fontSize: 14
    wrap: word_smart
    maxLines: 2
    overrun: ellipsis
    textColor: '#ffffff'
    background: '#0f172a'
`
	warnRep, err := assetcheck.Check(fstest.MapFS{
		"game.yaml":               {Data: []byte(gameHead)},
		"screens/hud.screen.yaml": {Data: []byte(warnScreen)},
		"locales/en.yaml":         {Data: []byte(enTable)},
		"locales/de.yaml":         {Data: []byte(deTable)},
	})
	if err != nil {
		t.Fatalf("Check(warn): %v", err)
	}
	if !warnRep.OK() {
		t.Fatalf("expected overrun warning not to fail Report.OK(), got Problems:\n%v", warnRep.Problems)
	}
	if len(warnRep.Warnings) != 1 || !strings.Contains(warnRep.Warnings[0].Message, `cut by overrun "ellipsis"`) || !strings.Contains(warnRep.Warnings[0].Message, `locale "de"`) {
		t.Fatalf("expected 1 German overrun warning, got Warnings:\n%v", warnRep.Warnings)
	}
	if warnRep.Warnings[0].Line <= 0 {
		t.Fatalf("expected warning line > 0, got %+v", warnRep.Warnings[0])
	}

	// 2. Without overrun, exceeding maxLines produces an Error (Report.Problems, Report.OK() == false).
	const errScreen = `version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: label
    anchor: top_center
    width: 140
    textKey: hud.status
    fontSize: 14
    wrap: word_smart
    maxLines: 2
    textColor: '#ffffff'
    background: '#0f172a'
`
	errRep, err := assetcheck.Check(fstest.MapFS{
		"game.yaml":               {Data: []byte(gameHead)},
		"screens/hud.screen.yaml": {Data: []byte(errScreen)},
		"locales/en.yaml":         {Data: []byte(enTable)},
		"locales/de.yaml":         {Data: []byte(deTable)},
	})
	if err != nil {
		t.Fatalf("Check(err): %v", err)
	}
	if errRep.OK() || len(errRep.Problems) == 0 {
		t.Fatalf("expected overflow error without overrun, got Problems=%v Warnings=%v", errRep.Problems, errRep.Warnings)
	}
	if !strings.Contains(errRep.Problems[0].Message, "overflows maxLines") {
		t.Fatalf("expected maxLines overflow error, got: %v", errRep.Problems[0].Message)
	}
}

func TestCheckScreenWalksContainersTabsAndAnimationTargets(t *testing.T) {
	screenYAML := `version: 2
name: hub
designWidth: 640
designHeight: 360
animations:
  pulse: anims/pulse.animation.yaml
nodes:
  - id: root_tabs
    type: tabs
    anchor: fill
    tabs:
      - textKey: tab.gear
        child:
          id: gear_scroll
          type: scroll
          child:
            id: gear_grid
            type: grid
            columns: 2
            children:
              - id: badge_box
                type: aspect_box
                child:
                  id: badge_icon
                  type: image
                  sprite: art/badge.png
      - textKey: tab.missing
        child:
          id: tag_flow
          type: flow
          children:
            - id: tiny_btn
              type: touch_button
              textKey: btn.ok
              width: 30
              height: 30
              touchHitSize: 30
`
	animYAML := `version: 1
duration: 0.5
tracks:
  - target: badge_icon
    property: alpha
    keys:
      - time: 0
        value: 0.5
      - time: 0.5
        value: 1
`
	fsys := fstest.MapFS{
		"game.yaml":                  {Data: []byte("version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"screens/hub.screen.yaml":    {Data: []byte(screenYAML)},
		"anims/pulse.animation.yaml": {Data: []byte(animYAML)},
		"art/badge.png":              {Data: pngBytes(t, 32, 32)},
		"locales/en.yaml":            {Data: []byte("version: 1\nlocale: en\nstrings:\n  tab.gear: Gear\n  btn.ok: OK\n")},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	var gotMissingTabKey, gotTinyBtn, gotAnimErr bool
	for _, p := range report.Problems {
		if strings.Contains(p.Message, "tab.missing") {
			gotMissingTabKey = true
		}
		if strings.Contains(p.Message, `node "tiny_btn": touch area`) {
			gotTinyBtn = true
		}
		if strings.Contains(p.Message, "unknown screen node") {
			gotAnimErr = true
		}
	}
	if !gotMissingTabKey || !gotTinyBtn || gotAnimErr {
		t.Fatalf("problems mismatch (missingTab=%v tinyBtn=%v animErr=%v): %v", gotMissingTabKey, gotTinyBtn, gotAnimErr, report.Problems)
	}
}

func TestCheckScreenNamedStatesOverflowAndSprites(t *testing.T) {
	const gameHead = "version: 1\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"
	const localeEN = `version: 1
locale: en
strings:
  mail.short: Hi
  mail.long: This read state title is way too long for a 90 pt label box
`
	screenYAML := []byte(`version: 1
name: mail
designWidth: 640
designHeight: 360
nodes:
  - id: mail_row
    type: hbox
    anchor: center
    width: 240
    height: 44
    background: "#1c2230"
    states:
      read:
        default: unread
        values:
          unread: {}
          read:
            title:
              textKey: mail.long
            icon:
              sprite: art/ui/missing_open.png
    children:
      - id: icon
        type: image
        width: 16
        height: 16
        sprite: art/ui/sealed.png
      - id: title
        type: label
        width: 90
        height: 20
        textKey: mail.short
        textColor: "#ffffff"
`)

	fsys := fstest.MapFS{
		"game.yaml":                {Data: []byte(gameHead)},
		"locales/en.yaml":          {Data: []byte(localeEN)},
		"art/ui/sealed.png":        {Data: pngBytes(t, 16, 16)},
		"screens/mail.screen.yaml": {Data: screenYAML},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	var foundOverflow, foundMissingSprite bool
	for _, pr := range report.Problems {
		if pr.File == "screens/mail.screen.yaml" && pr.Line == 19 && strings.Contains(pr.Message, "state mail_row.read=read") && strings.Contains(pr.Message, "overflows") {
			foundOverflow = true
		}
		if pr.File == "screens/mail.screen.yaml" && pr.Line == 21 && strings.Contains(pr.Message, "art/ui/missing_open.png") {
			foundMissingSprite = true
		}
	}
	if !foundOverflow {
		t.Fatalf("expected non-default state overflow at line 19, got: %v", report.Problems)
	}
	if !foundMissingSprite {
		t.Fatalf("expected missing state override sprite at line 21, got: %v", report.Problems)
	}
}

func TestCheckScreenTheme(t *testing.T) {
	const pauseYAML = `version: 1
theme: themes/forest.theme.yaml
designWidth: 640
designHeight: 360
nodes:
  - id: panel
    type: vbox
    anchor: center
    width: 200
    background: "#171a21"
    children:
      - id: title
        type: label
        height: 24
        textKey: pause.title
        variation: title
      - id: quit
        type: button
        height: 44
        textKey: pause.quit
        variation: danger_button
      - id: settings
        type: button
        height: 44
        textKey: pause.settings
        variation: big_button
`
	const themeYAML = `type: theme
version: 1
styleBoxes:
  frame: {kind: image, image: art/ui/missing_frame.png}
  danger: {kind: flat, fill: "#7a1f1f"}
  danger_hover: {kind: flat, fill: "#f0f0f0"}
types:
  button: {normal: {box: frame, textColor: "#f8fafc"}}
variations:
  danger_button: {base: button, normal: {box: danger}, hover: {box: danger_hover}}
  title: {base: label}
`
	const brokenYAML = `version: 1
theme: themes/gone.theme.yaml
designWidth: 640
designHeight: 360
nodes:
  - id: quit
    type: button
    height: 44
    textKey: pause.quit
    variation: anything
`
	fsys := fstest.MapFS{
		"locales/en.yaml":           {Data: []byte("version: 1\nlocale: en\nstrings:\n  pause.title: Paused\n  pause.quit: Quit\n  pause.settings: Settings\n")},
		"ui/pause.screen.yaml":      {Data: []byte(pauseYAML)},
		"ui/broken.screen.yaml":     {Data: []byte(brokenYAML)},
		"themes/forest.theme.yaml":  {Data: []byte(themeYAML)},
		"themes/another.screen.yml": {Data: []byte(strings.Replace(brokenYAML, "themes/gone.theme.yaml", "themes/forest.theme.yaml", 1))},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ file, text string }{
		{"themes/forest.theme.yaml", "art/ui/missing_frame.png"},
		{"ui/pause.screen.yaml", `the theme defines no variation "big_button"`},
		{"ui/pause.screen.yaml", `node "quit": text contrast`},
		{"ui/broken.screen.yaml", "themes/gone.theme.yaml"},
		{"themes/another.screen.yml", `the theme defines no variation "anything"`},
	}
	for _, w := range want {
		if !slices.ContainsFunc(report.Problems, func(p assetcheck.Problem) bool {
			return p.File == w.file && p.Line > 0 && strings.Contains(p.Message, w.text)
		}) {
			t.Errorf("no problem in %s mentioning %q: %v", w.file, w.text, report.Problems)
		}
	}
	if n := len(report.Problems); n != len(want) {
		t.Errorf("got %d problems, want %d (the theme's missing image once, however many screens name it): %v", n, len(want), report.Problems)
	}
	for _, p := range report.Problems {
		if p.File == "ui/pause.screen.yaml" && strings.Contains(p.Message, "contrast") && !strings.Contains(p.Message, "hover fill") {
			t.Errorf("contrast problem %q, want it in the hover look", p.Message)
		}
	}
}
