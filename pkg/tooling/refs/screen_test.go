package refs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanAndMoveScreenSpriteAndTextKeys(t *testing.T) {
	hudYAML := `# HUD screen
version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: vbox
    anchor: top_left
    children:
      - id: hearts
        type: sprite_row
        sprite: art/heart.png
        spriteCount: 3
      - id: hint
        type: prompt
        action: jump
        label: hud.hint.lever
`
	enYAML := `version: 1
locale: en
strings:
  hud.hint.lever: Jump at levers to pull
`
	zhYAML := `version: 1
locale: zh
strings:
  hud.hint.lever: 靠近拉杆时按下跳跃键即可拉动
`
	fsys := fstest.MapFS{
		"game.yaml":               {Data: []byte("version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"screens/hud.screen.yaml": {Data: []byte(hudYAML)},
		"art/heart.png":           {Data: []byte("png")},
		"locales/en.yaml":         {Data: []byte(enYAML)},
		"locales/zh.yaml":         {Data: []byte(zhYAML)},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(proj.Problems) != 0 {
		t.Fatalf("Problems: %v", proj.Problems)
	}

	// Verify sprite ref was found.
	foundSprite := false
	for _, r := range proj.Refs {
		if r.File == "screens/hud.screen.yaml" && r.Field == refs.FieldScreenSprite && r.Value == "art/heart.png" && r.Target == "art/heart.png" {
			foundSprite = true
		}
	}
	if !foundSprite {
		t.Fatalf("expected sprite ref in screens/hud.screen.yaml, got %+v", proj.Refs)
	}

	// Verify textKey usages across screen + both locale tables.
	usages := proj.TextKeyUsages("hud.hint.lever")
	if len(usages) != 3 {
		t.Fatalf("TextKeyUsages = %+v, want 3 entries (en, zh, screen)", usages)
	}

	// Move sprite on disk and verify in-place rewrite keeps comments intact.
	dir := t.TempDir()
	for name, f := range fsys {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, f.Data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	movePlan, err := refs.PlanMove(os.DirFS(dir), "art/heart.png", "art/ui/heart.png")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	if err := movePlan.Apply(dir); err != nil {
		t.Fatalf("Apply move: %v", err)
	}
	updatedHUD, err := os.ReadFile(filepath.Join(dir, "screens", "hud.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(updatedHUD), "# HUD screen\n") || !strings.Contains(string(updatedHUD), "sprite: art/ui/heart.png\n") {
		t.Fatalf("unexpected rewritten hud.screen.yaml:\n%s", updatedHUD)
	}

	// Rename text key across screen + locale tables.
	renamePlan, err := refs.PlanRenameTextKey(os.DirFS(dir), "hud.hint.lever", "hud.tip.lever")
	if err != nil {
		t.Fatalf("PlanRenameTextKey: %v", err)
	}
	if len(renamePlan.UpdatedTextKeys) != 3 {
		t.Fatalf("UpdatedTextKeys = %d, want 3", len(renamePlan.UpdatedTextKeys))
	}
	if err := renamePlan.Apply(dir); err != nil {
		t.Fatalf("Apply rename: %v", err)
	}
	for _, rel := range []string{"screens/hud.screen.yaml", "locales/en.yaml", "locales/zh.yaml"} {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), "hud.tip.lever") || strings.Contains(string(got), "hud.hint.lever") {
			t.Fatalf("%s was not updated:\n%s", rel, got)
		}
	}
}

func TestRenameScreenReconnectLocalizationKeys(t *testing.T) {
	const screen = `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: reconnect
    type: controller_reconnect
    titleKey: controller.disconnected
    messageKey: controller.disconnected # Keep the author's comment.
`
	const path = "screens/reconnect.screen.yaml"
	fsys := fstest.MapFS{path: {Data: []byte(screen)}}
	plan, err := refs.PlanRenameTextKey(fsys, "controller.disconnected", "controller.waiting")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.UpdatedTextKeys) != 2 || len(plan.Writes) != 1 {
		t.Fatalf("rename updated %d keys across %d files, want two keys in one file", len(plan.UpdatedTextKeys), len(plan.Writes))
	}
	if got, want := string(plan.Writes[0].Data), strings.ReplaceAll(screen, "controller.disconnected", "controller.waiting"); got != want {
		t.Fatalf("rewritten screen = %s, want %s", got, want)
	}
}

func TestRenameScreenTextFieldPlaceholderKey(t *testing.T) {
	const screen = `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hero_name
    type: text_field
    placeholderKey: new_game.name_hint
    maxLength: 16
    keyboard: ascii
    onSubmit: start_game
`
	const path = "screens/new_game.screen.yaml"
	fsys := fstest.MapFS{path: {Data: []byte(screen)}}
	plan, err := refs.PlanRenameTextKey(fsys, "new_game.name_hint", "new_game.hero_placeholder")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.UpdatedTextKeys) != 1 || len(plan.Writes) != 1 {
		t.Fatalf("rename updated %d keys across %d files, want 1 key in 1 file", len(plan.UpdatedTextKeys), len(plan.Writes))
	}
	if got, want := string(plan.Writes[0].Data), strings.ReplaceAll(screen, "new_game.name_hint", "new_game.hero_placeholder"); got != want {
		t.Fatalf("rewritten screen = %s, want %s", got, want)
	}
}

func TestScanAndMoveScreenAnimations(t *testing.T) {
	const rewardScreen = `# Reward popup
version: 1
name: reward
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
nodes:
  - id: title
    type: label
    textKey: reward.title
`
	const clipYAML = `type: animation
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
`
	fsys := fstest.MapFS{
		"game.yaml":                      {Data: []byte("version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"screens/reward.screen.yaml":     {Data: []byte(rewardScreen)},
		"anims/reward_in.animation.yaml": {Data: []byte(clipYAML)},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(proj.Problems) != 0 {
		t.Fatalf("Problems: %v", proj.Problems)
	}
	var found bool
	for _, r := range proj.Refs {
		if r.File == "screens/reward.screen.yaml" && r.Field == refs.FieldScreenAnimation && r.Value == "anims/reward_in.animation.yaml" && r.Target == "anims/reward_in.animation.yaml" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected screen animation ref in %+v", proj.Refs)
	}

	plan, err := refs.PlanMove(fsys, "anims/reward_in.animation.yaml", "anims/ui/reward_in.animation.yaml")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	var rewritten bool
	for _, w := range plan.Writes {
		if w.Path == "screens/reward.screen.yaml" {
			got := string(w.Data)
			if !strings.HasPrefix(got, "# Reward popup\n") || !strings.Contains(got, "reward_in: anims/ui/reward_in.animation.yaml\n") {
				t.Fatalf("unexpected rewritten screen:\n%s", got)
			}
			rewritten = true
		}
	}
	if !rewritten {
		t.Fatalf("PlanMove did not rewrite screens/reward.screen.yaml; writes=%+v", plan.Writes)
	}
}

func TestScanMoveScreenFragmentAndRenameOverrideTextKey(t *testing.T) {
	const bigButtonYAML = `# Reusable button fragment
version: 1
name: big_button
designWidth: 200
designHeight: 48
nodes:
  - id: frame
    type: image
    anchor: fill
    width: 180
    height: 44
    sprite: art/ui/btn.png
  - id: label
    type: label
    anchor: center
    textKey: ui.ok
`
	const menuYAML = `# Main menu screen
version: 2
name: menu
designWidth: 640
designHeight: 360
nodes:
  - id: play
    screen: screens/parts/big_button.screen.yaml
    anchor: bottom_center
    offset:
      "y": 24
    overrides:
      label: {textKey: menu.play} # Keep inline comment
      frame:
        width: 220
        sprite: art/ui/btn_gold.png
`
	const enYAML = `version: 1
locale: en
strings:
  ui.ok: OK
  menu.play: Play
`
	dir := t.TempDir()
	files := map[string]string{
		"game.yaml":                            "version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
		"screens/parts/big_button.screen.yaml": bigButtonYAML,
		"screens/menu.screen.yaml":             menuYAML,
		"art/ui/btn.png":                       "png",
		"art/ui/btn_gold.png":                  "png",
		"locales/en.yaml":                      enYAML,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	proj, err := refs.Scan(os.DirFS(dir))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(proj.Problems) != 0 {
		t.Fatalf("Problems: %v", proj.Problems)
	}

	var foundScreenRef, foundOverrideSpriteRef bool
	for _, r := range proj.Refs {
		if r.File == "screens/menu.screen.yaml" && r.Field == refs.FieldScreen && r.Target == "screens/parts/big_button.screen.yaml" {
			foundScreenRef = true
		}
		if r.File == "screens/menu.screen.yaml" && r.Field == refs.FieldScreenSprite && r.Target == "art/ui/btn_gold.png" {
			foundOverrideSpriteRef = true
		}
	}
	if !foundScreenRef {
		t.Fatalf("missing FieldScreen ref in %+v", proj.Refs)
	}
	if !foundOverrideSpriteRef {
		t.Fatalf("missing override FieldScreenSprite ref in %+v", proj.Refs)
	}

	usages := proj.TextKeyUsages("menu.play")
	if len(usages) != 2 {
		t.Fatalf("TextKeyUsages(menu.play) = %+v, want 2 (en + menu override)", usages)
	}
	var foundOverrideNodeID bool
	for _, u := range usages {
		if u.File == "screens/menu.screen.yaml" && u.NodeID == "play/label" {
			foundOverrideNodeID = true
		}
	}
	if !foundOverrideNodeID {
		t.Fatalf("expected override textKey NodeID play/label in %+v", usages)
	}

	// Move fragment file and verify screens/menu.screen.yaml is rewritten in place preserving comments.
	movePlan, err := refs.PlanMove(os.DirFS(dir), "screens/parts/big_button.screen.yaml", "screens/components/primary_button.screen.yaml")
	if err != nil {
		t.Fatalf("PlanMove fragment: %v", err)
	}
	if err := movePlan.Apply(dir); err != nil {
		t.Fatalf("Apply fragment move: %v", err)
	}
	gotMenu, err := os.ReadFile(filepath.Join(dir, "screens", "menu.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(gotMenu), "# Main menu screen\n") || !strings.Contains(string(gotMenu), "screen: screens/components/primary_button.screen.yaml\n") {
		t.Fatalf("unexpected rewritten menu.screen.yaml after move:\n%s", gotMenu)
	}

	// Move overridden sprite and verify override sprite path is rewritten in place.
	moveSpritePlan, err := refs.PlanMove(os.DirFS(dir), "art/ui/btn_gold.png", "art/ui/buttons/gold.png")
	if err != nil {
		t.Fatalf("PlanMove override sprite: %v", err)
	}
	if err := moveSpritePlan.Apply(dir); err != nil {
		t.Fatalf("Apply override sprite move: %v", err)
	}
	gotMenu, err = os.ReadFile(filepath.Join(dir, "screens", "menu.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotMenu), "sprite: art/ui/buttons/gold.png\n") {
		t.Fatalf("override sprite not updated:\n%s", gotMenu)
	}

	// Rename overridden text key and verify both menu.screen.yaml and locales/en.yaml update in place.
	renamePlan, err := refs.PlanRenameTextKey(os.DirFS(dir), "menu.play", "menu.start")
	if err != nil {
		t.Fatalf("PlanRenameTextKey: %v", err)
	}
	if len(renamePlan.UpdatedTextKeys) != 2 {
		t.Fatalf("UpdatedTextKeys = %d, want 2", len(renamePlan.UpdatedTextKeys))
	}
	if err := renamePlan.Apply(dir); err != nil {
		t.Fatalf("Apply text key rename: %v", err)
	}
	gotMenu, err = os.ReadFile(filepath.Join(dir, "screens", "menu.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotMenu), "label: {textKey: menu.start} # Keep inline comment\n") {
		t.Fatalf("override textKey not renamed cleanly:\n%s", gotMenu)
	}
	gotEn, err := os.ReadFile(filepath.Join(dir, "locales", "en.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotEn), "menu.start: Play\n") {
		t.Fatalf("locales/en.yaml not updated:\n%s", gotEn)
	}
}

func TestScreenListItemFragmentRefsAndMove(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"game.yaml": "version: 2\nname: ListDemo\nid: dev.nsgo.listdemo\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 480\n",
		"screens/parts/mail_item.screen.yaml": `version: 1
name: mail_item
designWidth: 380
designHeight: 64
nodes:
  - id: subject
    type: label
    textKey: mail.subject
`,
		"screens/mailbox.screen.yaml": `# Mailbox screen
version: 2
name: mailbox
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    direction: vertical
    item: screens/parts/mail_item.screen.yaml
    itemHeight: 64
    width: 380
    height: 400
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	proj, err := refs.Scan(os.DirFS(dir))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(proj.Problems) != 0 {
		t.Fatalf("Problems: %v", proj.Problems)
	}
	var foundItemRef bool
	for _, r := range proj.Refs {
		if r.File == "screens/mailbox.screen.yaml" && r.Field == refs.FieldScreen && r.Target == "screens/parts/mail_item.screen.yaml" {
			foundItemRef = true
		}
	}
	if !foundItemRef {
		t.Fatalf("missing list item FieldScreen ref in %+v", proj.Refs)
	}

	movePlan, err := refs.PlanMove(os.DirFS(dir), "screens/parts/mail_item.screen.yaml", "screens/rows/inbox_row.screen.yaml")
	if err != nil {
		t.Fatalf("PlanMove list item: %v", err)
	}
	if err := movePlan.Apply(dir); err != nil {
		t.Fatalf("Apply list item move: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "screens", "mailbox.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), "# Mailbox screen\n") || !strings.Contains(string(got), "item: screens/rows/inbox_row.screen.yaml\n") {
		t.Fatalf("unexpected rewritten mailbox.screen.yaml:\n%s", got)
	}
}

func TestScanAndMoveRefsInsideScrollAspectBoxAndTabs(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"game.yaml":       "version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
		"art/old.png":     "png",
		"locales/en.yaml": "version: 1\nlocale: en\nstrings:\n  tab.items: Items\n  item.title: Title\n",
		"screens/bag.screen.yaml": `version: 2
name: bag
designWidth: 640
designHeight: 360
nodes:
  - id: bag_tabs
    type: tabs
    tabs:
      - textKey: tab.items
        child:
          id: bag_scroll
          type: scroll
          child:
            id: preview_box
            type: aspect_box
            child:
              id: preview_img
              type: image
              sprite: art/old.png
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	proj, err := refs.Scan(os.DirFS(dir))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(proj.Problems) != 0 {
		t.Fatalf("Problems: %v", proj.Problems)
	}
	var sawSprite bool
	for _, r := range proj.Refs {
		if r.Field == refs.FieldScreenSprite && r.Target == "art/old.png" {
			sawSprite = true
		}
	}
	var sawTabKey bool
	for _, u := range proj.TextKeyUsages("tab.items") {
		if u.File == "screens/bag.screen.yaml" {
			sawTabKey = true
		}
	}
	if !sawSprite || !sawTabKey {
		t.Fatalf("missing refs inside tabs/scroll/aspect_box (sprite=%v tabKey=%v): %+v", sawSprite, sawTabKey, proj.Refs)
	}

	movePlan, err := refs.PlanMove(os.DirFS(dir), "art/old.png", "art/ui/new.png")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	if err := movePlan.Apply(dir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "screens", "bag.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "sprite: art/ui/new.png\n") {
		t.Fatalf("sprite inside tabs/scroll/aspect_box was not rewritten:\n%s", got)
	}
}

func TestScanAndRewriteScreenStateOverrides(t *testing.T) {
	const mailScreen = `version: 1
name: mail
designWidth: 640
designHeight: 360
nodes:
  - id: mail_row
    type: hbox
    states:
      read:
        default: unread
        values:
          unread: {}
          read:
            icon:
              sprite: art/mail_open.png
            title:
              textKey: mail.read.title
    children:
      - id: icon
        type: image
        sprite: art/mail_sealed.png
      - id: title
        type: label
        textKey: mail.unread.title
`
	const localeEN = `version: 1
locale: en
strings:
  mail.unread.title: Unread
  mail.read.title: Read
`
	fsys := fstest.MapFS{
		"game.yaml":                {Data: []byte("version: 1\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"screens/mail.screen.yaml": {Data: []byte(mailScreen)},
		"locales/en.yaml":          {Data: []byte(localeEN)},
		"art/mail_sealed.png":      {Data: []byte("png")},
		"art/mail_open.png":        {Data: []byte("png")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var foundSprite, foundTextKey bool
	for _, r := range proj.Refs {
		if r.File == "screens/mail.screen.yaml" && r.Field == refs.FieldScreenSprite && r.Value == "art/mail_open.png" {
			foundSprite = true
		}
	}
	for _, k := range proj.TextKeys {
		if k.File == "screens/mail.screen.yaml" && k.Field == refs.FieldTextKey && k.Key == "mail.read.title" && k.NodeID == "title" {
			foundTextKey = true
		}
	}
	if !foundSprite {
		t.Fatalf("expected sprite ref inside state override in %+v", proj.Refs)
	}
	if !foundTextKey {
		t.Fatalf("expected textKey ref inside state override in %+v", proj.TextKeys)
	}

	movePlan, err := refs.PlanMove(fsys, "art/mail_open.png", "art/ui/mail_open.png")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	var spriteMoved bool
	for _, w := range movePlan.Writes {
		if w.Path == "screens/mail.screen.yaml" && strings.Contains(string(w.Data), "sprite: art/ui/mail_open.png") {
			spriteMoved = true
		}
	}
	if !spriteMoved {
		t.Fatalf("PlanMove did not rewrite state override sprite: %+v", movePlan.Writes)
	}

	renamePlan, err := refs.PlanRenameTextKey(fsys, "mail.read.title", "mail.opened.title")
	if err != nil {
		t.Fatalf("PlanRenameTextKey: %v", err)
	}
	var keyRenamed bool
	for _, w := range renamePlan.Writes {
		if w.Path == "screens/mail.screen.yaml" && strings.Contains(string(w.Data), "textKey: mail.opened.title") {
			keyRenamed = true
		}
	}
	if !keyRenamed {
		t.Fatalf("PlanRenameTextKey did not rewrite state override textKey: %+v", renamePlan.Writes)
	}
}

func TestScanMoveScreenThemeAndThemeImage(t *testing.T) {
	const pauseYAML = `# Pause menu
version: 1
theme: themes/forest.theme.yaml
designWidth: 640
designHeight: 360
nodes:
  - id: quit
    type: button
    textKey: pause.quit
    variation: danger_button
`
	const themeYAML = `type: theme
version: 1
styleBoxes:
  dialog: {kind: image, image: art/ui/dialog.png}
types:
  button: {normal: {box: dialog}}
variations:
  danger_button: {base: button}
`
	fsys := fstest.MapFS{
		"game.yaml":                 {Data: []byte("version: 2\nname: Test\nid: dev.nsgo.test\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"screens/pause.screen.yaml": {Data: []byte(pauseYAML)},
		"themes/forest.theme.yaml":  {Data: []byte(themeYAML)},
		"art/ui/dialog.png":         {Data: []byte("png")},
	}
	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := map[string]bool{
		"screens/pause.screen.yaml " + refs.FieldScreenTheme + " themes/forest.theme.yaml": false,
		"themes/forest.theme.yaml " + refs.FieldThemeImage + " art/ui/dialog.png":          false,
	}
	for _, r := range proj.Refs {
		key := r.File + " " + r.Field + " " + r.Target
		if _, ok := want[key]; ok {
			want[key] = true
		}
	}
	for key, found := range want {
		if !found {
			t.Errorf("missing ref %s in %+v", key, proj.Refs)
		}
	}

	plan, err := refs.PlanMove(fsys, "themes/forest.theme.yaml", "ui/themes/forest.theme.yaml")
	if err != nil {
		t.Fatalf("PlanMove theme: %v", err)
	}
	var rewritten bool
	for _, w := range plan.Writes {
		if w.Path == "screens/pause.screen.yaml" {
			got := string(w.Data)
			if !strings.HasPrefix(got, "# Pause menu\n") || !strings.Contains(got, "theme: ui/themes/forest.theme.yaml\n") {
				t.Fatalf("unexpected rewritten screen:\n%s", got)
			}
			rewritten = true
		}
	}
	if !rewritten {
		t.Fatalf("PlanMove did not rewrite the screen's theme; writes=%+v", plan.Writes)
	}

	plan, err = refs.PlanMove(fsys, "art/ui/dialog.png", "art/frames/dialog.png")
	if err != nil {
		t.Fatalf("PlanMove image: %v", err)
	}
	rewritten = false
	for _, w := range plan.Writes {
		if w.Path == "themes/forest.theme.yaml" && strings.Contains(string(w.Data), "image: art/frames/dialog.png}") {
			rewritten = true
		}
	}
	if !rewritten {
		t.Fatalf("PlanMove did not rewrite the theme's image box; writes=%+v", plan.Writes)
	}
}
