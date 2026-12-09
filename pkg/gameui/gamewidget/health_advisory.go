package gamewidget

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// Standard NPPA mainland China health gaming advisory copy (健康游戏忠告).
const (
	// ChinaHealthAdvisoryTitle is the standard heading for the mainland China health gaming advisory splash screen.
	ChinaHealthAdvisoryTitle = "健康游戏忠告"
	// ChinaHealthAdvisoryText is the mandatory 4-line NPPA health gaming advisory text.
	ChinaHealthAdvisoryText = "抵制不良游戏，拒绝盗版游戏。\n注意自我保护，谨防受骗上当。\n适度游戏益脑，沉迷游戏伤身。\n合理安排时间，享受健康生活。"
)

// CADPAAgeRating is a China Audio-video and Digital Publishing Association (CADPA) age-appropriateness notice level (适龄提示).
type CADPAAgeRating string

const (
	// CADPAAge8Plus marks content suitable for players aged 8 and above (green badge).
	CADPAAge8Plus CADPAAgeRating = "8+"
	// CADPAAge12Plus marks content suitable for players aged 12 and above (blue badge).
	CADPAAge12Plus CADPAAgeRating = "12+"
	// CADPAAge16Plus marks content suitable for players aged 16 and above (amber badge).
	CADPAAge16Plus CADPAAgeRating = "16+"
	// CADPAAge18Plus marks content suitable for players aged 18 and above (red badge).
	CADPAAge18Plus CADPAAgeRating = "18+"
)

// HealthAdvisoryDisclosure holds optional publishing and regulatory filing metadata shown at the bottom of the mainland China splash screen.
type HealthAdvisoryDisclosure struct {
	// ApprovalNumber is the NPPA publishing approval number (文号 / 版号).
	ApprovalNumber string
	// ISBN is the game's ISBN number.
	ISBN string
	// Publisher is the licensed publishing unit (出版单位).
	Publisher string
	// CopyrightHolder is the software copyright holder (著作权人).
	CopyrightHolder string
	// FilingNumber is the MIIT APP or ICP filing number (备案号).
	FilingNumber string
}

// Lines returns the non-empty formatted disclosure lines in deterministic order.
func (d HealthAdvisoryDisclosure) Lines() []string {
	var parts []string
	if s := strings.TrimSpace(d.ApprovalNumber); s != "" {
		parts = append(parts, "批准文号："+s)
	}
	if s := strings.TrimSpace(d.ISBN); s != "" {
		parts = append(parts, "出版物号："+s)
	}
	if s := strings.TrimSpace(d.Publisher); s != "" {
		parts = append(parts, "出版单位："+s)
	}
	if s := strings.TrimSpace(d.CopyrightHolder); s != "" {
		parts = append(parts, "著作权人："+s)
	}
	if s := strings.TrimSpace(d.FilingNumber); s != "" {
		parts = append(parts, "备案号："+s)
	}
	return parts
}

// HealthAdvisoryConfig configures a mainland China HealthAdvisoryScreen splash overlay.
type HealthAdvisoryConfig struct {
	// Title overrides ChinaHealthAdvisoryTitle when non-empty.
	Title string
	// Body overrides ChinaHealthAdvisoryText when non-empty.
	Body string
	// AgeRating selects the built-in CADPA age badge (8+, 12+, 16+, or 18+). Empty omits the built-in badge unless AgeBadgeSlot is supplied.
	AgeRating CADPAAgeRating
	// AgeBadgeLabel overrides the default "适龄提示 <AgeRating>" label shown inside the built-in badge.
	AgeBadgeLabel string
	// AgeBadgeSlot, when non-nil, renders a custom age-appropriateness badge node instead of the default pill badge.
	AgeBadgeSlot func(*core.Scope) core.Node
	// Disclosure holds optional NPPA approval, ISBN, publisher, copyright holder, and filing numbers.
	Disclosure HealthAdvisoryDisclosure
	// ContinueLabel overrides the default "进入游戏" continue button label.
	ContinueLabel string
	// MinDuration is the optional minimum time before Dismiss via the Continue button is accepted; 0 allows immediate dismissal.
	MinDuration time.Duration
	// OnDismiss runs once when the screen is dismissed.
	OnDismiss func()
}

// HealthAdvisoryScreen is a reusable mainland China start/splash overlay that renders the NPPA "健康游戏忠告" text, an optional CADPA age-appropriateness badge (or custom AgeBadgeSlot), and publishing disclosures.
type HealthAdvisoryScreen struct {
	title         string
	body          string
	ageRating     CADPAAgeRating
	ageBadgeLabel string
	ageBadgeSlot  func(*core.Scope) core.Node
	disclosure    HealthAdvisoryDisclosure
	continueLabel string
	minDuration   time.Duration
	elapsed       time.Duration
	onDismiss     func()
	dismissed     bool
	shown         *core.Signal[bool]
	ready         *core.Signal[bool]
}

// NewHealthAdvisoryScreen creates a HealthAdvisoryScreen using cfg and standard Chinese defaults for any empty copy fields.
func NewHealthAdvisoryScreen(cfg HealthAdvisoryConfig) *HealthAdvisoryScreen {
	title := cfg.Title
	if title == "" {
		title = ChinaHealthAdvisoryTitle
	}
	body := cfg.Body
	if body == "" {
		body = ChinaHealthAdvisoryText
	}
	continueLabel := cfg.ContinueLabel
	if continueLabel == "" {
		continueLabel = "进入游戏"
	}
	ageBadgeLabel := cfg.AgeBadgeLabel
	if ageBadgeLabel == "" && cfg.AgeRating != "" {
		ageBadgeLabel = "适龄提示 " + string(cfg.AgeRating)
	}
	return &HealthAdvisoryScreen{
		title:         title,
		body:          body,
		ageRating:     cfg.AgeRating,
		ageBadgeLabel: ageBadgeLabel,
		ageBadgeSlot:  cfg.AgeBadgeSlot,
		disclosure:    cfg.Disclosure,
		continueLabel: continueLabel,
		minDuration:   cfg.MinDuration,
		onDismiss:     cfg.OnDismiss,
	}
}

// Visible reports whether the health advisory overlay has not been dismissed yet.
func (s *HealthAdvisoryScreen) Visible() bool { return s != nil && !s.dismissed }

// Ready reports whether the optional MinDuration has elapsed so the player can dismiss the screen.
func (s *HealthAdvisoryScreen) Ready() bool {
	return s != nil && (s.minDuration <= 0 || s.elapsed >= s.minDuration)
}

// Advance advances the screen's display timer by dt (ignored when dt <= 0).
func (s *HealthAdvisoryScreen) Advance(dt time.Duration) {
	if s == nil || dt <= 0 || s.dismissed {
		return
	}
	s.elapsed += dt
	if s.ready != nil && s.Ready() {
		s.ready.Set(true)
	}
}

// Dismiss hides the health advisory screen and calls OnDismiss once. If MinDuration has not yet elapsed, Dismiss is a no-op; use Advance first or set MinDuration to 0.
func (s *HealthAdvisoryScreen) Dismiss() {
	if s == nil || s.dismissed || !s.Ready() {
		return
	}
	s.dismissed = true
	if s.shown != nil {
		s.shown.Set(false)
	}
	if s.onDismiss != nil {
		s.onDismiss()
	}
}

// View renders the health advisory splash as a full-screen native NSGo overlay. Mount it on the start screen; it unmounts once Dismiss runs.
func (s *HealthAdvisoryScreen) View(cx *core.Scope) core.Node {
	if s == nil {
		return nil
	}
	s.shown = core.NewSignal(cx, s.Visible())
	s.ready = core.NewSignal(cx, s.Ready())
	return core.Show{
		When: s.shown.Get,
		Then: func(inner *core.Scope) core.Node { return s.overlay(inner) },
	}
}

func (s *HealthAdvisoryScreen) overlay(cx *core.Scope) core.Node {
	var children []core.Node

	if s.ageBadgeSlot != nil {
		if badge := s.ageBadgeSlot(cx); badge != nil {
			children = append(children, core.View{
				TestID:   "health-advisory-age-slot",
				Children: []core.Node{badge},
			})
		}
	} else if s.ageRating != "" {
		children = append(children, core.View{
			TestID: "health-advisory-age-badge",
			Style: core.Style{
				Background:   cadpaBadgeColor(s.ageRating),
				Padding:      core.Symmetric(6, 14),
				CornerRadius: 6,
			},
			Children: []core.Node{
				core.Text{
					TestID:  "health-advisory-age-label",
					Content: s.ageBadgeLabel,
					Style: core.Style{
						Color:      core.RGB(0xffffff),
						FontSize:   14,
						FontWeight: core.FontWeightBold,
					},
				},
			},
		})
	}

	children = append(children,
		core.Text{
			TestID:  "health-advisory-title",
			Content: s.title,
			Style: core.Style{
				Color:      core.RGB(0xffffff),
				FontSize:   26,
				FontWeight: core.FontWeightBold,
			},
		},
		core.Text{
			TestID:   "health-advisory-body",
			Content:  s.body,
			MaxLines: 6,
			Style: core.Style{
				Color:    core.RGB(0xe2e8f0),
				FontSize: 16,
			},
		},
	)

	if lines := s.disclosure.Lines(); len(lines) > 0 {
		children = append(children, core.Text{
			TestID:   "health-advisory-disclosure",
			Content:  strings.Join(lines, "  |  "),
			MaxLines: 4,
			Style: core.Style{
				Color:    core.RGB(0x94a3b8),
				FontSize: 12,
			},
		})
	}

	children = append(children, base.Button{
		TestID: "health-advisory-continue",
		Label:  s.continueLabel,
		OnPress: func(core.PressEvent) {
			s.Dismiss()
		},
		Style: core.Style{
			Padding:      core.Symmetric(12, 24),
			Background:   core.RGB(0x2563eb),
			CornerRadius: 8,
		},
		Children: []core.Node{
			core.Text{
				Content: s.continueLabel,
				Style: core.Style{
					Color:      core.RGB(0xffffff),
					FontSize:   16,
					FontWeight: core.FontWeightBold,
				},
			},
		},
	})

	return core.View{
		TestID: "health-advisory-screen",
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			Left:           core.Pt(0),
			Background:     core.RGBA(0x0f172a, 0.98),
			Padding:        core.All(24),
			Gap:            16,
			JustifyContent: core.JustifyCenter,
			AlignItems:     core.AlignCenter,
		},
		Children: children,
	}
}

func cadpaBadgeColor(rating CADPAAgeRating) core.Color {
	switch rating {
	case CADPAAge8Plus:
		return core.RGB(0x16a34a)
	case CADPAAge12Plus:
		return core.RGB(0x2563eb)
	case CADPAAge16Plus:
		return core.RGB(0xd97706)
	case CADPAAge18Plus:
		return core.RGB(0xdc2626)
	default:
		return core.RGB(0x475569)
	}
}
