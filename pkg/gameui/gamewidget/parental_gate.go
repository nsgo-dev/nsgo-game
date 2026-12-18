package gamewidget

import (
	"crypto/rand"
	"io"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultParentalGateMaxAttempts is how many wrong answers are allowed before ParentalGate
// closes and reports failure (done(false)).
const DefaultParentalGateMaxAttempts = 3

// Standard l10n message keys resolved by ParentalGate when a Catalog is provided.
const (
	ParentalGateKeyTitle           = "privacy.parental_gate.title"
	ParentalGateKeyBody            = "privacy.parental_gate.body"
	ParentalGateKeyChallengeMulAdd = "privacy.parental_gate.challenge_mul_add"
	ParentalGateKeyChallengeMulSub = "privacy.parental_gate.challenge_mul_sub"
	ParentalGateKeyPlaceholder     = "privacy.parental_gate.placeholder"
	ParentalGateKeyCancel          = "privacy.parental_gate.cancel"
	ParentalGateKeySubmit          = "privacy.parental_gate.submit"
	ParentalGateKeyClear           = "privacy.parental_gate.clear"
	ParentalGateKeyBackspace       = "privacy.parental_gate.backspace"
	ParentalGateKeyWrongAnswer     = "privacy.parental_gate.wrong_answer"
)

// ParentalGateText holds user-visible copy for ParentalGate. Empty fields are resolved from
// Catalog before falling back to DefaultParentalGateText.
type ParentalGateText struct {
	Title           string
	Body            string
	ChallengeMulAdd string
	ChallengeMulSub string
	Placeholder     string
	Cancel          string
	Submit          string
	Clear           string
	Backspace       string
	WrongAnswer     string
}

// DefaultParentalGateText returns the English default copy for ParentalGate.
func DefaultParentalGateText() ParentalGateText {
	return ParentalGateText{
		Title:           "Ask a parent or guardian",
		Body:            "An adult must answer this question before continuing.",
		ChallengeMulAdd: "Multiply {a} by {b}, then add {c}",
		ChallengeMulSub: "Multiply {a} by {b}, then subtract {c}",
		Placeholder:     "Enter answer",
		Cancel:          "Cancel",
		Submit:          "Continue",
		Clear:           "Clear",
		Backspace:       "Del",
		WrongAnswer:     "That answer did not match. Please try the new question.",
	}
}

// ParentalChallenge is one adult-only verification question presented by ParentalGate.
type ParentalChallenge struct {
	// Prompt is the human-readable text instruction or arithmetic question displayed to the parent.
	Prompt string
	// Answer is the expected trimmed, case-insensitive answer (never shown in UI or errors).
	Answer string
}

// ParentalGateConfig configures a ParentalGate modal challenge.
type ParentalGateConfig struct {
	// Catalog optionally localizes all strings and challenge templates through l10n.
	Catalog *l10n.Catalog
	// Locale selects the active BCP-47 locale tag in Catalog.
	Locale string
	// Text optionally overrides localized or default strings.
	Text ParentalGateText
	// Theme restyles the dialog surface, typography, keypad and buttons. Nil uses DefaultTheme.
	Theme *Theme
	// MaxAttempts is the number of wrong answers allowed before failing closed (DefaultParentalGateMaxAttempts when <= 0).
	MaxAttempts int
	// Rand optionally supplies the random source for built-in challenges (crypto/rand.Reader when nil).
	Rand io.Reader
	// Generator optionally replaces the built-in multi-digit arithmetic challenge generator.
	Generator func() ParentalChallenge
}

// ParentalGate presents an adult-only verification challenge (a two-step multi-digit arithmetic
// instruction) before child-restricted actions such as Purchases.Buy or liveops.OpenURL proceed.
// Pass Ask directly as liveops.PurchasesOptions.ParentalGate or liveops.OpenURL's parentalGate
// argument, and mount View(cx) over the game view.
type ParentalGate struct {
	catalog     *l10n.Catalog
	locale      string
	text        ParentalGateText
	theme       *Theme
	maxAttempts int
	rnd         io.Reader
	generator   func() ParentalChallenge

	active       bool
	challenge    ParentalChallenge
	answer       string
	attemptsLeft int
	errMsg       string
	done         func(passed bool)

	shown *core.Signal[bool]
	rev   *core.Signal[int]
}

// NewParentalGate creates a ParentalGate modal challenge configured by cfg.
func NewParentalGate(cfg ParentalGateConfig) *ParentalGate {
	maxAttempts := cfg.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = DefaultParentalGateMaxAttempts
	}
	rnd := cfg.Rand
	if rnd == nil {
		rnd = rand.Reader
	}
	return &ParentalGate{
		catalog:     cfg.Catalog,
		locale:      cfg.Locale,
		text:        cfg.Text,
		theme:       cfg.Theme,
		maxAttempts: maxAttempts,
		rnd:         rnd,
		generator:   cfg.Generator,
	}
}

func (g *ParentalGate) bumpRev() {
	if g != nil && g.rev != nil {
		g.rev.Set(g.rev.Get() + 1)
	}
}

func (g *ParentalGate) randInt(min, max int) int {
	span := max - min + 1
	if span <= 1 {
		return min
	}
	// Rejection sampling over single bytes avoids modulo bias and keeps math/big out of pkg/gameui.
	limit := 256 - (256 % span)
	var b [1]byte
	for range 32 {
		if _, err := io.ReadFull(g.rnd, b[:]); err != nil {
			return min
		}
		if v := int(b[0]); v < limit {
			return min + v%span
		}
	}
	return min
}

func (g *ParentalGate) nextChallenge() ParentalChallenge {
	if g.generator != nil {
		ch := g.generator()
		if strings.TrimSpace(ch.Prompt) != "" && strings.TrimSpace(ch.Answer) != "" {
			return ch
		}
	}
	def := DefaultParentalGateText()
	a := g.randInt(12, 19)
	b := g.randInt(3, 7)
	c := g.randInt(4, 9)
	sub := g.randInt(0, 1) == 1
	var prompt string
	var ans int
	if sub {
		ans = a*b - c
		prompt = resolveConsentString(
			g.catalog, g.locale, g.text.ChallengeMulSub, ParentalGateKeyChallengeMulSub, def.ChallengeMulSub,
			l10n.Param("a", strconv.Itoa(a)),
			l10n.Param("b", strconv.Itoa(b)),
			l10n.Param("c", strconv.Itoa(c)),
		)
	} else {
		ans = a*b + c
		prompt = resolveConsentString(
			g.catalog, g.locale, g.text.ChallengeMulAdd, ParentalGateKeyChallengeMulAdd, def.ChallengeMulAdd,
			l10n.Param("a", strconv.Itoa(a)),
			l10n.Param("b", strconv.Itoa(b)),
			l10n.Param("c", strconv.Itoa(c)),
		)
	}
	return ParentalChallenge{
		Prompt: prompt,
		Answer: strconv.Itoa(ans),
	}
}

// Ask opens the parental gate challenge and invokes done once with true if the challenge is
// solved or false if cancelled or attempts are exhausted. Ask matches liveops.ParentalGateFunc.
// If another challenge is already active, the new request fails closed by calling done(false).
func (g *ParentalGate) Ask(done func(passed bool)) {
	if g == nil {
		if done != nil {
			done(false)
		}
		return
	}
	if g.active {
		if done != nil {
			done(false)
		}
		return
	}
	g.active = true
	g.done = done
	g.challenge = g.nextChallenge()
	g.answer = ""
	g.attemptsLeft = g.maxAttempts
	g.errMsg = ""
	if g.shown != nil {
		g.shown.Set(true)
	}
	g.bumpRev()
}

// Open reports whether the parental gate is currently showing a challenge.
func (g *ParentalGate) Open() bool {
	return g != nil && g.active
}

// Challenge returns the currently active ParentalChallenge (or zero when closed).
func (g *ParentalGate) Challenge() ParentalChallenge {
	if g == nil || !g.active {
		return ParentalChallenge{}
	}
	return g.challenge
}

// Answer returns the current unsubmitted answer text.
func (g *ParentalGate) Answer() string {
	if g == nil {
		return ""
	}
	return g.answer
}

// SetAnswer updates the current answer text without submitting.
func (g *ParentalGate) SetAnswer(v string) {
	if g == nil || !g.active {
		return
	}
	g.answer = strings.TrimSpace(v)
	g.errMsg = ""
	g.bumpRev()
}

// AppendDigit appends a digit (up to 6 characters) to the current answer.
func (g *ParentalGate) AppendDigit(digit string) {
	if g == nil || !g.active || len(g.answer) >= 6 {
		return
	}
	g.answer += digit
	g.errMsg = ""
	g.bumpRev()
}

// Backspace removes the last rune from the current answer.
func (g *ParentalGate) Backspace() {
	if g == nil || !g.active || len(g.answer) == 0 {
		return
	}
	r := []rune(g.answer)
	g.answer = string(r[:len(r)-1])
	g.errMsg = ""
	g.bumpRev()
}

// Clear empties the current answer input.
func (g *ParentalGate) Clear() {
	if g == nil || !g.active {
		return
	}
	g.answer = ""
	g.errMsg = ""
	g.bumpRev()
}

// AttemptsLeft returns how many attempts remain in the active challenge.
func (g *ParentalGate) AttemptsLeft() int {
	if g == nil || !g.active {
		return 0
	}
	return g.attemptsLeft
}

// Err returns the current user-visible validation error message, if any.
func (g *ParentalGate) Err() string {
	if g == nil {
		return ""
	}
	return g.errMsg
}

// Submit checks the current answer against the active challenge. A match closes the gate and
// invokes done(true). A mismatch rotates to a fresh challenge and decrements remaining attempts,
// closing with done(false) once attempts reach zero.
func (g *ParentalGate) Submit() bool {
	if g == nil || !g.active {
		return false
	}
	got := strings.TrimSpace(g.answer)
	want := strings.TrimSpace(g.challenge.Answer)
	if got != "" && strings.EqualFold(got, want) {
		g.finish(true)
		return true
	}
	g.attemptsLeft--
	if g.attemptsLeft <= 0 {
		g.finish(false)
		return false
	}
	def := DefaultParentalGateText()
	prevPrompt := g.challenge.Prompt
	next := g.nextChallenge()
	if g.generator == nil {
		for range 8 {
			if next.Prompt != prevPrompt {
				break
			}
			next = g.nextChallenge()
		}
	}
	g.challenge = next
	g.answer = ""
	g.errMsg = resolveConsentString(g.catalog, g.locale, g.text.WrongAnswer, ParentalGateKeyWrongAnswer, def.WrongAnswer)
	g.bumpRev()
	return false
}

// Cancel dismisses the active parental gate and invokes done(false).
func (g *ParentalGate) Cancel() {
	if g == nil || !g.active {
		return
	}
	g.finish(false)
}

func (g *ParentalGate) finish(passed bool) {
	done := g.done
	g.active = false
	g.done = nil
	g.challenge = ParentalChallenge{}
	g.answer = ""
	g.attemptsLeft = 0
	g.errMsg = ""
	if g.shown != nil {
		g.shown.Set(false)
	}
	g.bumpRev()
	if done != nil {
		done(passed)
	}
}

// View renders the parental gate modal overlay when Ask has opened a challenge.
func (g *ParentalGate) View(cx *core.Scope) core.Node {
	if g == nil {
		return core.View{}
	}
	g.shown = core.NewSignal(cx, g.active)
	g.rev = core.NewSignal(cx, 0)
	return core.Show{
		When: g.shown.Get,
		Then: func(*core.Scope) core.Node {
			return core.Dynamic(func(*core.Scope) core.Node {
				_ = g.rev.Get()
				return g.overlay()
			})
		},
	}
}

func (g *ParentalGate) overlay() core.Node {
	theme := resolveTheme(g.theme)
	font := resolveFont(core.Font{}, theme.Font, theme.TextScale)
	def := DefaultParentalGateText()

	title := resolveConsentString(g.catalog, g.locale, g.text.Title, ParentalGateKeyTitle, def.Title)
	body := resolveConsentString(g.catalog, g.locale, g.text.Body, ParentalGateKeyBody, def.Body)
	placeholder := resolveConsentString(g.catalog, g.locale, g.text.Placeholder, ParentalGateKeyPlaceholder, def.Placeholder)
	cancelText := resolveConsentString(g.catalog, g.locale, g.text.Cancel, ParentalGateKeyCancel, def.Cancel)
	submitText := resolveConsentString(g.catalog, g.locale, g.text.Submit, ParentalGateKeySubmit, def.Submit)
	clearText := resolveConsentString(g.catalog, g.locale, g.text.Clear, ParentalGateKeyClear, def.Clear)
	backspaceText := resolveConsentString(g.catalog, g.locale, g.text.Backspace, ParentalGateKeyBackspace, def.Backspace)

	keyButton := func(testID, label string, onPress func()) core.Node {
		return base.Button{
			TestID:  testID,
			Label:   label,
			OnPress: func(core.PressEvent) { onPress() },
			Style: core.Style{
				FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignCenter,
				Padding: core.Symmetric(9, 10), Background: theme.Background,
				BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Border,
				CornerRadius: core.Points(theme.CornerRadius),
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style: core.Style{
						Color: theme.Text, FontFamily: font.Family, FontSize: font.Size, FontWeight: core.FontWeightBold,
					},
				},
			},
		}
	}

	keypadRow := func(nodes ...core.Node) core.Node {
		return core.View{
			Style:    core.Style{Direction: core.Row, Width: core.Pct(100), Gap: 8},
			Children: nodes,
		}
	}

	digitKey := func(d string) core.Node {
		return keyButton("parental-gate-key-"+d, d, func() { g.AppendDigit(d) })
	}

	cardChildren := []core.Node{
		core.Text{
			TestID:  "parental-gate-title",
			Content: title,
			Style: core.Style{
				Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 1.3, FontWeight: core.FontWeightBold,
			},
		},
		core.Text{
			TestID:   "parental-gate-body",
			Content:  body,
			MaxLines: 3,
			Style: core.Style{
				Color: theme.MutedText, FontFamily: font.Family, FontSize: font.Size * 0.9, Width: core.Pct(100),
			},
		},
		core.View{
			TestID: "parental-gate-prompt-box",
			Style: core.Style{
				Width: core.Pct(100), Padding: core.Symmetric(12, 14),
				Background: theme.Background, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Accent,
				CornerRadius: core.Points(theme.CornerRadius), AlignItems: core.AlignCenter,
			},
			Children: []core.Node{
				core.Text{
					TestID:   "parental-gate-prompt",
					Content:  g.challenge.Prompt,
					MaxLines: 3,
					Style: core.Style{
						Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 1.1, FontWeight: core.FontWeightBold,
					},
				},
			},
		},
		base.Input{
			TestID:       "parental-gate-input",
			Label:        placeholder,
			Placeholder:  placeholder,
			Value:        func() string { return g.answer },
			KeyboardType: core.KeyboardNumber,
			MaxLength:    12,
			OnChange: func(v string) {
				g.SetAnswer(v)
			},
			OnSubmit: func(string) { _ = g.Submit() },
			Style: core.Style{
				Width: core.Pct(100), Padding: core.Symmetric(10, 14),
				Background: theme.Background, Color: theme.Text,
				PlaceholderColor: theme.MutedText,
				FontFamily:       font.Family, FontSize: font.Size * 1.1, FontWeight: core.FontWeightBold,
				BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Border,
				CornerRadius: core.Points(theme.CornerRadius),
			},
		},
		core.View{
			TestID: "parental-gate-keypad",
			Style:  core.Style{Width: core.Pct(100), Gap: 8},
			Children: []core.Node{
				keypadRow(digitKey("1"), digitKey("2"), digitKey("3")),
				keypadRow(digitKey("4"), digitKey("5"), digitKey("6")),
				keypadRow(digitKey("7"), digitKey("8"), digitKey("9")),
				keypadRow(
					keyButton("parental-gate-key-clear", clearText, g.Clear),
					digitKey("0"),
					keyButton("parental-gate-key-backspace", backspaceText, g.Backspace),
				),
			},
		},
	}

	if g.errMsg != "" {
		cardChildren = append(cardChildren, core.Text{
			TestID:   "parental-gate-error",
			Content:  g.errMsg,
			MaxLines: 2,
			Role:     core.RoleAlert,
			Style:    core.Style{Color: core.RGB(0xf87171), FontFamily: font.Family, FontSize: font.Size * 0.9},
		})
	}

	cardChildren = append(cardChildren, core.View{
		Style: core.Style{
			Direction: core.Row, Width: core.Pct(100), Gap: 10,
		},
		Children: []core.Node{
			base.Button{
				TestID:  "parental-gate-cancel",
				Label:   cancelText,
				OnPress: func(core.PressEvent) { g.Cancel() },
				Style: core.Style{
					FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignCenter,
					Padding: core.Symmetric(10, 14), Background: theme.Background,
					BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Border,
					CornerRadius: core.Points(theme.CornerRadius),
				},
				Children: []core.Node{
					core.Text{
						Content: cancelText,
						Style:   core.Style{Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 0.95, FontWeight: core.FontWeightBold},
					},
				},
			},
			base.Button{
				TestID:  "parental-gate-submit",
				Label:   submitText,
				OnPress: func(core.PressEvent) { _ = g.Submit() },
				Style: core.Style{
					FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignCenter,
					Padding: core.Symmetric(10, 14), Background: theme.Accent,
					BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Accent,
					CornerRadius: core.Points(theme.CornerRadius),
				},
				Children: []core.Node{
					core.Text{
						Content: submitText,
						Style:   core.Style{Color: core.RGB(0x0b1220), FontFamily: font.Family, FontSize: font.Size * 0.95, FontWeight: core.FontWeightBold},
					},
				},
			},
		},
	})

	return core.View{
		TestID: "parental-gate",
		Style: core.Style{
			Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
			Background: core.RGBA(0x0b1220, 0.92), Padding: core.All(24),
			JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.View{
				TestID: "parental-gate-card",
				Role:   core.RoleRegion,
				Label:  title,
				Style: core.Style{
					Width: core.Pt(440), MaxWidth: core.Pct(95),
					Background: theme.PanelBackground, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.PanelBorder,
					CornerRadius: core.Points(theme.CornerRadius + 4), Padding: core.All(22), Gap: 12,
				},
				Children: cardChildren,
			},
		},
	}
}
