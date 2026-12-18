package gamewidget

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/consent"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// AgeGateMode chooses whether AgeGateScreen presents neutral age-band choices or a neutral
// date-of-birth entry form (which immediately converts to an AgeBand without saving the date).
type AgeGateMode int

const (
	// AgeGateModeBands presents four neutral age-band buttons (Under 13, 13–15, 16–17, 18+) with no default selection.
	AgeGateModeBands AgeGateMode = iota
	// AgeGateModeBirthDate presents empty Year, Month and Day inputs with no pre-filled values and persists only the resulting AgeBand.
	AgeGateModeBirthDate
)

// Standard l10n message keys resolved by AgeGateScreen when a Catalog is provided.
const (
	AgeGateKeyTitle          = "privacy.age_gate.title"
	AgeGateKeyBirthDateTitle = "privacy.age_gate.birthdate_title"
	AgeGateKeyBody           = "privacy.age_gate.body"
	AgeGateKeyUnder13        = "privacy.age_gate.under13"
	AgeGateKey13To15         = "privacy.age_gate.13to15"
	AgeGateKey16To17         = "privacy.age_gate.16to17"
	AgeGateKeyAdult          = "privacy.age_gate.adult"
	AgeGateKeyYear           = "privacy.age_gate.year"
	AgeGateKeyMonth          = "privacy.age_gate.month"
	AgeGateKeyDay            = "privacy.age_gate.day"
	AgeGateKeyConfirm        = "privacy.age_gate.confirm"
	AgeGateKeySelectPrompt   = "privacy.age_gate.select_prompt"
	AgeGateKeyInvalidDate    = "privacy.age_gate.invalid_date"
	AgeGateKeySaveError      = "privacy.age_gate.save_error"
)

// AgeGateText holds user-visible copy for AgeGateScreen. Empty fields are resolved from Catalog
// before falling back to DefaultAgeGateText.
type AgeGateText struct {
	Title          string
	BirthDateTitle string
	Body           string
	Under13        string
	Age13To15      string
	Age16To17      string
	Adult          string
	Year           string
	Month          string
	Day            string
	Confirm        string
	SelectPrompt   string
	InvalidDate    string
	SaveError      string
}

// DefaultAgeGateText returns neutral English copy for AgeGateScreen with no hint at a preferred answer.
func DefaultAgeGateText() AgeGateText {
	return AgeGateText{
		Title:          "Select your age group",
		BirthDateTitle: "Enter your date of birth",
		Body:           "We ask for your age group to provide an age-appropriate experience. Your date of birth is never stored.",
		Under13:        "Under 13",
		Age13To15:      "13–15",
		Age16To17:      "16–17",
		Adult:          "18 or older",
		Year:           "Year",
		Month:          "Month",
		Day:            "Day",
		Confirm:        "Continue",
		SelectPrompt:   "Please select an age group to continue.",
		InvalidDate:    "Please enter a valid date of birth.",
		SaveError:      "Could not save your selection. Please try again.",
	}
}

// AgeGateScreenConfig configures an AgeGateScreen bound to a consent.AgeGate.
type AgeGateScreenConfig struct {
	// Gate persists the derived AgeBand and determines whether the prompt is required.
	Gate *consent.AgeGate
	// Mode chooses between AgeGateModeBands (default) and AgeGateModeBirthDate.
	Mode AgeGateMode
	// Catalog optionally localizes all screen strings through l10n.
	Catalog *l10n.Catalog
	// Locale selects the active BCP-47 locale tag in Catalog.
	Locale string
	// Text optionally overrides localized or default strings.
	Text AgeGateText
	// Theme restyles the screen surface, typography and buttons. Nil uses DefaultTheme.
	Theme *Theme
	// OnComplete runs after a valid AgeBand is stored.
	OnComplete func(consent.AgeBand)
}

// AgeGateScreen renders a neutral age-band or date-of-birth prompt with no pre-filled values and
// no visual or textual hint toward a preferred answer. Only the derived consent.AgeBand and
// asked-at timestamp are ever written to storage.
type AgeGateScreen struct {
	gate       *consent.AgeGate
	mode       AgeGateMode
	catalog    *l10n.Catalog
	locale     string
	text       AgeGateText
	theme      *Theme
	onComplete func(consent.AgeBand)

	selected   consent.AgeBand
	yearInput  string
	monthInput string
	dayInput   string
	errMsg     string
	lastErr    error
	shown      *core.Signal[bool]
	rev        *core.Signal[int]
}

// NewAgeGateScreen creates an AgeGateScreen bound to cfg.Gate with empty initial state.
func NewAgeGateScreen(cfg AgeGateScreenConfig) *AgeGateScreen {
	return &AgeGateScreen{
		gate:       cfg.Gate,
		mode:       cfg.Mode,
		catalog:    cfg.Catalog,
		locale:     cfg.Locale,
		text:       cfg.Text,
		theme:      cfg.Theme,
		onComplete: cfg.OnComplete,
	}
}

func (s *AgeGateScreen) bumpRev() {
	if s != nil && s.rev != nil {
		s.rev.Set(s.rev.Get() + 1)
	}
}

// Required reports whether the underlying AgeGate still needs an answer from the player.
func (s *AgeGateScreen) Required() bool {
	return s != nil && s.gate != nil && s.gate.NeedsPrompt()
}

// Open clears any transient input state (never pre-filling a band or date) and shows the screen.
func (s *AgeGateScreen) Open() {
	if s == nil {
		return
	}
	s.selected = ""
	s.yearInput = ""
	s.monthInput = ""
	s.dayInput = ""
	s.errMsg = ""
	s.lastErr = nil
	if s.shown != nil {
		s.shown.Set(true)
	}
	s.bumpRev()
}

// Close hides the screen and clears transient birth-date inputs without modifying stored state.
func (s *AgeGateScreen) Close() {
	if s == nil {
		return
	}
	s.yearInput = ""
	s.monthInput = ""
	s.dayInput = ""
	if s.shown != nil {
		s.shown.Set(false)
	}
}

// Selected returns the currently highlighted AgeBand in band mode, or ("", false) when nothing is selected.
func (s *AgeGateScreen) Selected() (consent.AgeBand, bool) {
	if s == nil || !s.selected.Valid() {
		return "", false
	}
	return s.selected, true
}

// Select highlights b in band mode without saving until Submit is called.
func (s *AgeGateScreen) Select(b consent.AgeBand) {
	if s == nil || !b.Valid() {
		return
	}
	s.selected = b
	s.errMsg = ""
	s.lastErr = nil
	s.bumpRev()
}

// SetBirthDateFields updates the neutral year, month and day text fields in birth-date mode.
func (s *AgeGateScreen) SetBirthDateFields(year, month, day string) {
	if s == nil {
		return
	}
	s.yearInput = strings.TrimSpace(year)
	s.monthInput = strings.TrimSpace(month)
	s.dayInput = strings.TrimSpace(day)
	s.errMsg = ""
	s.lastErr = nil
	s.bumpRev()
}

// Err returns the last validation or storage error from Submit.
func (s *AgeGateScreen) Err() error {
	if s == nil {
		return nil
	}
	return s.lastErr
}

// Submit validates the player's band or birth date, persists only the derived AgeBand to Gate,
// clears any birth-date input buffers, closes the overlay and invokes OnComplete.
func (s *AgeGateScreen) Submit() error {
	if s == nil || s.gate == nil {
		return nil
	}
	def := DefaultAgeGateText()
	var band consent.AgeBand
	switch s.mode {
	case AgeGateModeBirthDate:
		y, errY := strconv.Atoi(strings.TrimSpace(s.yearInput))
		m, errM := strconv.Atoi(strings.TrimSpace(s.monthInput))
		d, errD := strconv.Atoi(strings.TrimSpace(s.dayInput))
		if errY != nil || errM != nil || errD != nil {
			s.lastErr = consent.ErrInvalidBirthDate
			s.errMsg = resolveConsentString(s.catalog, s.locale, s.text.InvalidDate, AgeGateKeyInvalidDate, def.InvalidDate)
			s.bumpRev()
			return s.lastErr
		}
		b, err := s.gate.SetBirthDate(y, time.Month(m), d)
		if err != nil {
			s.lastErr = err
			if errors.Is(err, consent.ErrInvalidBirthDate) {
				s.errMsg = resolveConsentString(s.catalog, s.locale, s.text.InvalidDate, AgeGateKeyInvalidDate, def.InvalidDate)
			} else {
				s.errMsg = resolveConsentString(s.catalog, s.locale, s.text.SaveError, AgeGateKeySaveError, def.SaveError)
			}
			s.bumpRev()
			return err
		}
		band = b
		// Discard raw date-of-birth inputs immediately once converted to an AgeBand.
		s.yearInput = ""
		s.monthInput = ""
		s.dayInput = ""
	default:
		if !s.selected.Valid() {
			s.lastErr = consent.ErrInvalidAgeBand
			s.errMsg = resolveConsentString(s.catalog, s.locale, s.text.SelectPrompt, AgeGateKeySelectPrompt, def.SelectPrompt)
			s.bumpRev()
			return s.lastErr
		}
		if err := s.gate.SetBand(s.selected); err != nil {
			s.lastErr = err
			s.errMsg = resolveConsentString(s.catalog, s.locale, s.text.SaveError, AgeGateKeySaveError, def.SaveError)
			s.bumpRev()
			return err
		}
		band = s.selected
	}

	s.errMsg = ""
	s.lastErr = nil
	if s.shown != nil {
		s.shown.Set(false)
	}
	s.bumpRev()
	if s.onComplete != nil {
		s.onComplete(band)
	}
	return nil
}

// View renders the neutral age gate as a native NSGo overlay whenever Gate.NeedsPrompt() is true
// or Open() was called.
func (s *AgeGateScreen) View(cx *core.Scope) core.Node {
	if s == nil || s.gate == nil {
		return core.View{}
	}
	s.shown = core.NewSignal(cx, s.Required())
	s.rev = core.NewSignal(cx, 0)
	return core.Show{
		When: s.shown.Get,
		Then: func(*core.Scope) core.Node {
			return core.Dynamic(func(*core.Scope) core.Node {
				_ = s.rev.Get()
				return s.overlay()
			})
		},
	}
}

func (s *AgeGateScreen) overlay() core.Node {
	theme := resolveTheme(s.theme)
	font := resolveFont(core.Font{}, theme.Font, theme.TextScale)
	def := DefaultAgeGateText()

	title := resolveConsentString(s.catalog, s.locale, s.text.Title, AgeGateKeyTitle, def.Title)
	if s.mode == AgeGateModeBirthDate {
		title = resolveConsentString(s.catalog, s.locale, s.text.BirthDateTitle, AgeGateKeyBirthDateTitle, def.BirthDateTitle)
	}
	body := resolveConsentString(s.catalog, s.locale, s.text.Body, AgeGateKeyBody, def.Body)
	confirmText := resolveConsentString(s.catalog, s.locale, s.text.Confirm, AgeGateKeyConfirm, def.Confirm)

	cardChildren := []core.Node{
		core.Text{
			TestID:  "age-gate-title",
			Content: title,
			Style: core.Style{
				Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 1.35, FontWeight: core.FontWeightBold,
			},
		},
		core.Text{
			TestID:   "age-gate-body",
			Content:  body,
			MaxLines: 4,
			Style: core.Style{
				Color: theme.MutedText, FontFamily: font.Family, FontSize: font.Size * 0.95, Width: core.Pct(100),
			},
		},
	}

	canConfirm := false
	switch s.mode {
	case AgeGateModeBirthDate:
		canConfirm = strings.TrimSpace(s.yearInput) != "" &&
			strings.TrimSpace(s.monthInput) != "" &&
			strings.TrimSpace(s.dayInput) != ""
		yearLabel := resolveConsentString(s.catalog, s.locale, s.text.Year, AgeGateKeyYear, def.Year)
		monthLabel := resolveConsentString(s.catalog, s.locale, s.text.Month, AgeGateKeyMonth, def.Month)
		dayLabel := resolveConsentString(s.catalog, s.locale, s.text.Day, AgeGateKeyDay, def.Day)

		makeDateField := func(testID, label, placeholder string, maxLen int, get func() string, set func(string)) core.Node {
			return core.View{
				Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 6},
				Children: []core.Node{
					core.Text{
						Content: label,
						Style:   core.Style{Color: theme.MutedText, FontFamily: font.Family, FontSize: font.Size * 0.85, FontWeight: core.FontWeightBold},
					},
					base.Input{
						TestID:       testID,
						Label:        label,
						Placeholder:  placeholder,
						Value:        get,
						KeyboardType: core.KeyboardNumber,
						MaxLength:    maxLen,
						OnChange: func(v string) {
							set(v)
							s.errMsg = ""
							s.lastErr = nil
							s.bumpRev()
						},
						OnSubmit: func(string) { _ = s.Submit() },
						Style: core.Style{
							Width: core.Pct(100), Padding: core.Symmetric(10, 12),
							Background: theme.Background, Color: theme.Text,
							PlaceholderColor: theme.MutedText,
							FontFamily:       font.Family, FontSize: font.Size,
							BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Border,
							CornerRadius: core.Points(theme.CornerRadius),
						},
					},
				},
			}
		}

		cardChildren = append(cardChildren, core.View{
			TestID: "age-gate-birthdate-row",
			Style: core.Style{
				Direction: core.Row, Width: core.Pct(100), Gap: 10,
			},
			Children: []core.Node{
				makeDateField("age-gate-year", yearLabel, "YYYY", 4, func() string { return s.yearInput }, func(v string) { s.yearInput = v }),
				makeDateField("age-gate-month", monthLabel, "MM", 2, func() string { return s.monthInput }, func(v string) { s.monthInput = v }),
				makeDateField("age-gate-day", dayLabel, "DD", 2, func() string { return s.dayInput }, func(v string) { s.dayInput = v }),
			},
		})
	default:
		canConfirm = s.selected.Valid()
		bands := []struct {
			band  consent.AgeBand
			label string
		}{
			{consent.Under13, resolveConsentString(s.catalog, s.locale, s.text.Under13, AgeGateKeyUnder13, def.Under13)},
			{consent.Age13To15, resolveConsentString(s.catalog, s.locale, s.text.Age13To15, AgeGateKey13To15, def.Age13To15)},
			{consent.Age16To17, resolveConsentString(s.catalog, s.locale, s.text.Age16To17, AgeGateKey16To17, def.Age16To17)},
			{consent.Adult, resolveConsentString(s.catalog, s.locale, s.text.Adult, AgeGateKeyAdult, def.Adult)},
		}

		makeBandButton := func(b consent.AgeBand, label string) core.Node {
			selected := s.selected == b
			bg := theme.Background
			border := theme.Border
			textColor := theme.Text
			if selected {
				bg = theme.Hover
				border = theme.Accent
				textColor = theme.Text
			}
			return base.Button{
				TestID:  "age-gate-band-" + string(b),
				Label:   label,
				OnPress: func(core.PressEvent) { s.Select(b) },
				Style: core.Style{
					FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignCenter,
					Padding: core.Symmetric(14, 16), Background: bg,
					BorderWidth: core.Points(theme.BorderWidth), BorderColor: border,
					CornerRadius: core.Points(theme.CornerRadius),
				},
				Children: []core.Node{
					core.Text{
						Content: label,
						Style: core.Style{
							Color: textColor, FontFamily: font.Family, FontSize: font.Size, FontWeight: core.FontWeightBold,
						},
					},
				},
			}
		}

		cardChildren = append(cardChildren,
			core.View{
				Style: core.Style{Direction: core.Row, Width: core.Pct(100), Gap: 10},
				Children: []core.Node{
					makeBandButton(bands[0].band, bands[0].label),
					makeBandButton(bands[1].band, bands[1].label),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Width: core.Pct(100), Gap: 10},
				Children: []core.Node{
					makeBandButton(bands[2].band, bands[2].label),
					makeBandButton(bands[3].band, bands[3].label),
				},
			},
		)
	}

	if s.errMsg != "" {
		cardChildren = append(cardChildren, core.Text{
			TestID:  "age-gate-error",
			Content: s.errMsg,
			Role:    core.RoleAlert,
			Style:   core.Style{Color: core.RGB(0xf87171), FontFamily: font.Family, FontSize: font.Size * 0.9},
		})
	}

	confirmBg := theme.Background
	confirmBorder := theme.Border
	confirmTextColor := theme.MutedText
	if canConfirm {
		confirmBg = theme.Accent
		confirmBorder = theme.Accent
		confirmTextColor = core.RGB(0x0b1220)
	}

	cardChildren = append(cardChildren, base.Button{
		TestID:  "age-gate-confirm",
		Label:   confirmText,
		OnPress: func(core.PressEvent) { _ = s.Submit() },
		Style: core.Style{
			Width: core.Pct(100), AlignItems: core.AlignCenter,
			Padding: core.Symmetric(12, 16), Background: confirmBg,
			BorderWidth: core.Points(theme.BorderWidth), BorderColor: confirmBorder,
			CornerRadius: core.Points(theme.CornerRadius),
		},
		Children: []core.Node{
			core.Text{
				Content: confirmText,
				Style: core.Style{
					Color: confirmTextColor, FontFamily: font.Family, FontSize: font.Size, FontWeight: core.FontWeightBold,
				},
			},
		},
	})

	return core.View{
		TestID: "age-gate-screen",
		Style: core.Style{
			Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
			Background: core.RGBA(0x0b1220, 0.92), Padding: core.All(24),
			JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.View{
				TestID: "age-gate-card",
				Role:   core.RoleRegion,
				Label:  title,
				Style: core.Style{
					Width: core.Pt(500), MaxWidth: core.Pct(95),
					Background: theme.PanelBackground, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.PanelBorder,
					CornerRadius: core.Points(theme.CornerRadius + 4), Padding: core.All(24), Gap: 14,
				},
				Children: cardChildren,
			},
		},
	}
}
