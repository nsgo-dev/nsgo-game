//go:build !release

package gamedebug_test

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestConsoleHasCommandMatchesCommands(t *testing.T) {
	var zero *gamedebug.Console
	if zero.HasCommand("help") {
		t.Fatal("nil Console.HasCommand(help) = true")
	}
	c := gamedebug.NewConsole()
	if c.HasCommand("grant") {
		t.Fatal("HasCommand(grant) = true before RegisterCommand")
	}
	c.RegisterCommand("grant", "grant gold", func([]string) (string, error) { return "", nil })
	cmds := c.Commands()
	for _, cmd := range cmds {
		if !c.HasCommand(cmd.Name) {
			t.Errorf("HasCommand(%q) = false for a listed command", cmd.Name)
		}
	}
	if !slices.ContainsFunc(cmds, func(ci gamedebug.CommandInfo) bool { return ci.Name == "grant" }) || !c.HasCommand("grant") {
		t.Fatal("registered command grant missing from Commands or HasCommand")
	}
	if c.HasCommand("missing") {
		t.Fatal("HasCommand(missing) = true")
	}
}

func TestConsoleCommandsAndQuotedArgs(t *testing.T) {
	c := gamedebug.NewConsole()
	var gotArgs []string
	c.RegisterCommand("echo", "echo arguments back", func(args []string) (string, error) {
		gotArgs = slices.Clone(args)
		return strings.Join(args, "|"), nil
	})

	out, err := c.Exec(`echo "hello world" 'single quoted' plain \"escaped\"`)
	if err != nil {
		t.Fatalf("Exec(echo) error = %v", err)
	}
	wantArgs := []string{"hello world", "single quoted", "plain", `"escaped"`}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("echo args = %#v, want %#v", gotArgs, wantArgs)
	}
	if out != `hello world|single quoted|plain|"escaped"` {
		t.Fatalf("echo output = %q", out)
	}

	// Unterminated quote returns a clear error.
	if _, err := c.Exec(`echo "unterminated`); err == nil {
		t.Fatal("Exec with unterminated quote succeeded, want error")
	}

	// Unknown command returns a clear error.
	if _, err := c.Exec("nope"); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("Exec(nope) err = %v, want unknown command error", err)
	}

	// Built-in help lists built-ins and custom commands.
	helpOut, err := c.Exec("help")
	if err != nil {
		t.Fatalf("Exec(help) error = %v", err)
	}
	for _, want := range []string{"clear", "eval", "get", "help", "list", "set", "echo", "echo arguments back"} {
		if !strings.Contains(helpOut, want) {
			t.Fatalf("help output %q missing %q", helpOut, want)
		}
	}

	// Single command help.
	echoHelp, err := c.Exec("help echo")
	if err != nil || !strings.Contains(echoHelp, "echo arguments back") {
		t.Fatalf("Exec(help echo) = (%q, %v)", echoHelp, err)
	}

	// Clear empties output entries while retaining history.
	if len(c.Entries()) == 0 {
		t.Fatal("expected non-empty entries before clear")
	}
	if _, err := c.Exec("clear"); err != nil {
		t.Fatalf("Exec(clear) error = %v", err)
	}
	if len(c.Entries()) != 0 {
		t.Fatalf("entries after clear = %d, want 0", len(c.Entries()))
	}
	if len(c.History()) == 0 {
		t.Fatal("clear erased command history, want history preserved")
	}
}

func TestConsoleTunablesGetSetListAndRangeErrors(t *testing.T) {
	c := gamedebug.NewConsole()
	gravity := 9.8
	maxEnemies := 10
	godMode := false

	c.RegisterFloat("gravity", 0, 50, &gravity)
	c.RegisterInt("max_enemies", 1, 100, &maxEnemies)
	c.RegisterBool("god_mode", &godMode)

	listOut, err := c.Exec("list")
	if err != nil {
		t.Fatalf("Exec(list) error = %v", err)
	}
	for _, want := range []string{"god_mode = false", "gravity = 9.8 [0, 50]", "max_enemies = 10 [1, 100]"} {
		if !strings.Contains(listOut, want) {
			t.Fatalf("list output %q missing %q", listOut, want)
		}
	}

	// Valid updates.
	if out, err := c.Exec("set gravity 24.5"); err != nil || out != "gravity = 24.5" || gravity != 24.5 {
		t.Fatalf("set gravity = (%q, %v), gravity=%v", out, err, gravity)
	}
	if out, err := c.Exec("get gravity"); err != nil || out != "24.5" {
		t.Fatalf("get gravity = (%q, %v), want 24.5", out, err)
	}
	if _, err := c.Exec("set max_enemies 42"); err != nil || maxEnemies != 42 {
		t.Fatalf("set max_enemies err=%v, val=%d", err, maxEnemies)
	}
	if _, err := c.Exec("set god_mode on"); err != nil || !godMode {
		t.Fatalf("set god_mode on err=%v, val=%v", err, godMode)
	}
	if _, err := c.Exec("set god_mode false"); err != nil || godMode {
		t.Fatalf("set god_mode false err=%v, val=%v", err, godMode)
	}

	// Out-of-range and invalid values MUST fail without mutating variables.
	badCases := []string{
		"set gravity -0.1",
		"set gravity 50.1",
		"set gravity NaN",
		"set gravity +Inf",
		"set max_enemies 0",
		"set max_enemies 101",
		"set max_enemies notanint",
		"set god_mode maybe",
		"set unknown_var 1",
		"get unknown_var",
	}
	for _, cmd := range badCases {
		if _, err := c.Exec(cmd); err == nil {
			t.Fatalf("Exec(%q) succeeded, want error", cmd)
		}
	}
	if !(math.Abs(gravity-24.5) <= 1e-9) || maxEnemies != 42 || godMode != false {
		t.Fatalf("variables mutated after rejected commands: gravity=%v maxEnemies=%d godMode=%v", gravity, maxEnemies, godMode)
	}
}

func TestConsoleHistoryAndTabCompletion(t *testing.T) {
	c := gamedebug.NewConsole()
	speed := 5.0
	scale := 1.0
	c.RegisterFloat("speed", 0, 100, &speed)
	c.RegisterFloat("scale", 0, 10, &scale)
	c.RegisterCommand("spawn", "spawn entity", func([]string) (string, error) { return "ok", nil })
	c.RegisterCommand("stats", "show stats", func([]string) (string, error) { return "ok", nil })

	if c.HistoryPrev() != "" || c.HistoryNext() != "" {
		t.Fatal("empty history returned non-empty entry")
	}

	_, _ = c.Exec("spawn")
	_, _ = c.Exec("set speed 12")
	_, _ = c.Exec("get speed")

	wantHist := []string{"spawn", "set speed 12", "get speed"}
	if got := c.History(); !slices.Equal(got, wantHist) {
		t.Fatalf("History() = %#v, want %#v", got, wantHist)
	}

	if got := c.HistoryPrev(); got != "get speed" {
		t.Fatalf("HistoryPrev 1 = %q, want get speed", got)
	}
	if got := c.HistoryPrev(); got != "set speed 12" {
		t.Fatalf("HistoryPrev 2 = %q, want set speed 12", got)
	}
	if got := c.HistoryPrev(); got != "spawn" {
		t.Fatalf("HistoryPrev 3 = %q, want spawn", got)
	}
	// Clamps at oldest.
	if got := c.HistoryPrev(); got != "spawn" {
		t.Fatalf("HistoryPrev clamp = %q, want spawn", got)
	}
	if got := c.HistoryNext(); got != "set speed 12" {
		t.Fatalf("HistoryNext 1 = %q, want set speed 12", got)
	}
	if got := c.HistoryNext(); got != "get speed" {
		t.Fatalf("HistoryNext 2 = %q, want get speed", got)
	}
	if got := c.HistoryNext(); got != "" {
		t.Fatalf("HistoryNext past end = %q, want empty", got)
	}

	// Command completion.
	if got := c.Complete("s"); !slices.Equal(got, []string{"set", "spawn", "stats"}) {
		t.Fatalf("Complete(s) = %#v, want [set spawn stats]", got)
	}
	if got := c.Complete("he"); !slices.Equal(got, []string{"help"}) {
		t.Fatalf("Complete(he) = %#v, want [help]", got)
	}
	// Tunable completion for set and get.
	if got := c.Complete("set s"); !slices.Equal(got, []string{"set scale", "set speed"}) {
		t.Fatalf("Complete(set s) = %#v, want [set scale set speed]", got)
	}
	if got := c.Complete("get sp"); !slices.Equal(got, []string{"get speed"}) {
		t.Fatalf("Complete(get sp) = %#v, want [get speed]", got)
	}
	if got := c.Complete("help sp"); !slices.Equal(got, []string{"help spawn"}) {
		t.Fatalf("Complete(help sp) = %#v, want [help spawn]", got)
	}
}

func TestConsoleStoragePersistence(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{}
	})
	st := app.Storage()

	c1 := gamedebug.NewConsole()
	g1 := 9.8
	n1 := 5
	b1 := false
	s1 := "start"
	c1.RegisterFloat("gravity", 0, 100, &g1)
	c1.RegisterInt("lives", 1, 99, &n1)
	c1.RegisterBool("debug_ai", &b1)
	c1.RegisterString("level", &s1)

	_, _ = c1.Exec("set gravity 33.25")
	_, _ = c1.Exec("set lives 12")
	_, _ = c1.Exec("set debug_ai true")
	_, _ = c1.Exec(`set level "boss room"`)

	if err := c1.SaveTunables(st, "dev.tunables"); err != nil {
		t.Fatalf("SaveTunables error = %v", err)
	}

	// Restore into a fresh console with different initial values.
	c2 := gamedebug.NewConsole()
	g2 := 1.0
	n2 := 1
	b2 := false
	s2 := "initial"
	c2.RegisterFloat("gravity", 0, 100, &g2)
	c2.RegisterInt("lives", 1, 99, &n2)
	c2.RegisterBool("debug_ai", &b2)
	c2.RegisterString("level", &s2)

	if err := c2.LoadTunables(st, "dev.tunables"); err != nil {
		t.Fatalf("LoadTunables error = %v", err)
	}
	if g2 != 33.25 || n2 != 12 || !b2 || s2 != "boss room" {
		t.Fatalf("restored tunables = (%v, %d, %v, %q), want (33.25, 12, true, %q)", g2, n2, b2, s2, "boss room")
	}

	// Missing key is a clean no-op.
	if err := c2.LoadTunables(st, "does.not.exist"); err != nil {
		t.Fatalf("LoadTunables(missing) error = %v", err)
	}

	// Out-of-range or null persisted values fail without mutating current values.
	if err := st.SetItem("dev.bad", `{"gravity": 999}`); err != nil {
		t.Fatalf("SetItem error = %v", err)
	}
	if err := c2.LoadTunables(st, "dev.bad"); err == nil {
		t.Fatal("LoadTunables(out-of-range) succeeded, want error")
	}
	if err := st.SetItem("dev.badstr", `{"level": null}`); err != nil {
		t.Fatalf("SetItem error = %v", err)
	}
	if err := c2.LoadTunables(st, "dev.badstr"); err == nil {
		t.Fatal("LoadTunables(null string) succeeded, want error")
	}
	// A number for a string tunable is refused, and a refused load applies none of its other values either.
	if err := st.SetItem("dev.mixed", `{"gravity": 50, "lives": 7, "level": 42}`); err != nil {
		t.Fatalf("SetItem error = %v", err)
	}
	if err := c2.LoadTunables(st, "dev.mixed"); err == nil {
		t.Fatal("LoadTunables(number for string) succeeded, want error")
	}
	if g2 != 33.25 || n2 != 12 || s2 != "boss room" {
		t.Fatalf("tunables mutated after rejected LoadTunables: gravity=%v lives=%d level=%q", g2, n2, s2)
	}
}

func TestConsoleViewInteractionAndOverlayComposition(t *testing.T) {
	c := gamedebug.NewConsole()
	gravity := 9.8
	c.RegisterFloat("gravity", 0, 100, &gravity)
	c.RegisterCommand("ping", "reply pong", func(args []string) (string, error) {
		return "pong", nil
	})

	dbg := gamedebug.New(gamedebug.Options{
		Visible: true,
		Console: c,
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style:    core.Style{Width: core.Pt(600), Height: core.Pt(400)},
			Children: []core.Node{dbg.View(cx)},
		}
	})

	if !app.Exists("debug-overlay") || !app.Exists("debug-console") {
		t.Fatal("expected both debug-overlay and debug-console mounted")
	}
	if got := app.Find("debug-overlay").Props.PointerEvents; got != core.PointerEventsBoxNone {
		t.Fatalf("debug-overlay PointerEvents = %v, want PointerEventsBoxNone", got)
	}

	// Type and submit a tunable update via Return.
	app.Type("debug-console-input", "set gravity 42.5")
	app.Submit("debug-console-input")
	if gravity != 42.5 {
		t.Fatalf("gravity = %v after console submit, want 42.5", gravity)
	}
	if !slices.Contains(app.Texts(), "gravity = 42.5") {
		t.Fatalf("console output %v missing 'gravity = 42.5'", app.Texts())
	}

	// Type and execute via the Run button.
	app.Type("debug-console-input", "ping")
	app.Press("debug-console-run")
	if !slices.Contains(app.Texts(), "pong") {
		t.Fatalf("console output %v missing 'pong'", app.Texts())
	}

	// Unknown command shows error in output.
	app.Type("debug-console-input", "bogus")
	app.Submit("debug-console-input")
	foundErr := false
	for _, txt := range app.Texts() {
		if strings.Contains(txt, "unknown command") {
			foundErr = true
			break
		}
	}
	if !foundErr {
		t.Fatalf("console output %v missing unknown command error", app.Texts())
	}
}

func TestConsoleStructuredInspectionAndStringTunable(t *testing.T) {
	c := gamedebug.NewConsole()
	gravity := 9.8
	lives := 3
	god := false
	level := "cave_1"

	c.RegisterFloat("gravity", 0, 50, &gravity)
	c.RegisterInt("lives", 1, 99, &lives)
	c.RegisterBool("god", &god)
	c.RegisterString("level", &level)
	c.RegisterCommand("spawn", "spawn <kind> [count]", func(args []string) (string, error) {
		return "spawned", nil
	})
	// Custom command with the same name as a built-in must not shadow built-in in Commands().
	c.RegisterCommand("help", "shadowed", func(args []string) (string, error) {
		return "nope", nil
	})

	tunables := c.Tunables()
	if len(tunables) != 4 {
		t.Fatalf("len(Tunables) = %d, want 4", len(tunables))
	}
	wantNames := []string{"god", "gravity", "level", "lives"}
	for i, want := range wantNames {
		if tunables[i].Name != want {
			t.Fatalf("tunables[%d].Name = %q, want %q", i, tunables[i].Name, want)
		}
	}

	ch, err := c.SetTunable("gravity", 20.5, false)
	if err != nil || ch.Old != 9.8 || ch.Tunable.Value != 20.5 || ch.Tunable.Max != 50.0 || ch.Clamped || gravity != 20.5 {
		t.Fatalf("SetTunable(gravity) = (%+v, %v), gravity=%v", ch, err, gravity)
	}
	if info, ok := c.Tunable("gravity"); !ok || info.Value != 20.5 || info.Default != 9.8 || info.Min != 0.0 || info.Max != 50.0 {
		t.Fatalf("Tunable(gravity) = (%+v, %v)", info, ok)
	}
	ch, err = c.SetTunable("level", "cave_2", false)
	if err != nil || ch.Old != "cave_1" || ch.Tunable.Value != "cave_2" || level != "cave_2" {
		t.Fatalf("SetTunable(level) = (%+v, %v), level=%q", ch, err, level)
	}
	if out, err := c.Exec(`set level "boss room"`); err != nil || out != "level = boss room" || level != "boss room" {
		t.Fatalf("Exec(set level) = (%q, %v), level=%q", out, err, level)
	}

	// Range and type rejections leave variables untouched.
	if _, err := c.SetTunable("gravity", 99.0, false); err == nil || gravity != 20.5 {
		t.Fatalf("out-of-range SetTunable(gravity) = %v, gravity=%v", err, gravity)
	}
	if _, err := c.SetTunable("lives", "10", false); err == nil || lives != 3 {
		t.Fatalf("wrong-type SetTunable(lives) = %v, lives=%d", err, lives)
	}
	if _, err := c.SetTunable("lives", uint64(math.MaxUint64), false); err == nil || lives != 3 {
		t.Fatalf("beyond-int SetTunable(lives) = %v, lives=%d", err, lives)
	}
	if _, err := c.SetTunable("gravity", math.NaN(), true); err == nil || gravity != 20.5 {
		t.Fatalf("NaN SetTunable(gravity, clamp) = %v, gravity=%v", err, gravity)
	}
	if _, err := c.SetTunable("god", 1, false); err == nil || god != false {
		t.Fatalf("wrong-type SetTunable(god) = %v, god=%v", err, god)
	}
	if _, err := c.SetTunable("level", 42, false); err == nil || level != "boss room" {
		t.Fatalf("wrong-type SetTunable(level) = %v, level=%q", err, level)
	}
	if _, err := c.SetTunable("missing", 1, false); err == nil {
		t.Fatal("SetTunable(missing) succeeded, want error")
	}

	// Clamping stores the nearest bound, including for integers beyond int's range.
	if ch, err := c.SetTunable("gravity", 99.0, true); err != nil || !ch.Clamped || ch.Old != 20.5 || ch.Tunable.Value != 50.0 || gravity != 50 {
		t.Fatalf("clamped SetTunable(gravity) = (%+v, %v), gravity=%v", ch, err, gravity)
	}
	if ch, err := c.SetTunable("lives", uint64(math.MaxUint64), true); err != nil || !ch.Clamped || ch.Tunable.Value != 99 || lives != 99 {
		t.Fatalf("clamped beyond-int SetTunable(lives) = (%+v, %v), lives=%d", ch, err, lives)
	}
	if ch, err := c.SetTunable("lives", -5, true); err != nil || !ch.Clamped || ch.Old != 99 || lives != 1 {
		t.Fatalf("clamped SetTunable(lives, -5) = (%+v, %v), lives=%d", ch, err, lives)
	}
	if ch, err := c.SetTunable("lives", 3, true); err != nil || ch.Clamped || lives != 3 {
		t.Fatalf("in-range SetTunable(lives, clamp) = (%+v, %v), lives=%d", ch, err, lives)
	}

	// Commands() returns sorted built-ins + custom commands without duplicates.
	cmds := c.Commands()
	wantCmds := []string{"clear", "eval", "get", "help", "list", "set", "spawn"}
	if len(cmds) != len(wantCmds) {
		t.Fatalf("len(Commands) = %d (%+v), want %d", len(cmds), cmds, len(wantCmds))
	}
	for i, want := range wantCmds {
		if cmds[i].Name != want {
			t.Fatalf("cmds[%d] = %+v, want %q", i, cmds[i], want)
		}
		if want == "spawn" && cmds[i].Builtin {
			t.Fatalf("spawn marked builtin: %+v", cmds[i])
		}
		if want != "spawn" && !cmds[i].Builtin {
			t.Fatalf("%q not marked builtin: %+v", want, cmds[i])
		}
	}
}

func TestConsoleLoopBuiltinsPauseStepAndTimescale(t *testing.T) {
	c := gamedebug.NewConsole()
	if _, err := c.Exec("pause"); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("pause without an attached loop = %v, want an unknown command error", err)
	}

	updates := 0
	loop := &gameloop.Loop{Rate: 60, Update: func(time.Duration) { updates++ }}
	c.AttachLoop(loop)

	for _, name := range []string{"pause", "step", "timescale"} {
		found := false
		for _, cmd := range c.Commands() {
			if cmd.Name == name {
				found = true
				if !cmd.Builtin {
					t.Fatalf("%q is not marked builtin: %+v", name, cmd)
				}
			}
		}
		if !found {
			t.Fatalf("Commands() does not list the %q builtin", name)
		}
	}
	if out, err := c.Exec("help pause"); err != nil || !strings.Contains(out, "pause") {
		t.Fatalf("help pause = (%q, %v)", out, err)
	}
	if matches := c.Complete("ti"); !slices.Contains(matches, "timescale") {
		t.Fatalf("Complete(ti) = %v, want timescale", matches)
	}

	if out, err := c.Exec("timescale"); err != nil || out != "timescale 1" {
		t.Fatalf("timescale = (%q, %v), want the 1x default", out, err)
	}
	if out, err := c.Exec("timescale 0.5"); err != nil || out != "timescale 0.5" || loop.TimeScale != 0.5 {
		t.Fatalf("timescale 0.5 = (%q, %v), TimeScale=%v", out, err, loop.TimeScale)
	}
	if _, err := c.Exec("timescale -1"); err == nil {
		t.Fatal("timescale -1 succeeded, want an error")
	}

	if out, err := c.Exec("pause"); err != nil || out != "paused" || !loop.Paused {
		t.Fatalf("pause = (%q, %v), Paused=%v", out, err, loop.Paused)
	}
	if _, err := c.Exec("step 0"); err == nil {
		t.Fatal("step 0 succeeded, want an error")
	}
	if _, err := c.Exec("step 9999"); err == nil {
		t.Fatal("step beyond the limit succeeded, want an error")
	}
	if out, err := c.Exec("step 2"); err != nil || !strings.Contains(out, "2") {
		t.Fatalf("step 2 = (%q, %v)", out, err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop.Run(cx)
		return core.View{}
	})
	app.Advance(50 * time.Millisecond)
	if updates != 2 {
		t.Fatalf("queued steps ran %d updates on the next frames, want 2", updates)
	}

	if out, err := c.Exec("pause off"); err != nil || out != "running" || loop.Paused {
		t.Fatalf("pause off = (%q, %v), Paused=%v", out, err, loop.Paused)
	}
	if _, err := c.Exec("step"); err == nil {
		t.Fatal("step while running succeeded, want an error telling the caller to pause first")
	}
}

// TestConsoleTimeScaleHalvesUpdatesPerSecond is #1498's acceptance: timescale 0.5 halves the loop's fixed updates over the same display time.
func TestConsoleTimeScaleHalvesUpdatesPerSecond(t *testing.T) {
	c := gamedebug.NewConsole()
	updates := 0
	loop := &gameloop.Loop{Rate: 60, Update: func(time.Duration) { updates++ }}
	c.AttachLoop(loop)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop.Run(cx)
		return core.View{}
	})

	app.Advance(100 * time.Millisecond)
	if updates != 6 {
		t.Fatalf("updates in 100ms at 1x = %d, want 6", updates)
	}
	if _, err := c.Exec("timescale 0.5"); err != nil {
		t.Fatalf("timescale 0.5 error = %v", err)
	}
	before := updates
	app.Advance(100 * time.Millisecond)
	if got := updates - before; got != 3 {
		t.Fatalf("updates in 100ms at 0.5x = %d, want 3 (half of 6)", got)
	}
}

func TestConsoleEvalAndExpressionTunables(t *testing.T) {
	c := gamedebug.NewConsole()
	playerHP := 40.0
	baseSpeed := 10.0
	speed := 10.0
	maxEnemies := 10
	godMode := false
	level := "forest"

	c.RegisterFloat("player.hp", 0, 100, &playerHP)
	c.RegisterFloat("base_speed", 0, 100, &baseSpeed)
	c.RegisterFloat("speed", 0, 50, &speed)
	c.RegisterInt("max_enemies", 1, 100, &maxEnemies)
	c.RegisterBool("god_mode", &godMode)
	c.RegisterString("level", &level)
	c.RegisterFunc("bonus", expr.Func{
		Params: []expr.Kind{expr.KindNumber},
		Result: expr.KindNumber,
		Call: func(args []expr.Value) (expr.Value, error) {
			n, _ := args[0].AsNumber()
			return expr.Number(n + 5), nil
		},
	})

	// Evaluate expressions referencing dotted tunables, builtins, strings, bools, and registered functions.
	evalCases := []struct {
		cmd  string
		want string
	}{
		{"eval player.hp * 2", "80"},
		{"eval clamp(base_speed * 1.5, 0, 12)", "12"},
		{"eval bonus(player.hp)", "45"},
		{`eval god_mode ? "god" : level`, "forest"},
		{`eval level == "forest" && player.hp >= 40`, "true"},
	}
	for _, tc := range evalCases {
		got, err := c.Exec(tc.cmd)
		if err != nil || got != tc.want {
			t.Fatalf("Exec(%q) = (%q, %v), want %q", tc.cmd, got, err, tc.want)
		}
	}

	// Set tunables using expressions.
	if out, err := c.Exec("set speed base_speed * 1.5"); err != nil || out != "speed = 15" || speed != 15 {
		t.Fatalf("set speed expr = (%q, %v), speed=%v", out, err, speed)
	}
	if out, err := c.Exec("set player.hp min(player.hp + 25, 100)"); err != nil || out != "player.hp = 65" || playerHP != 65 {
		t.Fatalf("set player.hp expr = (%q, %v), playerHP=%v", out, err, playerHP)
	}
	if out, err := c.Exec("set max_enemies max_enemies + 5"); err != nil || out != "max_enemies = 15" || maxEnemies != 15 {
		t.Fatalf("set max_enemies expr = (%q, %v), maxEnemies=%d", out, err, maxEnemies)
	}
	if out, err := c.Exec("set god_mode !god_mode"); err != nil || out != "god_mode = true" || !godMode {
		t.Fatalf("set god_mode !god_mode = (%q, %v), godMode=%v", out, err, godMode)
	}
	if out, err := c.Exec("set god_mode player.hp < 50"); err != nil || out != "god_mode = false" || godMode {
		t.Fatalf("set god_mode cmp = (%q, %v), godMode=%v", out, err, godMode)
	}
	if out, err := c.Exec(`set level player.hp > 50 ? "boss" : "camp"`); err != nil || out != "level = boss" || level != "boss" {
		t.Fatalf("set level ternary = (%q, %v), level=%q", out, err, level)
	}

	// Tab completion for eval covers tunables and registered functions.
	if got := c.Complete("eval b"); !slices.Equal(got, []string{"eval base_speed", "eval bonus"}) {
		t.Fatalf("Complete(eval b) = %#v, want [eval base_speed eval bonus]", got)
	}

	// Errors report positions and leave tunables untouched.
	if _, err := c.Exec("eval"); err == nil {
		t.Fatal("eval without expression succeeded")
	}
	var pe *expr.ParseError
	if _, err := c.Exec("eval player.hp + missing"); !errors.As(err, &pe) || pe.Pos != 13 {
		t.Fatalf("eval unknown var err = %v, want *expr.ParseError at column 13", err)
	}
	if _, err := c.Exec("eval 1 + "); !errors.As(err, &pe) || pe.Pos < 1 {
		t.Fatalf("eval syntax error = %v, want *expr.ParseError with Pos >= 1", err)
	}
	if _, err := c.Exec("eval 1 / 0"); !errors.Is(err, expr.ErrDivisionByZero) {
		t.Fatalf("eval div by zero = %v, want ErrDivisionByZero", err)
	}
	if _, err := c.Exec("set speed bad_var * 2"); !errors.As(err, &pe) || pe.Pos != 1 || speed != 15 {
		t.Fatalf("set speed bad_var = %v, speed=%v", err, speed)
	}
	if _, err := c.Exec("set speed base_speed * 10"); err == nil || speed != 15 {
		t.Fatalf("set speed out of range = %v, speed=%v", err, speed)
	}
	if _, err := c.Exec("set max_enemies 2.5"); err == nil || maxEnemies != 15 {
		t.Fatalf("set max_enemies fractional = %v, maxEnemies=%d", err, maxEnemies)
	}
	if _, err := c.Exec(`set speed "text"`); err == nil || speed != 15 {
		t.Fatalf("set speed string = %v, speed=%v", err, speed)
	}
}
