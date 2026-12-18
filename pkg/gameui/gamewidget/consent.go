package gamewidget

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	liveops "github.com/nsgo-dev/nsgo-game/pkg/online/liveops/consent"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// Standard l10n message keys resolved by ConsentScreen and ConsentSettingsSection when a Catalog is provided.
const (
	// ConsentKeyTitle is the l10n key for the consent prompt title.
	ConsentKeyTitle = "privacy.consent.title"
	// ConsentKeyBody is the l10n key for the consent prompt explanation paragraph.
	ConsentKeyBody = "privacy.consent.body"
	// ConsentKeyPolicy is the l10n key for the policy version label (supports "{version}").
	ConsentKeyPolicy = "privacy.consent.policy"
	// ConsentKeyGPCNotice is the l10n key for the Global Privacy Control notice banner.
	ConsentKeyGPCNotice = "privacy.consent.gpc_notice"
	// ConsentKeyAcceptAll is the l10n key for the "Accept all" action button.
	ConsentKeyAcceptAll = "privacy.consent.accept_all"
	// ConsentKeyRejectAll is the l10n key for the "Reject all" action button.
	ConsentKeyRejectAll = "privacy.consent.reject_all"
	// ConsentKeySave is the l10n key for the "Save choices" action button.
	ConsentKeySave = "privacy.consent.save"
	// ConsentKeySaveError is the l10n key for the error banner shown when saving fails.
	ConsentKeySaveError = "privacy.consent.save_error"
	// ConsentKeySettingsTitle is the l10n key for the privacy section heading in Settings.
	ConsentKeySettingsTitle = "privacy.settings.title"
	// ConsentKeyRecorded is the l10n key for the per-purpose audit summary (supports "{time}", "{version}", "{source}").
	ConsentKeyRecorded = "privacy.settings.recorded"
	// ConsentKeyNotSet is the l10n key shown when a purpose has no stored consent record yet.
	ConsentKeyNotSet = "privacy.settings.not_set"
	// ConsentKeyStateAllowed is the l10n key for an allowed purpose toggle label.
	ConsentKeyStateAllowed = "privacy.state.allowed"
	// ConsentKeyStateDenied is the l10n key for a denied/off purpose toggle label.
	ConsentKeyStateDenied = "privacy.state.denied"
)

// ConsentText holds user-visible copy for ConsentScreen and ConsentSettingsSection.
// Empty fields are looked up in the configured l10n.Catalog first, falling back to DefaultConsentText.
type ConsentText struct {
	Title         string
	Body          string
	Policy        string
	GPCNotice     string
	AcceptAll     string
	RejectAll     string
	Save          string
	SaveError     string
	SettingsTitle string
	Recorded      string
	NotSet        string
	StateAllowed  string
	StateDenied   string
}

// DefaultConsentText returns the English default copy for ConsentScreen and ConsentSettingsSection.
func DefaultConsentText() ConsentText {
	return ConsentText{
		Title:         "Privacy preferences",
		Body:          "Choose what data this game may collect. You can update these choices anytime in Settings.",
		Policy:        "Policy {version}",
		GPCNotice:     "Global Privacy Control detected: sharing and tracking purposes are off by default.",
		AcceptAll:     "Accept all",
		RejectAll:     "Reject all",
		Save:          "Save choices",
		SaveError:     "Could not save your privacy choices. Please try again.",
		SettingsTitle: "Privacy",
		Recorded:      "Updated {time} · policy {version} · {source}",
		NotSet:        "Not yet chosen",
		StateAllowed:  "Allowed",
		StateDenied:   "Off",
	}
}

func resolveConsentString(cat *l10n.Catalog, locale, override, key, fallback string, args ...l10n.Arg) string {
	var raw string
	switch {
	case override != "":
		raw = override
	case cat != nil && key != "" && cat.Has(locale, key):
		return cat.T(locale, key, args...)
	default:
		raw = fallback
	}
	for _, a := range args {
		raw = strings.ReplaceAll(raw, "{"+a.Name+"}", stringifyArg(a.Value))
	}
	return raw
}

func stringifyArg(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func resolveConsentPurposeCopy(cat *l10n.Catalog, locale string, spec liveops.PurposeSpec) (title, desc string) {
	title = resolveConsentString(cat, locale, "", spec.TitleKey, cmp.Or(spec.Title, string(spec.Purpose)))
	desc = resolveConsentString(cat, locale, "", spec.DescriptionKey, spec.Description)
	return title, desc
}

// ConsentScreenConfig configures a ConsentScreen prompt built from a shared liveops.Consent manager.
type ConsentScreenConfig struct {
	// Consent supplies declared purposes, policy version and persistence.
	Consent *liveops.Consent
	// Catalog optionally localizes all screen labels and purpose copy through l10n.
	Catalog *l10n.Catalog
	// Locale selects the active BCP-47 locale tag in Catalog (Catalog.FallbackLocale when empty).
	Locale string
	// Text optionally overrides localized or default strings.
	Text ConsentText
	// Theme restyles the screen surface, typography, toggles and buttons. Nil uses DefaultTheme.
	Theme *Theme
	// OnComplete runs after choices are saved via AcceptAll, RejectAll, or Save.
	OnComplete func()
}

// ConsentScreen is a restylable, localized privacy consent prompt built from the purposes declared
// on a liveops.Consent manager. Mount View(cx) over the game view; it displays automatically while
// Consent.NeedsPrompt() is true and hides itself once the player saves their choices.
type ConsentScreen struct {
	consent    *liveops.Consent
	catalog    *l10n.Catalog
	locale     string
	text       ConsentText
	theme      *Theme
	onComplete func()
	draft      map[liveops.Purpose]bool
	lastErr    error
	shown      *core.Signal[bool]
	rev        *core.Signal[int]
}

// NewConsentScreen creates a ConsentScreen bound to cfg.Consent.
func NewConsentScreen(cfg ConsentScreenConfig) *ConsentScreen {
	s := &ConsentScreen{
		consent:    cfg.Consent,
		catalog:    cfg.Catalog,
		locale:     cfg.Locale,
		text:       cfg.Text,
		theme:      cfg.Theme,
		onComplete: cfg.OnComplete,
		draft:      map[liveops.Purpose]bool{},
	}
	s.syncDraftFromConsent()
	return s
}

func (s *ConsentScreen) syncDraftFromConsent() {
	if s == nil || s.consent == nil {
		return
	}
	for _, spec := range s.consent.Purposes() {
		s.draft[spec.Purpose] = s.consent.Allowed(spec.Purpose)
	}
}

func (s *ConsentScreen) bumpRev() {
	if s != nil && s.rev != nil {
		s.rev.Set(s.rev.Get() + 1)
	}
}

// Required reports whether the underlying Consent manager requires the player to answer.
func (s *ConsentScreen) Required() bool {
	return s != nil && s.consent != nil && s.consent.NeedsPrompt()
}

// Open refreshes draft toggles from the Consent manager and displays the consent screen.
func (s *ConsentScreen) Open() {
	if s == nil {
		return
	}
	s.lastErr = nil
	s.syncDraftFromConsent()
	if s.shown != nil {
		s.shown.Set(true)
	}
	s.bumpRev()
}

// Close hides the consent screen without recording new choices.
func (s *ConsentScreen) Close() {
	if s == nil {
		return
	}
	if s.shown != nil {
		s.shown.Set(false)
	}
}

// Draft returns the pending toggle state for purpose p in the consent screen.
func (s *ConsentScreen) Draft(p liveops.Purpose) bool {
	if s == nil {
		return false
	}
	if s.consent != nil && s.consent.ChildRestricted(p) {
		return false
	}
	return s.draft[p]
}

// SetDraft sets the pending toggle state for purpose p without saving until Save is called.
// Child-restricted purposes stay off while Consent is in child mode.
func (s *ConsentScreen) SetDraft(p liveops.Purpose, allowed bool) {
	if s == nil {
		return
	}
	if allowed && s.consent != nil && s.consent.ChildRestricted(p) {
		allowed = false
	}
	s.draft[p] = allowed
	s.lastErr = nil
	s.bumpRev()
}

// Toggle flips the pending toggle state for purpose p and returns its new value.
// Child-restricted purposes stay off while Consent is in child mode.
func (s *ConsentScreen) Toggle(p liveops.Purpose) bool {
	if s == nil {
		return false
	}
	if s.consent != nil && s.consent.ChildRestricted(p) {
		s.draft[p] = false
		s.bumpRev()
		return false
	}
	next := !s.draft[p]
	s.draft[p] = next
	s.lastErr = nil
	s.bumpRev()
	return next
}

// Err returns the last save error encountered by AcceptAll, RejectAll, or Save.
func (s *ConsentScreen) Err() error {
	if s == nil {
		return nil
	}
	return s.lastErr
}

// AcceptAll grants every declared purpose permitted by the current age/child mode with ConsentSourcePrompt
// (recording DeniedChoice for child-restricted purposes when child mode is active) and closes the screen on success.
func (s *ConsentScreen) AcceptAll() error {
	if s == nil || s.consent == nil {
		return nil
	}
	var err error
	if s.consent.ChildMode() {
		purposes := s.consent.Purposes()
		choices := make(map[liveops.Purpose]liveops.ConsentChoice, len(purposes))
		for _, spec := range purposes {
			if s.consent.ChildRestricted(spec.Purpose) {
				choices[spec.Purpose] = liveops.DeniedChoice
			} else {
				choices[spec.Purpose] = liveops.GrantedChoice
			}
		}
		err = s.consent.SetAll(choices, liveops.ConsentSourcePrompt)
	} else {
		err = s.consent.GrantAll(liveops.ConsentSourcePrompt)
	}
	if err != nil {
		s.lastErr = err
		s.bumpRev()
		return err
	}
	s.syncDraftFromConsent()
	s.finishSuccess()
	return nil
}

// RejectAll denies every declared purpose with ConsentSourcePrompt and closes the screen on success.
func (s *ConsentScreen) RejectAll() error {
	if s == nil || s.consent == nil {
		return nil
	}
	if err := s.consent.DenyAll(liveops.ConsentSourcePrompt); err != nil {
		s.lastErr = err
		s.bumpRev()
		return err
	}
	s.syncDraftFromConsent()
	s.finishSuccess()
	return nil
}

// Save persists every declared purpose's pending draft toggle with ConsentSourcePrompt and closes the screen on success.
func (s *ConsentScreen) Save() error {
	if s == nil || s.consent == nil {
		return nil
	}
	purposes := s.consent.Purposes()
	choices := make(map[liveops.Purpose]liveops.ConsentChoice, len(purposes))
	for _, spec := range purposes {
		if s.draft[spec.Purpose] && !s.consent.ChildRestricted(spec.Purpose) {
			choices[spec.Purpose] = liveops.GrantedChoice
		} else {
			choices[spec.Purpose] = liveops.DeniedChoice
		}
	}
	if err := s.consent.SetAll(choices, liveops.ConsentSourcePrompt); err != nil {
		s.lastErr = err
		s.bumpRev()
		return err
	}
	s.finishSuccess()
	return nil
}

func (s *ConsentScreen) finishSuccess() {
	s.lastErr = nil
	if s.shown != nil {
		s.shown.Set(false)
	}
	s.bumpRev()
	if s.onComplete != nil {
		s.onComplete()
	}
}

// View renders the consent screen as a native NSGo overlay when required or opened.
func (s *ConsentScreen) View(cx *core.Scope) core.Node {
	if s == nil || s.consent == nil {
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

func (s *ConsentScreen) overlay() core.Node {
	theme := resolveTheme(s.theme)
	font := resolveFont(core.Font{}, theme.Font, theme.TextScale)
	def := DefaultConsentText()

	title := resolveConsentString(s.catalog, s.locale, s.text.Title, ConsentKeyTitle, def.Title)
	body := resolveConsentString(s.catalog, s.locale, s.text.Body, ConsentKeyBody, def.Body)
	policy := s.consent.Policy()
	policyLabel := ""
	if policy != "" {
		policyLabel = resolveConsentString(s.catalog, s.locale, s.text.Policy, ConsentKeyPolicy, def.Policy, l10n.Param("version", policy))
	}
	acceptText := resolveConsentString(s.catalog, s.locale, s.text.AcceptAll, ConsentKeyAcceptAll, def.AcceptAll)
	rejectText := resolveConsentString(s.catalog, s.locale, s.text.RejectAll, ConsentKeyRejectAll, def.RejectAll)
	saveText := resolveConsentString(s.catalog, s.locale, s.text.Save, ConsentKeySave, def.Save)
	allowedText := resolveConsentString(s.catalog, s.locale, s.text.StateAllowed, ConsentKeyStateAllowed, def.StateAllowed)
	deniedText := resolveConsentString(s.catalog, s.locale, s.text.StateDenied, ConsentKeyStateDenied, def.StateDenied)

	headerChildren := []core.Node{
		core.Text{
			TestID:  "consent-screen-title",
			Content: title,
			Style: core.Style{
				Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 1.35, FontWeight: core.FontWeightBold,
			},
		},
	}
	if policyLabel != "" {
		headerChildren = append(headerChildren, core.Text{
			TestID:  "consent-screen-policy",
			Content: policyLabel,
			Style: core.Style{
				Color: theme.MutedText, FontFamily: font.Family, FontSize: font.Size * 0.85,
				Padding: core.Symmetric(3, 8), Background: theme.Background,
				BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.PanelBorder,
				CornerRadius: core.Points(theme.CornerRadius),
			},
		})
	}

	cardChildren := []core.Node{
		core.View{
			Style: core.Style{
				AlignItems: core.AlignStart,
				Width:      core.Pct(100), Gap: 6,
			},
			Children: headerChildren,
		},
		core.Text{
			TestID:   "consent-screen-body",
			Content:  body,
			MaxLines: 4,
			Style: core.Style{
				Color: theme.MutedText, FontFamily: font.Family, FontSize: font.Size * 0.95, Width: core.Pct(100),
			},
		},
	}

	if s.consent.GPCActive() {
		gpcText := resolveConsentString(s.catalog, s.locale, s.text.GPCNotice, ConsentKeyGPCNotice, def.GPCNotice)
		cardChildren = append(cardChildren, core.View{
			TestID: "consent-screen-gpc",
			Style: core.Style{
				Width: core.Pct(100), Padding: core.Symmetric(8, 12),
				Background: core.RGBA(0x38bdf8, 0.14), BorderWidth: core.Points(1), BorderColor: theme.Accent,
				CornerRadius: core.Points(theme.CornerRadius),
			},
			Children: []core.Node{
				core.Text{
					Content:  gpcText,
					MaxLines: 3,
					Style:    core.Style{Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 0.85},
				},
			},
		})
	}

	for _, spec := range s.consent.Purposes() {
		p := spec.Purpose
		pTitle, pDesc := resolveConsentPurposeCopy(s.catalog, s.locale, spec)
		checked := s.draft[p] && !s.consent.ChildRestricted(p)
		stateLabel := deniedText
		toggleBg := theme.Background
		toggleBorder := theme.Border
		toggleTextColor := theme.MutedText
		if checked {
			stateLabel = allowedText
			toggleBg = theme.Accent
			toggleBorder = theme.Accent
			toggleTextColor = core.RGB(0x0b1220)
		}

		labelChildren := []core.Node{
			core.Text{
				Content: pTitle,
				Style: core.Style{
					Color: theme.Text, FontFamily: font.Family, FontSize: font.Size, FontWeight: core.FontWeightBold,
				},
			},
		}
		if pDesc != "" {
			labelChildren = append(labelChildren, core.Text{
				Content:  pDesc,
				MaxLines: 3,
				Style:    core.Style{Color: theme.MutedText, FontFamily: font.Family, FontSize: font.Size * 0.85},
			})
		}

		cardChildren = append(cardChildren, core.View{
			TestID: "consent-row-" + string(p),
			Style: core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween,
				Width: core.Pct(100), Padding: core.Symmetric(10, 12), Gap: 12,
				Background: theme.Background, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.PanelBorder,
				CornerRadius: core.Points(theme.CornerRadius),
			},
			Children: []core.Node{
				core.View{
					Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 3},
					Children: labelChildren,
				},
				base.Button{
					TestID:  "consent-purpose-" + string(p),
					Label:   pTitle + ": " + stateLabel,
					OnPress: func(core.PressEvent) { s.Toggle(p) },
					Style: core.Style{
						MinWidth: core.Pt(92), AlignItems: core.AlignCenter,
						Padding: core.Symmetric(7, 14), Background: toggleBg,
						BorderWidth: core.Points(theme.BorderWidth), BorderColor: toggleBorder,
						CornerRadius: core.Points(theme.CornerRadius),
					},
					Children: []core.Node{
						core.Text{
							Content: stateLabel,
							Style: core.Style{
								Color: toggleTextColor, FontFamily: font.Family, FontSize: font.Size * 0.9, FontWeight: core.FontWeightBold,
							},
						},
					},
				},
			},
		})
	}

	if s.lastErr != nil {
		errText := resolveConsentString(s.catalog, s.locale, s.text.SaveError, ConsentKeySaveError, def.SaveError)
		cardChildren = append(cardChildren, core.Text{
			TestID:  "consent-screen-error",
			Content: errText,
			Role:    core.RoleAlert,
			Style:   core.Style{Color: core.RGB(0xf87171), FontFamily: font.Family, FontSize: font.Size * 0.9},
		})
	}

	cardChildren = append(cardChildren, core.View{
		Style: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween,
			Width: core.Pct(100), Gap: 10,
		},
		Children: []core.Node{
			base.Button{
				TestID:  "consent-reject-all",
				Label:   rejectText,
				OnPress: func(core.PressEvent) { _ = s.RejectAll() },
				Style: core.Style{
					FlexGrow: 1, FlexBasis: core.Pt(0), Padding: core.Symmetric(10, 14),
					Background: theme.Background, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Border,
					CornerRadius: core.Points(theme.CornerRadius), AlignItems: core.AlignCenter,
				},
				Children: []core.Node{
					core.Text{
						Content: rejectText,
						Style:   core.Style{Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 0.95, FontWeight: core.FontWeightBold},
					},
				},
			},
			base.Button{
				TestID:  "consent-save",
				Label:   saveText,
				OnPress: func(core.PressEvent) { _ = s.Save() },
				Style: core.Style{
					FlexGrow: 1, FlexBasis: core.Pt(0), Padding: core.Symmetric(10, 14),
					Background: theme.Hover, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Accent,
					CornerRadius: core.Points(theme.CornerRadius), AlignItems: core.AlignCenter,
				},
				Children: []core.Node{
					core.Text{
						Content: saveText,
						Style:   core.Style{Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 0.95, FontWeight: core.FontWeightBold},
					},
				},
			},
			base.Button{
				TestID:  "consent-accept-all",
				Label:   acceptText,
				OnPress: func(core.PressEvent) { _ = s.AcceptAll() },
				Style: core.Style{
					FlexGrow: 1, FlexBasis: core.Pt(0), Padding: core.Symmetric(10, 14),
					Background: theme.Accent, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.Accent,
					CornerRadius: core.Points(theme.CornerRadius), AlignItems: core.AlignCenter,
				},
				Children: []core.Node{
					core.Text{
						Content: acceptText,
						Style:   core.Style{Color: core.RGB(0x0b1220), FontFamily: font.Family, FontSize: font.Size * 0.95, FontWeight: core.FontWeightBold},
					},
				},
			},
		},
	})

	return core.View{
		TestID: "consent-screen",
		Style: core.Style{
			Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
			Background: core.RGBA(0x0b1220, 0.92), Padding: core.All(24),
			JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.View{
				TestID: "consent-screen-card",
				Role:   core.RoleRegion,
				Label:  title,
				Style: core.Style{
					Width: core.Pt(560), MaxWidth: core.Pct(95),
					Background: theme.PanelBackground, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.PanelBorder,
					CornerRadius: core.Points(theme.CornerRadius + 4), Padding: core.All(24), Gap: 12,
				},
				Children: cardChildren,
			},
		},
	}
}

// ConsentSettingsConfig configures a ConsentSettingsSection built from a shared liveops.Consent manager.
type ConsentSettingsConfig struct {
	// Consent supplies declared purposes, stored records and persistence.
	Consent *liveops.Consent
	// Catalog optionally localizes all headings, record captions and purpose descriptions through l10n.
	Catalog *l10n.Catalog
	// Locale selects the active BCP-47 locale tag in Catalog.
	Locale string
	// Text optionally overrides localized or default strings.
	Text ConsentText
	// Theme restyles the section. Nil uses DefaultTheme.
	Theme *Theme
	// OnChange runs after a purpose choice is saved with ConsentSourceSettings.
	OnChange func(liveops.Purpose, liveops.ConsentChoice)
}

// ConsentSettingsSection renders a privacy settings section built from a liveops.Consent manager's
// declared purposes. Every toggle updates Consent with ConsentSourceSettings and displays the stored
// timestamp, policy version and source of the player's last answer.
type ConsentSettingsSection struct {
	consent  *liveops.Consent
	catalog  *l10n.Catalog
	locale   string
	text     ConsentText
	theme    *Theme
	onChange func(liveops.Purpose, liveops.ConsentChoice)
	lastErr  error
	rev      *core.Signal[int]
}

// NewConsentSettingsSection creates a ConsentSettingsSection bound to cfg.Consent.
func NewConsentSettingsSection(cfg ConsentSettingsConfig) *ConsentSettingsSection {
	return &ConsentSettingsSection{
		consent:  cfg.Consent,
		catalog:  cfg.Catalog,
		locale:   cfg.Locale,
		text:     cfg.Text,
		theme:    cfg.Theme,
		onChange: cfg.OnChange,
	}
}

func (s *ConsentSettingsSection) bumpRev() {
	if s != nil && s.rev != nil {
		s.rev.Set(s.rev.Get() + 1)
	}
}

// Err returns the last save error encountered by SetAllowed or Toggle.
func (s *ConsentSettingsSection) Err() error {
	if s == nil {
		return nil
	}
	return s.lastErr
}

// SetAllowed records GrantedChoice or DeniedChoice for purpose p using ConsentSourceSettings.
func (s *ConsentSettingsSection) SetAllowed(p liveops.Purpose, allowed bool) error {
	if s == nil || s.consent == nil {
		return nil
	}
	choice := liveops.DeniedChoice
	if allowed {
		choice = liveops.GrantedChoice
	}
	if err := s.consent.Set(p, choice, liveops.ConsentSourceSettings); err != nil {
		s.lastErr = err
		s.bumpRev()
		return err
	}
	s.lastErr = nil
	s.bumpRev()
	if s.onChange != nil {
		s.onChange(p, choice)
	}
	return nil
}

// Toggle flips the current Allowed state of purpose p and saves it using ConsentSourceSettings.
func (s *ConsentSettingsSection) Toggle(p liveops.Purpose) error {
	if s == nil || s.consent == nil {
		return nil
	}
	return s.SetAllowed(p, !s.consent.Allowed(p))
}

// View renders the privacy settings section as an embeddable native NSGo node.
func (s *ConsentSettingsSection) View(cx *core.Scope) core.Node {
	if s == nil || s.consent == nil {
		return core.View{}
	}
	s.rev = core.NewSignal(cx, 0)
	unsub := s.consent.OnChange(func(liveops.Purpose, liveops.ConsentChoice) {
		s.bumpRev()
	})
	cx.Cleanup(unsub)
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = s.rev.Get()
		return s.sectionNode()
	})
}

func (s *ConsentSettingsSection) sectionNode() core.Node {
	theme := resolveTheme(s.theme)
	font := resolveFont(core.Font{}, theme.Font, theme.TextScale)
	def := DefaultConsentText()

	heading := resolveConsentString(s.catalog, s.locale, s.text.SettingsTitle, ConsentKeySettingsTitle, def.SettingsTitle)
	allowedText := resolveConsentString(s.catalog, s.locale, s.text.StateAllowed, ConsentKeyStateAllowed, def.StateAllowed)
	deniedText := resolveConsentString(s.catalog, s.locale, s.text.StateDenied, ConsentKeyStateDenied, def.StateDenied)
	notSetText := resolveConsentString(s.catalog, s.locale, s.text.NotSet, ConsentKeyNotSet, def.NotSet)

	children := []core.Node{
		core.Text{
			TestID:  "consent-settings-title",
			Content: heading,
			Style: core.Style{
				Color: theme.Text, FontFamily: font.Family, FontSize: font.Size * 1.2, FontWeight: core.FontWeightBold,
			},
		},
	}

	for _, spec := range s.consent.Purposes() {
		p := spec.Purpose
		pTitle, pDesc := resolveConsentPurposeCopy(s.catalog, s.locale, spec)
		allowed := s.consent.Allowed(p)
		stateLabel := deniedText
		toggleBg := theme.Background
		toggleBorder := theme.Border
		toggleTextColor := theme.MutedText
		if allowed {
			stateLabel = allowedText
			toggleBg = theme.Accent
			toggleBorder = theme.Accent
			toggleTextColor = core.RGB(0x0b1220)
		}

		recordSummary := notSetText
		if rec, ok := s.consent.Record(p); ok {
			ts := ""
			if !rec.At.IsZero() {
				ts = rec.At.UTC().Format("2006-01-02 15:04 UTC")
			}
			recordSummary = resolveConsentString(
				s.catalog, s.locale, s.text.Recorded, ConsentKeyRecorded, def.Recorded,
				l10n.Param("time", ts),
				l10n.Param("version", rec.Policy),
				l10n.Param("source", rec.Source),
			)
		}

		infoChildren := []core.Node{
			core.Text{
				Content: pTitle,
				Style:   core.Style{Color: theme.Text, FontFamily: font.Family, FontSize: font.Size, FontWeight: core.FontWeightBold},
			},
		}
		if pDesc != "" {
			infoChildren = append(infoChildren, core.Text{
				Content:  pDesc,
				MaxLines: 2,
				Style:    core.Style{Color: theme.MutedText, FontFamily: font.Family, FontSize: font.Size * 0.85},
			})
		}
		infoChildren = append(infoChildren, core.Text{
			TestID:  "consent-settings-record-" + string(p),
			Content: recordSummary,
			Style:   core.Style{Color: theme.MutedText, FontFamily: font.Family, FontSize: font.Size * 0.8},
		})

		children = append(children, core.View{
			TestID: "consent-settings-row-" + string(p),
			Style: core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween,
				Width: core.Pct(100), Padding: core.Symmetric(10, 12), Gap: 12,
				Background: theme.Background, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.PanelBorder,
				CornerRadius: core.Points(theme.CornerRadius),
			},
			Children: []core.Node{
				core.View{
					Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 2},
					Children: infoChildren,
				},
				base.Button{
					TestID:  "consent-settings-" + string(p),
					Label:   pTitle + ": " + stateLabel,
					OnPress: func(core.PressEvent) { _ = s.Toggle(p) },
					Style: core.Style{
						MinWidth: core.Pt(92), AlignItems: core.AlignCenter,
						Padding: core.Symmetric(7, 14), Background: toggleBg,
						BorderWidth: core.Points(theme.BorderWidth), BorderColor: toggleBorder,
						CornerRadius: core.Points(theme.CornerRadius),
					},
					Children: []core.Node{
						core.Text{
							Content: stateLabel,
							Style: core.Style{
								Color: toggleTextColor, FontFamily: font.Family, FontSize: font.Size * 0.9, FontWeight: core.FontWeightBold,
							},
						},
					},
				},
			},
		})
	}

	if s.lastErr != nil {
		errText := resolveConsentString(s.catalog, s.locale, s.text.SaveError, ConsentKeySaveError, def.SaveError)
		children = append(children, core.Text{
			TestID:  "consent-settings-error",
			Content: errText,
			Role:    core.RoleAlert,
			Style:   core.Style{Color: core.RGB(0xf87171), FontFamily: font.Family, FontSize: font.Size * 0.9},
		})
	}

	return core.View{
		TestID: "consent-settings-section",
		Role:   core.RoleRegion,
		Label:  heading,
		Style: core.Style{
			Width: core.Pct(100), Padding: core.All(16), Gap: 10,
			Background: theme.PanelBackground, BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.PanelBorder,
			CornerRadius: core.Points(theme.CornerRadius),
		},
		Children: children,
	}
}

// Widgets builds an embeddable in-canvas gameui VBox with a heading label and a Toggle switch
// for every declared purpose, for canvas-only settings screens.
func (s *ConsentSettingsSection) Widgets() *VBox {
	if s == nil || s.consent == nil {
		return &VBox{}
	}
	def := DefaultConsentText()
	heading := resolveConsentString(s.catalog, s.locale, s.text.SettingsTitle, ConsentKeySettingsTitle, def.SettingsTitle)
	children := []Widget{
		&Label{Text: heading, Height: 28},
	}
	for _, spec := range s.consent.Purposes() {
		p := spec.Purpose
		pTitle, _ := resolveConsentPurposeCopy(s.catalog, s.locale, spec)
		toggle := &Toggle{
			Label:   pTitle,
			Checked: s.consent.Allowed(p),
			Style:   ToggleSwitch,
			Height:  36,
		}
		toggle.OnChange = func(checked bool) {
			if err := s.SetAllowed(p, checked); err != nil {
				toggle.Checked = s.consent.Allowed(p)
			}
		}
		children = append(children, toggle)
	}
	return &VBox{
		Spacing:  8,
		Padding:  core.All(12),
		Children: children,
	}
}
