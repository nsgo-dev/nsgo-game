package liveops

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/consent"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// DefaultAgeGateKey is the storage key used by AgeGate when no key is provided.
	DefaultAgeGateKey = consent.DefaultAgeGateKey
	// AgeRecordVersion is the schema version stored in the JSON age-gate record.
	AgeRecordVersion = 1
	// DefaultConsentAge is the US COPPA / UK baseline digital-consent age (13).
	DefaultConsentAge = consent.DefaultConsentAge
	// DefaultMinorAge is the conservative age threshold (18, requiring Adult) used when no
	// explicit ConsentAge or known Region is configured.
	DefaultMinorAge = consent.DefaultMinorAge
)

// ageGateEnvelope documents the JSON wire schema verified by TestAgeRecordExamplesOnFormatsPage.
type ageGateEnvelope struct {
	Version int       `json:"version"`
	Band    AgeBand   `json:"band"`
	AskedAt time.Time `json:"asked_at"`
}

// Sentinel errors returned by age-gate, child-mode and parental-gate checks.
var (
	// ErrInvalidAgeBand is returned when an unknown AgeBand value is passed to SetBand.
	ErrInvalidAgeBand = consent.ErrInvalidAgeBand
	// ErrInvalidBirthDate is returned when SetBirthDate or AgeBandForBirthDate receives an impossible or future date.
	ErrInvalidBirthDate = consent.ErrInvalidBirthDate
	// ErrChildModeRestricted is returned when a feature (such as analytics, email account registration
	// or granting restricted consent purposes) is refused because child mode is active.
	ErrChildModeRestricted = consent.ErrChildModeRestricted
	// ErrParentalGateRequired is returned by Purchases.Buy and Purchases.BuyOffer when child mode is active
	// and no ParentalGate callback is configured.
	ErrParentalGateRequired = consent.ErrParentalGateRequired
	// ErrParentalGateFailed is returned by Purchases.Buy and Purchases.BuyOffer when the parental gate
	// challenge is cancelled or failed.
	ErrParentalGateFailed = consent.ErrParentalGateFailed
)

// AgeBand is the age group a player declares to an AgeGate; it never records a date of birth.
type AgeBand = consent.AgeBand

const (
	// Under13 is the band for players under 13 years old.
	Under13 = consent.Under13
	// Age13To15 is the band for players aged 13 through 15.
	Age13To15 = consent.Age13To15
	// Age16To17 is the band for players aged 16 through 17.
	Age16To17 = consent.Age16To17
	// Adult is the band for players aged 18 or older.
	Adult = consent.Adult
)

// AgeBandForAge maps a whole-year age in years to its AgeBand.
func AgeBandForAge(age int) AgeBand { return consent.AgeBandForAge(age) }

// AgeBandForBirthDate derives an AgeBand from a birth date relative to now without retaining the date.
func AgeBandForBirthDate(year int, month time.Month, day int, now time.Time) (AgeBand, error) {
	return consent.AgeBandForBirthDate(year, month, day, now)
}

// DefaultRegionConsentAges returns a copy of the built-in per-region digital consent ages.
func DefaultRegionConsentAges() map[string]int { return consent.DefaultRegionConsentAges() }

// ConsentAgeForRegion returns the digital consent age for an ISO 3166-1 alpha-2 region code.
func ConsentAgeForRegion(region string, overrides map[string]int) int {
	return consent.ConsentAgeForRegion(region, overrides)
}

// PlatformAgeSignalSource identifies the OS or store API that produced a PlatformAgeSignal.
type PlatformAgeSignalSource = consent.PlatformAgeSignalSource

const (
	// PlatformAgeSignalNone indicates no platform age signal source.
	PlatformAgeSignalNone = consent.PlatformAgeSignalNone
	// PlatformAgeSignalApple identifies Apple's Declared Age Range API.
	PlatformAgeSignalApple = consent.PlatformAgeSignalApple
	// PlatformAgeSignalGooglePlay identifies Google Play's Age Signals API.
	PlatformAgeSignalGooglePlay = consent.PlatformAgeSignalGooglePlay
	// PlatformAgeSignalCustom identifies a custom host-provided age signal.
	PlatformAgeSignalCustom = consent.PlatformAgeSignalCustom
)

// PlatformAgeSignal carries an age range reported by a platform API.
type PlatformAgeSignal = consent.PlatformAgeSignal

// ParentalGateFunc runs an adult-check challenge and calls done with whether it passed.
type ParentalGateFunc = consent.ParentalGateFunc

// AgeRecord is the persisted age-band record stored by an AgeGate.
type AgeRecord = consent.AgeRecord

// AgeStorage is the key-value storage an AgeGate keeps its record in.
type AgeStorage = consent.AgeStorage

// CoreAgeStorage adapts a core.Storage to AgeStorage. It returns nil for a zero core.Storage.
func CoreAgeStorage(store core.Storage) AgeStorage { return consent.CoreAgeStorage(store) }

// AgeGateOptions configures an AgeGate.
type AgeGateOptions = consent.AgeGateOptions

// AgeGate tracks a player's age band and child-mode state in versioned JSON storage.
type AgeGate = consent.AgeGate

// NewAgeGate creates an AgeGate backed by storage under key (DefaultAgeGateKey when empty).
func NewAgeGate(storage AgeStorage, key string) *AgeGate {
	return consent.NewAgeGate(storage, key)
}

// NewAgeGateWithOptions creates an AgeGate from opts.
func NewAgeGateWithOptions(opts AgeGateOptions) *AgeGate {
	return consent.NewAgeGateWithOptions(opts)
}

// OpenURL opens external URL u through cx.OpenURL, requiring parentalGate when child mode is active.
func OpenURL(cx *core.Scope, u string, ageGate *AgeGate, parentalGate ParentalGateFunc, done func(opened bool)) {
	consent.OpenURL(cx, u, ageGate, parentalGate, done)
}
