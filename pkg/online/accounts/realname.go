package accounts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
)

// RealNameStatus is the state of an account's mainland China real-name verification.
type RealNameStatus string

const (
	// RealNameUnverified indicates the account has not completed real-name verification.
	RealNameUnverified RealNameStatus = ""
	// RealNamePending indicates verification was submitted and is awaiting authority confirmation.
	RealNamePending RealNameStatus = "pending"
	// RealNameVerified indicates the account's real-name verification succeeded.
	RealNameVerified RealNameStatus = "verified"
	// RealNameFailed indicates the account's real-name verification failed.
	RealNameFailed RealNameStatus = "failed"
)

const (
	// maxRealNameBytes bounds a submitted legal name before calling the verifier.
	maxRealNameBytes = 128
	// maxRealNamePIBytes bounds a pseudonymized authority identifier persisted in the store.
	maxRealNamePIBytes = 128
)

var (
	// ErrInvalidRealName reports a missing/malformed legal name or an invalid 18-digit Resident ID number. It never echoes the submitted name or ID.
	ErrInvalidRealName = errors.New("accounts: invalid real name or resident identity number")
	// ErrRealNameDisabled reports a real-name verification call on a service configured without a RealNameVerifier or a RealNameStore.
	ErrRealNameDisabled = errors.New("accounts: real-name verification is not configured")
	// ErrRealNameRequired reports a sign-in or refresh refused because real-name verification is required and no guest trial is available.
	ErrRealNameRequired = errors.New("accounts: real-name verification required")
	// ErrPlayWindowClosed reports a minor's refresh refused outside the statutory 20:00-21:00 Beijing-time play window. Returned as *PlayWindowError.
	ErrPlayWindowClosed = errors.New("accounts: minor play window is closed")
	// ErrGuestTrialExpired reports an unverified player's refresh refused after their guest trial window ended.
	ErrGuestTrialExpired = errors.New("accounts: guest trial expired")
	// ErrSpendCapExceeded reports a purchase that exceeds the player's statutory per-payment or monthly spending cap.
	ErrSpendCapExceeded = errors.New("accounts: spending cap exceeded")
	// ErrPaymentNotAllowed reports a purchase attempt by an unverified player or a minor under 8.
	ErrPaymentNotAllowed = errors.New("accounts: payments are not allowed for unverified or under-8 players")
	// ErrInvalidSpendAmount reports a non-positive spend amount in fen.
	ErrInvalidSpendAmount = errors.New("accounts: spend amount must be positive")
)

// PlayWindowError is returned when a minor's Refresh is refused outside the allowed Beijing-time play window. errors.Is(err, ErrPlayWindowClosed) reports it.
type PlayWindowError struct {
	// Until is the next boundary when the play window state may change (the start of today's window or the next midnight CST).
	Until time.Time
}

// Error implements error.
func (e *PlayWindowError) Error() string {
	if e.Until.IsZero() {
		return ErrPlayWindowClosed.Error()
	}
	return fmt.Sprintf("%v until %s", ErrPlayWindowClosed, e.Until.Format(time.RFC3339))
}

// Is reports whether target is ErrPlayWindowClosed.
func (e *PlayWindowError) Is(target error) bool { return target == ErrPlayWindowClosed }

// RealName holds an account's real-name verification metadata. It never stores the player's plaintext legal name or Resident ID number—only verification status, birth year and month (for age-band calculation), the pseudonymized authority identifier PI (excluded from player-facing JSON), and the verification timestamp.
type RealName struct {
	// Status is RealNamePending, RealNameVerified, or RealNameFailed.
	Status RealNameStatus `json:"status"`
	// BirthYear is the player's 4-digit birth year, 0 when unknown.
	BirthYear int `json:"birthYear,omitempty"`
	// BirthMonth is the player's birth month (1-12), 0 when unknown.
	BirthMonth int `json:"birthMonth,omitempty"`
	// PI is the pseudonymized identifier issued by the verification authority (such as NPPA's pi). Excluded from player-facing JSON and data exports.
	PI string `json:"-"`
	// VerifiedAt is when the verification status was recorded, to the millisecond.
	VerifiedAt time.Time `json:"verifiedAt,omitempty"`
}

// RealNameResult is the outcome returned by a RealNameVerifier.
type RealNameResult struct {
	// Status is RealNameVerified, RealNamePending, or RealNameFailed.
	Status RealNameStatus
	// PI is the pseudonymized identifier issued by the authority (required when Status is RealNameVerified).
	PI string
}

// RealNameVerifier verifies a player's legal name and 18-digit Resident ID against an authority such as NPPA. Implementations must never log or include the name or ID number in returned errors.
type RealNameVerifier interface {
	VerifyRealName(ctx context.Context, accountID, realName, idNumber string) (RealNameResult, error)
}

// RealNameVerifierFunc adapts a function to RealNameVerifier.
type RealNameVerifierFunc func(ctx context.Context, accountID, realName, idNumber string) (RealNameResult, error)

// VerifyRealName calls f.
func (f RealNameVerifierFunc) VerifyRealName(ctx context.Context, accountID, realName, idNumber string) (RealNameResult, error) {
	return f(ctx, accountID, realName, idNumber)
}

// RealNameQueryer is an optional interface implemented by RealNameVerifiers that can poll pending verifications (such as NPPA /authentication/query).
type RealNameQueryer interface {
	QueryRealName(ctx context.Context, accountID string) (RealNameResult, error)
}

// BehaviorEventKind identifies a sign-in or sign-out compliance event.
type BehaviorEventKind int

const (
	// BehaviorLogout indicates a session sign-out.
	BehaviorLogout BehaviorEventKind = 0
	// BehaviorLogin indicates a session sign-in.
	BehaviorLogin BehaviorEventKind = 1
)

// BehaviorEvent is one sign-in or sign-out event handed to Options.BehaviorReporter. It carries only the non-secret session ID, account ID, timestamp, and pseudonymized PI—never session secrets, legal names, or Resident IDs.
type BehaviorEvent struct {
	SessionID string
	AccountID string
	Kind      BehaviorEventKind
	At        time.Time
	Verified  bool
	PI        string
}

// BehaviorReporter records sign-in and sign-out events for anti-addiction compliance (for example, enqueuing into nppa.BatchReporter).
type BehaviorReporter interface {
	ReportBehavior(ctx context.Context, event BehaviorEvent) error
}

// BehaviorReporterFunc adapts a function to BehaviorReporter.
type BehaviorReporterFunc func(ctx context.Context, event BehaviorEvent) error

// ReportBehavior calls f.
func (f BehaviorReporterFunc) ReportBehavior(ctx context.Context, event BehaviorEvent) error {
	return f(ctx, event)
}

// RealNameStore is an optional extension of Store implemented by MemoryStore and sqlstore.Store (SQLite and Postgres) to persist real-name verification metadata and atomically enforce monthly minor spending totals in fen.
type RealNameStore interface {
	// SetRealName replaces an account's real-name verification metadata (nil clears it). Returns ErrNotFound when the account does not exist.
	SetRealName(ctx context.Context, id string, rn *RealName) error
	// CheckAndRecordSpend atomically checks that amountFen does not exceed perPaymentCapFen (when > 0) and that currentMonthlyFen + amountFen does not exceed perMonthCapFen (when > 0), then increments the account's monthly total for month ("YYYY-MM" CST) and returns the new total. Returns ErrNotFound when the account does not exist, ErrInvalidSpendAmount when amountFen <= 0, and ErrSpendCapExceeded when a cap is exceeded without modifying stored totals.
	CheckAndRecordSpend(ctx context.Context, id, month string, amountFen, perPaymentCapFen, perMonthCapFen int64) (int64, error)
	// MonthlySpend returns the recorded spend total in fen for account id in month ("YYYY-MM" CST), or 0 if none. Returns ErrNotFound when the account does not exist.
	MonthlySpend(ctx context.Context, id, month string) (int64, error)
}

// AntiAddictionPolicy configures mainland China anti-addiction enforcement on a Service.
type AntiAddictionPolicy struct {
	// Calendar holds statutory holiday and workday overrides for minor play windows. When nil, Friday, Saturday, and Sunday 20:00-21:00 CST are allowed.
	Calendar *antiaddiction.Calendar
	// GuestPolicy configures the guest trial window for unverified accounts. When nil, unverified accounts are refused with ErrRealNameRequired while EnforcePlayWindow is true.
	GuestPolicy *antiaddiction.GuestPolicy
	// EnforcePlayWindow refuses Refresh and RefreshFor (for audiences other than ServiceAudience) when a minor is outside the play window or an unverified player's guest trial has expired.
	EnforcePlayWindow bool
	// GraceWarningWindow is how far before window close PlayStatus sets GraceWarning to true (e.g. 5*time.Minute).
	GraceWarningWindow time.Duration
}

// PlayStatus summarizes an account's current play eligibility under the server's clock and AntiAddictionPolicy.
type PlayStatus struct {
	Allowed        bool
	Until          time.Time
	GraceWarning   bool
	Remaining      time.Duration
	AgeBand        antiaddiction.AgeBand
	RealNameStatus RealNameStatus
	Reason         string
}

// SpendCheckResult summarizes a server-side minor spending cap check in fen (1 CNY = 100 fen).
type SpendCheckResult struct {
	Allowed          bool
	MonthKey         string
	MonthTotalFen    int64
	PerPaymentCapFen int64
	PerMonthCapFen   int64
	AgeBand          antiaddiction.AgeBand
}

func cloneRealName(rn *RealName) *RealName {
	if rn == nil {
		return nil
	}
	cp := *rn
	return &cp
}

func cloneAntiAddictionPolicy(p *AntiAddictionPolicy) *AntiAddictionPolicy {
	if p == nil {
		return nil
	}
	cp := *p
	if p.GuestPolicy != nil {
		gp := *p.GuestPolicy
		cp.GuestPolicy = &gp
	}
	return &cp
}

func validRealNameString(name string) bool {
	if name == "" || len(name) > maxRealNameBytes || !utf8.ValidString(name) {
		return false
	}
	return !strings.ContainsAny(name, "\r\n\t\x00")
}

// VerifyRealName validates realName and idNumber (ISO 7064 Mod 11-2 checksum and non-future birth date), calls Options.RealNameVerifier, and persists only the verification status, birth year and month, pseudonymized PI, and timestamp—never the plaintext name or ID number.
func (s *Service) VerifyRealName(ctx context.Context, accountID, realName, idNumber string) (RealName, error) {
	if s.realNameVerifier == nil || s.realNameStore == nil {
		return RealName{}, ErrRealNameDisabled
	}
	realName = strings.TrimSpace(realName)
	idNumber = strings.TrimSpace(idNumber)
	if !validRealNameString(realName) {
		return RealName{}, ErrInvalidRealName
	}
	bd, err := antiaddiction.ParseResidentID(idNumber, s.now())
	if err != nil {
		return RealName{}, ErrInvalidRealName
	}
	// Ensure the account exists before sending an external verification request.
	if _, err := s.store.Account(ctx, accountID); err != nil {
		return RealName{}, s.storeError("account", err)
	}
	res, err := s.realNameVerifier.VerifyRealName(ctx, accountID, realName, strings.ToUpper(idNumber))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return RealName{}, ctxErr
		}
		// Never log verifier errors verbatim because a buggy verifier might quote PII.
		s.log.ErrorContext(ctx, "accounts: real-name verifier failed", "account", accountID)
		return RealName{}, errors.New("accounts: real-name verification unavailable")
	}
	rn, err := s.buildRealNameRecord(res, bd.Year, bd.Month)
	if err != nil {
		s.log.ErrorContext(ctx, "accounts: real-name verifier returned invalid result", "account", accountID)
		return RealName{}, err
	}
	if err := s.realNameStore.SetRealName(ctx, accountID, &rn); err != nil {
		return RealName{}, s.storeError("set real name", err)
	}
	s.log.InfoContext(ctx, "accounts: real-name verification updated", "account", accountID, "status", string(rn.Status))
	return rn, nil
}

// QueryRealName polls Options.RealNameVerifier (when it also implements RealNameQueryer) for an account whose verification is RealNamePending and updates the stored record. For already verified or failed accounts it returns the stored record without polling.
func (s *Service) QueryRealName(ctx context.Context, accountID string) (RealName, error) {
	if s.realNameVerifier == nil || s.realNameStore == nil {
		return RealName{}, ErrRealNameDisabled
	}
	a, err := s.store.Account(ctx, accountID)
	if err != nil {
		return RealName{}, s.storeError("account", err)
	}
	if a.RealName == nil {
		return RealName{Status: RealNameUnverified}, nil
	}
	if a.RealName.Status != RealNamePending {
		return *a.RealName, nil
	}
	q, ok := s.realNameVerifier.(RealNameQueryer)
	if !ok {
		return *a.RealName, nil
	}
	res, err := q.QueryRealName(ctx, accountID)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return RealName{}, ctxErr
		}
		s.log.ErrorContext(ctx, "accounts: real-name query failed", "account", accountID)
		return RealName{}, errors.New("accounts: real-name verification query unavailable")
	}
	rn, err := s.buildRealNameRecord(res, a.RealName.BirthYear, a.RealName.BirthMonth)
	if err != nil {
		return RealName{}, err
	}
	if err := s.realNameStore.SetRealName(ctx, accountID, &rn); err != nil {
		return RealName{}, s.storeError("set real name", err)
	}
	s.log.InfoContext(ctx, "accounts: real-name verification updated", "account", accountID, "status", string(rn.Status))
	return rn, nil
}

func (s *Service) buildRealNameRecord(res RealNameResult, birthYear, birthMonth int) (RealName, error) {
	now := s.timestamp()
	switch res.Status {
	case RealNameVerified:
		if res.PI == "" || len(res.PI) > maxRealNamePIBytes || !utf8.ValidString(res.PI) {
			return RealName{}, errors.New("accounts: real-name verifier returned an invalid PI")
		}
		return RealName{
			Status:     RealNameVerified,
			BirthYear:  birthYear,
			BirthMonth: birthMonth,
			PI:         res.PI,
			VerifiedAt: now,
		}, nil
	case RealNamePending:
		return RealName{
			Status:     RealNamePending,
			BirthYear:  birthYear,
			BirthMonth: birthMonth,
			VerifiedAt: now,
		}, nil
	case RealNameFailed:
		return RealName{
			Status:     RealNameFailed,
			VerifiedAt: now,
		}, nil
	default:
		return RealName{}, errors.New("accounts: real-name verifier returned an unknown status")
	}
}

// PlayStatus evaluates an account's current anti-addiction play window and guest trial eligibility on the server's clock.
func (s *Service) PlayStatus(ctx context.Context, accountID string) (PlayStatus, error) {
	a, err := s.store.Account(ctx, accountID)
	if err != nil {
		return PlayStatus{}, s.storeError("account", err)
	}
	return s.evalPlayStatus(a, s.now()), nil
}

func (s *Service) evalPlayStatus(a Account, now time.Time) PlayStatus {
	var rnStatus RealNameStatus
	if a.RealName != nil {
		rnStatus = a.RealName.Status
	}
	if a.RealName != nil && a.RealName.Status == RealNameVerified {
		age := antiaddiction.AgeFromYearMonth(a.RealName.BirthYear, a.RealName.BirthMonth, now)
		band := antiaddiction.Band(age)
		var cal *antiaddiction.Calendar
		var warnWindow time.Duration
		if s.antiAddiction != nil {
			cal = s.antiAddiction.Calendar
			warnWindow = s.antiAddiction.GraceWarningWindow
		}
		ok, until := cal.Allowed(age, now)
		st := PlayStatus{
			Allowed:        ok,
			Until:          until,
			AgeBand:        band,
			RealNameStatus: rnStatus,
		}
		if ok && !until.IsZero() {
			rem, warn := cal.GraceRemaining(age, now, warnWindow)
			st.Remaining = rem
			st.GraceWarning = warn
		} else if !ok {
			st.Reason = "play_window_closed"
		}
		return st
	}

	// Unverified (or pending/failed): consult GuestPolicy if configured.
	if s.antiAddiction != nil && s.antiAddiction.GuestPolicy != nil && s.antiAddiction.GuestPolicy.Duration > 0 {
		ok, until := s.antiAddiction.GuestPolicy.TrialActive(a.Created, now)
		st := PlayStatus{
			Allowed:        ok,
			Until:          until,
			AgeBand:        antiaddiction.Unknown,
			RealNameStatus: rnStatus,
		}
		if ok {
			st.Remaining = until.Sub(now)
			if s.antiAddiction.GraceWarningWindow > 0 && st.Remaining <= s.antiAddiction.GraceWarningWindow {
				st.GraceWarning = true
			}
		} else {
			st.Reason = "guest_trial_expired"
		}
		return st
	}

	if s.antiAddiction != nil && s.antiAddiction.EnforcePlayWindow {
		return PlayStatus{
			Allowed:        false,
			AgeBand:        antiaddiction.Unknown,
			RealNameStatus: rnStatus,
			Reason:         "realname_required",
		}
	}
	return PlayStatus{
		Allowed:        true,
		AgeBand:        antiaddiction.Unknown,
		RealNameStatus: rnStatus,
	}
}

// checkPlayWindow enforces AntiAddictionPolicy.EnforcePlayWindow during RefreshFor for non-ServiceAudience tokens.
// ServiceAudience ("accounts") remains allowed so a player outside their play window can still submit real-name verification or inspect their status.
func (s *Service) checkPlayWindow(ctx context.Context, a Account, audience string) error {
	if s.antiAddiction == nil || !s.antiAddiction.EnforcePlayWindow || audience == ServiceAudience {
		return nil
	}
	st := s.evalPlayStatus(a, s.now())
	if st.Allowed {
		return nil
	}
	s.log.InfoContext(ctx, "accounts: play window refused refresh", "account", a.ID, "reason", st.Reason)
	switch st.Reason {
	case "play_window_closed":
		return &PlayWindowError{Until: st.Until}
	case "guest_trial_expired":
		return ErrGuestTrialExpired
	default:
		return ErrRealNameRequired
	}
}

// CheckSpend checks whether accountID may spend amountFen (in fen, 1 CNY = 100 fen) under the statutory minor spending caps without modifying the recorded monthly total. Use this to back liveops.PurchasesOptions.PreCheck before presenting the store sheet.
func (s *Service) CheckSpend(ctx context.Context, accountID string, amountFen int64) (SpendCheckResult, error) {
	if amountFen <= 0 {
		return SpendCheckResult{}, ErrInvalidSpendAmount
	}
	if s.realNameStore == nil {
		return SpendCheckResult{}, ErrRealNameDisabled
	}
	a, err := s.store.Account(ctx, accountID)
	if err != nil {
		return SpendCheckResult{}, s.storeError("account", err)
	}
	now := s.now()
	month := antiaddiction.MonthKey(now)
	band, perPay, perMonth, err := spendBandAndCaps(a, now)
	if err != nil {
		return SpendCheckResult{Allowed: false, MonthKey: month, AgeBand: band}, err
	}
	current, err := s.realNameStore.MonthlySpend(ctx, accountID, month)
	if err != nil {
		return SpendCheckResult{}, s.storeError("monthly spend", err)
	}
	res := SpendCheckResult{
		MonthKey:         month,
		MonthTotalFen:    current,
		PerPaymentCapFen: perPay,
		PerMonthCapFen:   perMonth,
		AgeBand:          band,
	}
	if band != antiaddiction.Adult {
		if amountFen > perPay || current > perMonth-amountFen {
			return res, ErrSpendCapExceeded
		}
	} else if amountFen > math.MaxInt64-current {
		return res, ErrSpendCapExceeded
	}
	res.Allowed = true
	return res, nil
}

// CheckAndRecordSpend atomically checks and records a purchase of amountFen (in fen, 1 CNY = 100 fen) against accountID's monthly minor spending cap in Beijing time (UTC+8). Concurrent requests for the same account are serialized by the store so double-spends cannot slip past the monthly cap.
func (s *Service) CheckAndRecordSpend(ctx context.Context, accountID string, amountFen int64) (SpendCheckResult, error) {
	if amountFen <= 0 {
		return SpendCheckResult{}, ErrInvalidSpendAmount
	}
	if s.realNameStore == nil {
		return SpendCheckResult{}, ErrRealNameDisabled
	}
	a, err := s.store.Account(ctx, accountID)
	if err != nil {
		return SpendCheckResult{}, s.storeError("account", err)
	}
	now := s.now()
	month := antiaddiction.MonthKey(now)
	band, perPay, perMonth, err := spendBandAndCaps(a, now)
	if err != nil {
		return SpendCheckResult{Allowed: false, MonthKey: month, AgeBand: band}, err
	}
	total, err := s.realNameStore.CheckAndRecordSpend(ctx, accountID, month, amountFen, perPay, perMonth)
	res := SpendCheckResult{
		MonthKey:         month,
		MonthTotalFen:    total,
		PerPaymentCapFen: perPay,
		PerMonthCapFen:   perMonth,
		AgeBand:          band,
	}
	if err != nil {
		if errors.Is(err, ErrSpendCapExceeded) || errors.Is(err, ErrInvalidSpendAmount) {
			return res, err
		}
		return SpendCheckResult{}, s.storeError("check and record spend", err)
	}
	res.Allowed = true
	return res, nil
}

func spendBandAndCaps(a Account, now time.Time) (antiaddiction.AgeBand, int64, int64, error) {
	if a.RealName == nil || a.RealName.Status != RealNameVerified {
		return antiaddiction.Unknown, 0, 0, ErrPaymentNotAllowed
	}
	age := antiaddiction.AgeFromYearMonth(a.RealName.BirthYear, a.RealName.BirthMonth, now)
	band := antiaddiction.Band(age)
	switch band {
	case antiaddiction.Unknown, antiaddiction.Under8:
		return band, 0, 0, ErrPaymentNotAllowed
	case antiaddiction.Adult:
		return band, 0, 0, nil
	default:
		p, m := antiaddiction.SpendLimitFen(age)
		return band, p, m, nil
	}
}

func (s *Service) reportBehavior(ctx context.Context, sessionID, accountID string, kind BehaviorEventKind) {
	if s.behaviorReporter == nil {
		return
	}
	ev := BehaviorEvent{
		SessionID: sessionID,
		AccountID: accountID,
		Kind:      kind,
		At:        s.timestamp(),
	}
	if a, err := s.store.Account(ctx, accountID); err == nil && a.RealName != nil && a.RealName.Status == RealNameVerified {
		ev.Verified = true
		ev.PI = a.RealName.PI
	}
	if err := s.behaviorReporter.ReportBehavior(ctx, ev); err != nil {
		s.log.ErrorContext(ctx, "accounts: behavior report failed", "account", accountID, "kind", int(kind), "err", err)
	}
}
