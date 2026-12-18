package liveops

import (
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/consent"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultConsentManagerKey is the storage key used by Consent when no key is provided.
const DefaultConsentManagerKey = consent.DefaultConsentManagerKey

// ConsentRecordVersion is the schema version stored in the JSON consent envelope.
const ConsentRecordVersion = 1

// ErrInvalidConsentRecord is returned when a consent mutation specifies an undeclared purpose,
// an invalid ConsentChoice, or an empty source.
var ErrInvalidConsentRecord = consent.ErrInvalidConsentRecord

// Purpose is what a player's data is collected for, each consented to separately.
type Purpose = consent.Purpose

const (
	// AnalyticsPurpose covers gameplay telemetry and product analytics.
	AnalyticsPurpose Purpose = consent.AnalyticsPurpose
	// CrashPurpose covers crash diagnostics, stack traces and optional state snapshots.
	CrashPurpose Purpose = consent.CrashPurpose
	// PersonalizationPurpose covers tailored in-game offers, recommendations and content.
	PersonalizationPurpose Purpose = consent.PersonalizationPurpose
	// MarketingPurpose covers campaign attribution, promotional messaging and third-party sharing.
	MarketingPurpose Purpose = consent.MarketingPurpose
)

// Standard consent record sources recorded in ConsentRecord.Source.
const (
	// ConsentSourcePrompt records a choice made on the first-launch or policy-update prompt.
	ConsentSourcePrompt = consent.ConsentSourcePrompt
	// ConsentSourceSettings records a choice changed from the in-game privacy settings screen.
	ConsentSourceSettings = consent.ConsentSourceSettings
	// ConsentSourceDefault records a choice applied by a default or regional preset.
	ConsentSourceDefault = consent.ConsentSourceDefault
	// ConsentSourceGPC records an opt-out honoured from a browser Global Privacy Control signal.
	ConsentSourceGPC = consent.ConsentSourceGPC
	// ConsentSourceMigration records a choice migrated from a legacy Analytics consent key.
	ConsentSourceMigration = consent.ConsentSourceMigration
)

// Regime is the default a Consent applies before the player chooses: OptIn allows nothing until
// the player grants it, OptOut allows everything until the player denies it.
type Regime = consent.Regime

const (
	// OptIn denies data collection until the player explicitly grants consent (GDPR / ePrivacy default).
	OptIn Regime = consent.OptIn
	// OptOut allows data collection until the player opts out or a Global Privacy Control signal applies (CCPA / CPRA).
	OptOut Regime = consent.OptOut
)

// ConsentChoice is a player's answer for one purpose.
type ConsentChoice = consent.ConsentChoice

const (
	// UnknownChoice means the player has not answered for this purpose under the current policy.
	UnknownChoice ConsentChoice = consent.UnknownChoice
	// GrantedChoice means the player explicitly allowed this purpose.
	GrantedChoice ConsentChoice = consent.GrantedChoice
	// DeniedChoice means the player declined, revoked, or opted out of this purpose.
	DeniedChoice ConsentChoice = consent.DeniedChoice
)

// ConsentRecord is one stored answer: the choice, when it was made, the version of the privacy
// policy it was made under and where it was made, such as "prompt", "settings", "default" or "gpc".
type ConsentRecord = consent.ConsentRecord

// PurposeSpec declares one consent purpose that the game presents to players and gates features on.
type PurposeSpec = consent.PurposeSpec

// DefaultPurposes returns the four built-in consent purposes (analytics, crash, personalization
// and marketing) with default English copy, l10n keys and Global Privacy Control rules.
func DefaultPurposes() []PurposeSpec { return consent.DefaultPurposes() }

// ConsentStorage is the key-value storage a Consent keeps its records in, such as core.Storage
// adapted via CoreConsentStorage.
type ConsentStorage = consent.ConsentStorage

// CoreConsentStorage adapts a core.Storage to ConsentStorage. It returns nil for a zero core.Storage.
func CoreConsentStorage(store core.Storage) ConsentStorage { return consent.CoreConsentStorage(store) }

// ConsentOptions configures a Consent manager.
type ConsentOptions = consent.ConsentOptions

// consentEnvelope documents the JSON wire schema verified by TestConsentRecordExamplesOnFormatsPage.
type consentEnvelope struct {
	Version int                       `json:"version"`
	Records map[Purpose]ConsentRecord `json:"records"`
}

// Consent keeps a player's consent per purpose under one privacy-policy version, in a versioned
// JSON record in its storage. An answer given under another policy version counts as no answer,
// so a policy change asks again. Any corrupt or unrecognised stored payload fails closed.
type Consent = consent.Consent

// NewConsent returns the consent stored in store under key (DefaultConsentManagerKey when empty)
// for the privacy policy version policy, defaulting to regime where the player has not answered.
func NewConsent(store ConsentStorage, key, policy string, regime Regime) *Consent {
	return consent.NewConsent(store, key, policy, regime)
}

// NewConsentWithOptions creates a Consent manager from opts, loading any existing versioned JSON
// record, migrating a legacy bare Analytics consent value when present, and honouring Global
// Privacy Control when opts.GPC is true.
func NewConsentWithOptions(opts ConsentOptions) *Consent {
	return consent.NewConsentWithOptions(opts)
}
