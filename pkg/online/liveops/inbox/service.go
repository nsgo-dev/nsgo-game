package inbox

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
	"github.com/nsgo-dev/nsgo-game/pkg/online/records"
)

// Server-owned record collections stored in economy.RecordStore.
const (
	// SystemOwner is the fixed server owner used for broadcasts, code campaigns and unique code records.
	SystemOwner = "_liveops"
	// CollectionInboxMessage stores per-account direct inbox messages keyed by message ID (Read: OwnerRead, Write: Private).
	CollectionInboxMessage = "liveops.inbox.message"
	// CollectionBroadcast stores broadcast inbox messages under SystemOwner keyed by message ID (Read: Private, Write: Private).
	CollectionBroadcast = "liveops.inbox.broadcast"
	// CollectionBroadcastReceipt stores per-account read/claim state for broadcast messages keyed by message ID, materialized lazily on first read or claim (Read: OwnerRead, Write: Private).
	CollectionBroadcastReceipt = "liveops.inbox.receipt"
	// CollectionCodeCampaign stores mutable redemption counts and admin-disabled flags under SystemOwner keyed by campaign ID (Read: Private, Write: Private).
	CollectionCodeCampaign = "liveops.code.campaign"
	// CollectionCodeAccount stores per-account redemption counts under the player's account keyed by campaign ID (Read: Private, Write: Private).
	CollectionCodeAccount = "liveops.code.account"
	// CollectionCodeUnique stores generated unique single-use code records under SystemOwner keyed by SHA-256 hex digest of the normalized code (Read: Private, Write: Private).
	CollectionCodeUnique = "liveops.code.unique"
)

const (
	maxTxRetries     = 128
	maxTitleLength   = 256
	maxBodyLength    = 4096
	maxReasonLength  = 256
	maxSegmentLength = 64
)

var (
	// ErrInvalidAccount is returned when an account ID is empty, too long, invalid UTF-8, a system owner or contains control characters.
	ErrInvalidAccount = errors.New("inbox: invalid account ID")
	// ErrInvalidMessage is returned when a message or broadcast request has invalid fields, unknown economy currencies/items, or an expiry in the past.
	ErrInvalidMessage = errors.New("inbox: invalid message")
	// ErrMessageNotFound is returned when an inbox message ID does not exist for the account.
	ErrMessageNotFound = errors.New("inbox: message not found")
	// ErrMessageExists is returned when sending a message with an explicit ID that already exists with different content.
	ErrMessageExists = errors.New("inbox: message ID already exists")
	// ErrMessageExpired is returned when reading or claiming a message whose Expires timestamp has passed.
	ErrMessageExpired = errors.New("inbox: message expired")
	// ErrNoAttachment is returned when Claim is called on a message that carries no economy attachment.
	ErrNoAttachment = errors.New("inbox: message has no attachment")
	// ErrUnknownCampaign is returned when an operation references a code campaign ID not declared in CodesConfig.
	ErrUnknownCampaign = errors.New("inbox: unknown code campaign")
	// ErrCodeUnknown is returned by Redeem when a code is malformed, fails check-digit validation or does not exist.
	ErrCodeUnknown = errors.New("inbox: unknown code")
	// ErrCodeUsed is returned by Redeem when a unique single-use code has already been redeemed.
	ErrCodeUsed = errors.New("inbox: code already used")
	// ErrCodeExpired is returned by Redeem when a campaign is outside its [Start, End) validity window.
	ErrCodeExpired = errors.New("inbox: code expired")
	// ErrCodeLimit is returned by Redeem when a campaign's total or per-account redemption limit has been reached.
	ErrCodeLimit = errors.New("inbox: code redemption limit reached")
	// ErrCodeDisabled is returned by Redeem when a campaign has been disabled.
	ErrCodeDisabled = errors.New("inbox: code campaign disabled")
	// ErrCodeRateLimited is returned by Redeem when the per-account or per-IP redemption rate limit is exceeded.
	ErrCodeRateLimited = errors.New("inbox: code redemption rate limited")
	// ErrUnavailable is returned when the backing store cannot complete the operation or optimistic retries are exhausted.
	ErrUnavailable = errors.New("inbox: store unavailable")
)

// RateLimitError wraps ErrCodeRateLimited with the suggested RetryAfter wait duration.
type RateLimitError struct {
	RetryAfter time.Duration
}

// Error implements error.
func (e *RateLimitError) Error() string { return ErrCodeRateLimited.Error() }

// Unwrap allows errors.Is(err, ErrCodeRateLimited) to match.
func (e *RateLimitError) Unwrap() error { return ErrCodeRateLimited }

// Attachment declares economy currencies and/or items granted when an inbox message is claimed.
type Attachment struct {
	Currencies []economy.Amount `json:"currencies,omitempty"`
	Items      []economy.Amount `json:"items,omitempty"`
}

func (a *Attachment) empty() bool {
	return a == nil || (len(a.Currencies) == 0 && len(a.Items) == 0)
}

func (a *Attachment) clone() *Attachment {
	if a == nil {
		return nil
	}
	return &Attachment{
		Currencies: slices.Clone(a.Currencies),
		Items:      slices.Clone(a.Items),
	}
}

func sameAttachment(a, b *Attachment) bool {
	if a.empty() && b.empty() {
		return true
	}
	if a.empty() != b.empty() {
		return false
	}
	return slices.Equal(a.Currencies, b.Currencies) && slices.Equal(a.Items, b.Items)
}

// Message is one player inbox message, either sent directly to an account or materialized from a broadcast.
type Message struct {
	ID         string      `json:"id"`
	Account    string      `json:"account,omitempty"`
	Segment    string      `json:"segment,omitempty"`
	Broadcast  bool        `json:"broadcast,omitempty"`
	TitleKey   string      `json:"titleKey,omitempty"`
	BodyKey    string      `json:"bodyKey,omitempty"`
	Title      string      `json:"title,omitempty"`
	Body       string      `json:"body,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
	Created    time.Time   `json:"created"`
	Expires    *time.Time  `json:"expires,omitempty"`
	Read       bool        `json:"read"`
	ReadAt     *time.Time  `json:"readAt,omitempty"`
	Claimed    bool        `json:"claimed"`
	ClaimedAt  *time.Time  `json:"claimedAt,omitempty"`
	Actor      string      `json:"actor,omitempty"`
	Reason     string      `json:"reason,omitempty"`
}

// SendMessageRequest configures Service.SendMessage for a direct per-account inbox message.
type SendMessageRequest struct {
	// ID is an optional explicit message ID (1..64 ASCII letters, digits, '.', '_' or '-'). Generated automatically when empty.
	ID string
	// Account is the recipient player's account ID. Required.
	Account string
	// TitleKey is an optional localization key for the title.
	TitleKey string
	// BodyKey is an optional localization key for the body.
	BodyKey string
	// Title is optional literal title text. At least one of TitleKey or Title is required.
	Title string
	// Body is optional literal body text. At least one of BodyKey or Body is required.
	Body string
	// Attachment is an optional economy reward bundle claimed via Claim.
	Attachment *Attachment
	// Expires is an optional expiry instant; must be strictly after Now when set.
	Expires *time.Time
	// Actor records who sent the message (for example "op:ada" or "server:node-1").
	Actor string
	// Reason records an optional audit/support reason.
	Reason string
}

// BroadcastRequest configures Service.Broadcast for a message targeting all accounts or a named segment.
type BroadcastRequest struct {
	// ID is an optional explicit broadcast message ID. Generated automatically when empty.
	ID string
	// Segment targets accounts belonging to this segment; empty targets all accounts.
	Segment string
	// TitleKey is an optional localization key for the title.
	TitleKey string
	// BodyKey is an optional localization key for the body.
	BodyKey string
	// Title is optional literal title text. At least one of TitleKey or Title is required.
	Title string
	// Body is optional literal body text. At least one of BodyKey or Body is required.
	Body string
	// Attachment is an optional economy reward bundle claimed via Claim.
	Attachment *Attachment
	// Expires is an optional expiry instant; must be strictly after Now when set.
	Expires *time.Time
	// Actor records who sent the broadcast.
	Actor string
	// Reason records an optional audit/support reason.
	Reason string
}

// ClaimResult is the outcome of Service.Claim.
type ClaimResult struct {
	Message Message              `json:"message"`
	Entry   *economy.LedgerEntry `json:"entry,omitempty"`
	Already bool                 `json:"already,omitempty"`
}

// RedeemResult is the outcome of Service.Redeem.
type RedeemResult struct {
	CampaignID string              `json:"campaignId"`
	Code       string              `json:"code"`
	Entry      economy.LedgerEntry `json:"entry"`
}

// Options configures New.
type Options struct {
	// Economy is the economy service whose RecordStore and currency/item catalog back inbox claims and code redemptions. Required.
	Economy *economy.Service
	// News is the optional parsed news.yaml configuration served by GET /v1/news.
	News NewsConfig
	// Schedule is the optional schedule.Schedule used to evaluate NewsPost.EventID windows.
	Schedule *schedule.Schedule
	// Codes is the optional parsed codes.yaml configuration for redeemable campaigns.
	Codes CodesConfig
	// Tokens verifies player bearer tokens on HTTP player routes (typically the same verifier as economy.Options.Tokens).
	Tokens *authtoken.Verifier
	// ServerTokens verifies game server / backend service bearer tokens on HTTP server routes (typically economy.Options.ServerTokens).
	ServerTokens *authtoken.Verifier
	// AllowedOrigins lists browser origins allowed to call HTTP routes via CORS.
	AllowedOrigins []string
	// TrustedProxies lists proxy IPs or CIDRs whose X-Forwarded-For header is trusted when computing client IP for code rate limiting.
	TrustedProxies []string
	// AccountSegments optionally resolves the audience segments an account belongs to when listing or claiming segmented broadcasts.
	AccountSegments func(ctx context.Context, account string) ([]string, error)
	// Logger receives store errors; nil discards them.
	Logger *slog.Logger
	// Now overrides the service clock; nil uses time.Now.
	Now func() time.Time
	// Rand overrides randomness for generated message IDs and unique codes; nil uses crypto/rand.Reader.
	Rand io.Reader
}

// Service serves liveops news, per-account and broadcast player inbox messages, and rate-limited redeemable codes backed atomically by economy.Service. It is safe for concurrent use.
type Service struct {
	econ           *economy.Service
	store          economy.RecordStore
	tokens         *authtoken.Verifier
	serverTokens   *authtoken.Verifier
	allowedOrigins []string
	trustedProxies []netip.Prefix
	segmentsFn     func(ctx context.Context, account string) ([]string, error)
	log            *slog.Logger
	now            func() time.Time
	rng            io.Reader

	newsMu sync.RWMutex
	news   NewsConfig
	sched  *schedule.Schedule

	codesCfg     CodesConfig
	campaigns    map[string]CodeCampaign
	sharedByCode map[string]string // normalized shared code -> campaign ID
	acctLimiter  *rateLimiter
	ipLimiter    *rateLimiter
}

// New validates opts and returns a Service sharing opts.Economy's RecordStore.
func New(opts Options) (*Service, error) {
	if opts.Economy == nil {
		return nil, errors.New("inbox: Options.Economy is required")
	}
	news := opts.News
	if news.Version == 0 && len(news.Posts) == 0 {
		news.Version = NewsVersion
	}
	if err := news.ValidateWithSchedule(opts.Schedule); err != nil {
		return nil, err
	}
	codesCfg := opts.Codes
	if codesCfg.Version == 0 && len(codesCfg.Campaigns) == 0 && codesCfg.RateLimit == nil {
		codesCfg.Version = CodesVersion
	}
	if err := codesCfg.Validate(); err != nil {
		return nil, err
	}
	econCfg := opts.Economy.Config()
	knownCur := make(map[string]struct{}, len(econCfg.Currencies))
	for _, c := range econCfg.Currencies {
		knownCur[c.ID] = struct{}{}
	}
	knownItem := make(map[string]struct{}, len(econCfg.Items))
	for _, it := range econCfg.Items {
		knownItem[it.ID] = struct{}{}
	}
	campaigns := make(map[string]CodeCampaign, len(codesCfg.Campaigns))
	sharedByCode := make(map[string]string)
	for _, camp := range codesCfg.Campaigns {
		for _, a := range camp.Currencies {
			if _, ok := knownCur[a.ID]; !ok {
				return nil, fmt.Errorf("inbox: campaign %q references unknown economy currency %q", camp.ID, a.ID)
			}
		}
		for _, a := range camp.Items {
			if _, ok := knownItem[a.ID]; !ok {
				return nil, fmt.Errorf("inbox: campaign %q references unknown economy item %q", camp.ID, a.ID)
			}
		}
		campaigns[camp.ID] = camp
		if camp.Kind == CodeKindShared {
			sharedByCode[normalizeSharedCode(camp.Code)] = camp.ID
		}
	}
	trusted, err := parseTrustedProxies(opts.TrustedProxies)
	if err != nil {
		return nil, err
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	rng := opts.Rand
	if rng == nil {
		rng = rand.Reader
	}
	perAcct, perIP, win := codesCfg.effectiveRateLimit()
	return &Service{
		econ:           opts.Economy,
		store:          opts.Economy.Store(),
		tokens:         opts.Tokens,
		serverTokens:   opts.ServerTokens,
		allowedOrigins: slices.Clone(opts.AllowedOrigins),
		trustedProxies: trusted,
		segmentsFn:     opts.AccountSegments,
		log:            opts.Logger,
		now:            now,
		rng:            rng,
		news:           news,
		sched:          opts.Schedule,
		codesCfg:       codesCfg,
		campaigns:      campaigns,
		sharedByCode:   sharedByCode,
		acctLimiter:    newRateLimiter(perAcct, win, defaultMaxRateBuckets),
		ipLimiter:      newRateLimiter(perIP, win, defaultMaxRateBuckets),
	}, nil
}

// News filters the service's configured news posts for q at the current service time.
func (s *Service) News(q NewsQuery) []NewsFeedItem {
	s.newsMu.RLock()
	cfg := s.news
	sched := s.sched
	s.newsMu.RUnlock()
	return FilterNews(cfg, sched, q, s.now())
}

// UpdateNews validates and replaces the service's in-memory NewsConfig (and optional Schedule).
func (s *Service) UpdateNews(cfg NewsConfig, sched *schedule.Schedule) error {
	if err := cfg.ValidateWithSchedule(sched); err != nil {
		return err
	}
	s.newsMu.Lock()
	s.news = cfg
	s.sched = sched
	s.newsMu.Unlock()
	return nil
}

// storedDirectMessage is the JSON payload stored under CollectionInboxMessage.
type storedDirectMessage struct {
	Message
	ClaimEntry *economy.LedgerEntry `json:"claimEntry,omitempty"`
}

// storedBroadcast is the JSON payload stored under CollectionBroadcast (owner SystemOwner).
type storedBroadcast struct {
	ID         string      `json:"id"`
	Segment    string      `json:"segment,omitempty"`
	TitleKey   string      `json:"titleKey,omitempty"`
	BodyKey    string      `json:"bodyKey,omitempty"`
	Title      string      `json:"title,omitempty"`
	Body       string      `json:"body,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
	Created    time.Time   `json:"created"`
	Expires    *time.Time  `json:"expires,omitempty"`
	Actor      string      `json:"actor,omitempty"`
	Reason     string      `json:"reason,omitempty"`
}

// storedBroadcastReceipt is lazily created under CollectionBroadcastReceipt for an account on read or claim.
type storedBroadcastReceipt struct {
	Read       bool                 `json:"read"`
	ReadAt     *time.Time           `json:"readAt,omitempty"`
	Claimed    bool                 `json:"claimed"`
	ClaimedAt  *time.Time           `json:"claimedAt,omitempty"`
	ClaimEntry *economy.LedgerEntry `json:"claimEntry,omitempty"`
}

// storedCampaignState tracks total redemptions and admin-disabled state for one campaign.
type storedCampaignState struct {
	TotalRedeemed  int64      `json:"totalRedeemed"`
	Disabled       bool       `json:"disabled,omitempty"`
	DisabledBy     string     `json:"disabledBy,omitempty"`
	DisabledReason string     `json:"disabledReason,omitempty"`
	DisabledAt     *time.Time `json:"disabledAt,omitempty"`
}

// storedAccountCodeState tracks how many times an account has redeemed codes from one campaign.
type storedAccountCodeState struct {
	Count int64 `json:"count"`
}

// storedUniqueCode tracks a generated unique single-use code under SystemOwner / CollectionCodeUnique.
type storedUniqueCode struct {
	CampaignID string     `json:"campaignId"`
	RedeemedBy string     `json:"redeemedBy,omitempty"`
	RedeemedAt *time.Time `json:"redeemedAt,omitempty"`
}

// validateAccount checks account by the token subject rule every online service shares, authtoken.ValidSubject, and refuses both system owners.
func validateAccount(account string) error {
	if account == economy.SystemOwner || account == SystemOwner || authtoken.ValidSubject(account) != nil {
		return ErrInvalidAccount
	}
	return nil
}

func (s *Service) validateAttachment(att *Attachment) (*Attachment, error) {
	if att.empty() {
		return nil, nil
	}
	econCfg := s.econ.Config()
	knownCur := make(map[string]struct{}, len(econCfg.Currencies))
	for _, c := range econCfg.Currencies {
		knownCur[c.ID] = struct{}{}
	}
	knownItem := make(map[string]struct{}, len(econCfg.Items))
	for _, it := range econCfg.Items {
		knownItem[it.ID] = struct{}{}
	}
	var cur []economy.Amount
	if len(att.Currencies) > 0 {
		seen := make(map[string]struct{}, len(att.Currencies))
		cur = make([]economy.Amount, 0, len(att.Currencies))
		for _, a := range att.Currencies {
			if _, ok := knownCur[a.ID]; !ok {
				return nil, fmt.Errorf("%w: unknown currency %q", ErrInvalidMessage, a.ID)
			}
			if a.Amount <= 0 {
				return nil, fmt.Errorf("%w: currency %q amount must be positive", ErrInvalidMessage, a.ID)
			}
			if _, dup := seen[a.ID]; dup {
				return nil, fmt.Errorf("%w: duplicate currency %q", ErrInvalidMessage, a.ID)
			}
			seen[a.ID] = struct{}{}
			cur = append(cur, a)
		}
		sort.Slice(cur, func(i, j int) bool { return cur[i].ID < cur[j].ID })
	}
	var items []economy.Amount
	if len(att.Items) > 0 {
		seen := make(map[string]struct{}, len(att.Items))
		items = make([]economy.Amount, 0, len(att.Items))
		for _, a := range att.Items {
			if _, ok := knownItem[a.ID]; !ok {
				return nil, fmt.Errorf("%w: unknown item %q", ErrInvalidMessage, a.ID)
			}
			if a.Amount <= 0 {
				return nil, fmt.Errorf("%w: item %q amount must be positive", ErrInvalidMessage, a.ID)
			}
			if _, dup := seen[a.ID]; dup {
				return nil, fmt.Errorf("%w: duplicate item %q", ErrInvalidMessage, a.ID)
			}
			seen[a.ID] = struct{}{}
			items = append(items, a)
		}
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	}
	return &Attachment{Currencies: cur, Items: items}, nil
}

func validateMessageContent(titleKey, bodyKey, title, body, reason string, expires *time.Time, now time.Time) error {
	if strings.TrimSpace(titleKey) == "" && strings.TrimSpace(title) == "" {
		return fmt.Errorf("%w: title or titleKey is required", ErrInvalidMessage)
	}
	if strings.TrimSpace(bodyKey) == "" && strings.TrimSpace(body) == "" {
		return fmt.Errorf("%w: body or bodyKey is required", ErrInvalidMessage)
	}
	if len(titleKey) > maxTitleLength || len(title) > maxTitleLength || !utf8.ValidString(titleKey) || !utf8.ValidString(title) {
		return fmt.Errorf("%w: title too long or invalid UTF-8", ErrInvalidMessage)
	}
	if len(bodyKey) > maxBodyLength || len(body) > maxBodyLength || !utf8.ValidString(bodyKey) || !utf8.ValidString(body) {
		return fmt.Errorf("%w: body too long or invalid UTF-8", ErrInvalidMessage)
	}
	if len(reason) > maxReasonLength || !utf8.ValidString(reason) || hasControlChar(reason) {
		return fmt.Errorf("%w: invalid reason", ErrInvalidMessage)
	}
	if hasControlChar(titleKey) || hasControlChar(bodyKey) {
		return fmt.Errorf("%w: invalid localization key", ErrInvalidMessage)
	}
	if expires != nil && !expires.After(now) {
		return fmt.Errorf("%w: expires must be in the future", ErrInvalidMessage)
	}
	return nil
}

func (s *Service) newID(prefix string) (string, error) {
	var b [12]byte
	if _, err := io.ReadFull(s.rng, b[:]); err != nil {
		return "", fmt.Errorf("inbox: generate ID: %w", err)
	}
	return prefix + "-" + hex.EncodeToString(b[:]), nil
}

func (s *Service) storeErr(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if s.log != nil {
		s.log.Error("inbox: store error", "op", op, "err", err)
	}
	return fmt.Errorf("%w: %s: %v", ErrUnavailable, op, err)
}

// SendMessage writes a direct inbox message for req.Account.
// If req.ID is provided and already exists with the same content, the existing message is returned idempotently;
// if it exists with different content, ErrMessageExists is returned.
func (s *Service) SendMessage(ctx context.Context, req SendMessageRequest) (Message, error) {
	if err := validateAccount(req.Account); err != nil {
		return Message{}, err
	}
	now := s.now().UTC()
	if err := validateMessageContent(req.TitleKey, req.BodyKey, req.Title, req.Body, req.Reason, req.Expires, now); err != nil {
		return Message{}, err
	}
	att, err := s.validateAttachment(req.Attachment)
	if err != nil {
		return Message{}, err
	}
	id := req.ID
	if id == "" {
		id, err = s.newID("msg")
		if err != nil {
			return Message{}, err
		}
	} else if !validID(id) || len(id) > economy.MaxKeyLength {
		return Message{}, fmt.Errorf("%w: invalid message id %q", ErrInvalidMessage, id)
	}
	var exp *time.Time
	if req.Expires != nil {
		t := req.Expires.UTC()
		exp = &t
	}
	msg := storedDirectMessage{
		Message: Message{
			ID:         id,
			Account:    req.Account,
			TitleKey:   req.TitleKey,
			BodyKey:    req.BodyKey,
			Title:      req.Title,
			Body:       req.Body,
			Attachment: att,
			Created:    now,
			Expires:    exp,
			Actor:      req.Actor,
			Reason:     req.Reason,
		},
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return Message{}, err
	}
	tx := records.Tx{Puts: []records.Put{{
		Record: records.Record{
			Owner:      req.Account,
			Collection: CollectionInboxMessage,
			Key:        id,
			Value:      raw,
			Read:       records.OwnerRead,
			Write:      records.Private,
		},
		Expected: 0,
	}}}
	err = s.store.Apply(ctx, tx)
	if err == nil {
		return msg.Message, nil
	}
	if !errors.Is(err, records.ErrChanged) {
		return Message{}, s.storeErr("send message", err)
	}
	// Check idempotent replay for caller-supplied ID.
	rec, gerr := s.store.Get(ctx, req.Account, CollectionInboxMessage, id)
	if gerr != nil {
		return Message{}, s.storeErr("read existing message", gerr)
	}
	var existing storedDirectMessage
	if err := json.Unmarshal(rec.Value, &existing); err != nil {
		return Message{}, s.storeErr("decode existing message", err)
	}
	if sameDirectSpec(existing.Message, msg.Message) {
		return existing.Message, nil
	}
	return Message{}, ErrMessageExists
}

func sameDirectSpec(a, b Message) bool {
	return a.Account == b.Account &&
		a.TitleKey == b.TitleKey &&
		a.BodyKey == b.BodyKey &&
		a.Title == b.Title &&
		a.Body == b.Body &&
		sameAttachment(a.Attachment, b.Attachment) &&
		sameTimePtr(a.Expires, b.Expires)
}

func sameBroadcastSpec(a, b storedBroadcast) bool {
	return a.Segment == b.Segment &&
		a.TitleKey == b.TitleKey &&
		a.BodyKey == b.BodyKey &&
		a.Title == b.Title &&
		a.Body == b.Body &&
		sameAttachment(a.Attachment, b.Attachment) &&
		sameTimePtr(a.Expires, b.Expires)
}

func sameTimePtr(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
}

// Broadcast writes a single broadcast message record targeting all accounts (when req.Segment is empty)
// or accounts belonging to req.Segment. No per-player rows are created until a player reads or claims the broadcast.
func (s *Service) Broadcast(ctx context.Context, req BroadcastRequest) (Message, error) {
	if req.Segment != "" && (!validID(req.Segment) || len(req.Segment) > maxSegmentLength) {
		return Message{}, fmt.Errorf("%w: invalid segment %q", ErrInvalidMessage, req.Segment)
	}
	now := s.now().UTC()
	if err := validateMessageContent(req.TitleKey, req.BodyKey, req.Title, req.Body, req.Reason, req.Expires, now); err != nil {
		return Message{}, err
	}
	att, err := s.validateAttachment(req.Attachment)
	if err != nil {
		return Message{}, err
	}
	id := req.ID
	if id == "" {
		id, err = s.newID("bcast")
		if err != nil {
			return Message{}, err
		}
	} else if !validID(id) || len(id) > economy.MaxKeyLength {
		return Message{}, fmt.Errorf("%w: invalid broadcast id %q", ErrInvalidMessage, id)
	}
	var exp *time.Time
	if req.Expires != nil {
		t := req.Expires.UTC()
		exp = &t
	}
	b := storedBroadcast{
		ID:         id,
		Segment:    req.Segment,
		TitleKey:   req.TitleKey,
		BodyKey:    req.BodyKey,
		Title:      req.Title,
		Body:       req.Body,
		Attachment: att,
		Created:    now,
		Expires:    exp,
		Actor:      req.Actor,
		Reason:     req.Reason,
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return Message{}, err
	}
	tx := records.Tx{Puts: []records.Put{{
		Record: records.Record{
			Owner:      SystemOwner,
			Collection: CollectionBroadcast,
			Key:        id,
			Value:      raw,
			Read:       records.Private,
			Write:      records.Private,
		},
		Expected: 0,
	}}}
	err = s.store.Apply(ctx, tx)
	if err == nil {
		return b.toMessage("", nil), nil
	}
	if !errors.Is(err, records.ErrChanged) {
		return Message{}, s.storeErr("broadcast", err)
	}
	rec, gerr := s.store.Get(ctx, SystemOwner, CollectionBroadcast, id)
	if gerr != nil {
		return Message{}, s.storeErr("read existing broadcast", gerr)
	}
	var existing storedBroadcast
	if err := json.Unmarshal(rec.Value, &existing); err != nil {
		return Message{}, s.storeErr("decode existing broadcast", err)
	}
	if sameBroadcastSpec(existing, b) {
		return existing.toMessage("", nil), nil
	}
	return Message{}, ErrMessageExists
}

func (b storedBroadcast) toMessage(account string, r *storedBroadcastReceipt) Message {
	m := Message{
		ID:         b.ID,
		Account:    account,
		Segment:    b.Segment,
		Broadcast:  true,
		TitleKey:   b.TitleKey,
		BodyKey:    b.BodyKey,
		Title:      b.Title,
		Body:       b.Body,
		Attachment: b.Attachment.clone(),
		Created:    b.Created,
		Expires:    b.Expires,
		Actor:      b.Actor,
		Reason:     b.Reason,
	}
	if r != nil {
		m.Read = r.Read
		m.ReadAt = r.ReadAt
		m.Claimed = r.Claimed
		m.ClaimedAt = r.ClaimedAt
	}
	return m
}

func (s *Service) accountSegments(ctx context.Context, account string) ([]string, error) {
	if s.segmentsFn == nil {
		return nil, nil
	}
	return s.segmentsFn(ctx, account)
}

func segmentMatches(required string, accountSegments []string) bool {
	if required == "" {
		return true
	}
	return slices.Contains(accountSegments, required)
}

func isExpired(expires *time.Time, now time.Time) bool {
	return expires != nil && !now.Before(*expires)
}

// ListInbox returns all non-expired direct and eligible broadcast messages for account, newest first.
// Broadcasts are merged lazily in memory without writing any per-player rows.
func (s *Service) ListInbox(ctx context.Context, account string) ([]Message, error) {
	if err := validateAccount(account); err != nil {
		return nil, err
	}
	segs, err := s.accountSegments(ctx, account)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()

	directRecs, err := s.store.List(ctx, account, CollectionInboxMessage)
	if err != nil {
		return nil, s.storeErr("list direct messages", err)
	}
	bcastRecs, err := s.store.List(ctx, SystemOwner, CollectionBroadcast)
	if err != nil {
		return nil, s.storeErr("list broadcasts", err)
	}
	var receipts map[string]storedBroadcastReceipt
	if len(bcastRecs) > 0 {
		receiptRecs, err := s.store.List(ctx, account, CollectionBroadcastReceipt)
		if err != nil {
			return nil, s.storeErr("list broadcast receipts", err)
		}
		receipts = make(map[string]storedBroadcastReceipt, len(receiptRecs))
		for _, r := range receiptRecs {
			var st storedBroadcastReceipt
			if err := json.Unmarshal(r.Value, &st); err != nil {
				return nil, s.storeErr("decode broadcast receipt", err)
			}
			receipts[r.Key] = st
		}
	}

	out := make([]Message, 0, len(directRecs)+len(bcastRecs))
	directIDs := make(map[string]struct{}, len(directRecs))
	for _, r := range directRecs {
		var dm storedDirectMessage
		if err := json.Unmarshal(r.Value, &dm); err != nil {
			return nil, s.storeErr("decode direct message", err)
		}
		if isExpired(dm.Expires, now) {
			continue
		}
		directIDs[dm.ID] = struct{}{}
		out = append(out, dm.Message)
	}
	for _, r := range bcastRecs {
		var b storedBroadcast
		if err := json.Unmarshal(r.Value, &b); err != nil {
			return nil, s.storeErr("decode broadcast", err)
		}
		if _, shadow := directIDs[b.ID]; shadow {
			continue
		}
		if isExpired(b.Expires, now) || !segmentMatches(b.Segment, segs) {
			continue
		}
		var rp *storedBroadcastReceipt
		if st, ok := receipts[b.ID]; ok {
			rp = &st
		}
		out = append(out, b.toMessage(account, rp))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// MarkRead marks a direct or broadcast inbox message as read for account.
// For a broadcast message, this lazily creates the account's receipt record on first read.
func (s *Service) MarkRead(ctx context.Context, account, messageID string) (Message, error) {
	if err := validateAccount(account); err != nil {
		return Message{}, err
	}
	if !validID(messageID) {
		return Message{}, ErrMessageNotFound
	}
	segs, err := s.accountSegments(ctx, account)
	if err != nil {
		return Message{}, err
	}
	for range maxTxRetries {
		if err := ctx.Err(); err != nil {
			return Message{}, err
		}
		now := s.now().UTC()
		rec, err := s.store.Get(ctx, account, CollectionInboxMessage, messageID)
		if err == nil {
			var dm storedDirectMessage
			if err := json.Unmarshal(rec.Value, &dm); err != nil {
				return Message{}, s.storeErr("decode direct message", err)
			}
			if isExpired(dm.Expires, now) {
				return Message{}, ErrMessageExpired
			}
			if dm.Read {
				return dm.Message, nil
			}
			dm.Read = true
			dm.ReadAt = &now
			raw, err := json.Marshal(dm)
			if err != nil {
				return Message{}, err
			}
			err = s.store.Apply(ctx, records.Tx{Puts: []records.Put{{
				Record: records.Record{
					Owner:      account,
					Collection: CollectionInboxMessage,
					Key:        messageID,
					Value:      raw,
					Read:       records.OwnerRead,
					Write:      records.Private,
				},
				Expected: rec.Version,
			}}})
			if err == nil {
				return dm.Message, nil
			}
			if errors.Is(err, records.ErrChanged) {
				runtime.Gosched()
				continue
			}
			return Message{}, s.storeErr("mark direct read", err)
		}
		if !errors.Is(err, records.ErrNotFound) {
			return Message{}, s.storeErr("read direct message", err)
		}

		// Broadcast path.
		brec, err := s.store.Get(ctx, SystemOwner, CollectionBroadcast, messageID)
		if errors.Is(err, records.ErrNotFound) {
			return Message{}, ErrMessageNotFound
		}
		if err != nil {
			return Message{}, s.storeErr("read broadcast", err)
		}
		var b storedBroadcast
		if err := json.Unmarshal(brec.Value, &b); err != nil {
			return Message{}, s.storeErr("decode broadcast", err)
		}
		if !segmentMatches(b.Segment, segs) {
			return Message{}, ErrMessageNotFound
		}
		if isExpired(b.Expires, now) {
			return Message{}, ErrMessageExpired
		}
		var receipt storedBroadcastReceipt
		var receiptVer int64
		rrec, err := s.store.Get(ctx, account, CollectionBroadcastReceipt, messageID)
		if err == nil {
			if err := json.Unmarshal(rrec.Value, &receipt); err != nil {
				return Message{}, s.storeErr("decode broadcast receipt", err)
			}
			receiptVer = rrec.Version
			if receipt.Read {
				return b.toMessage(account, &receipt), nil
			}
		} else if !errors.Is(err, records.ErrNotFound) {
			return Message{}, s.storeErr("read broadcast receipt", err)
		}
		receipt.Read = true
		receipt.ReadAt = &now
		raw, err := json.Marshal(receipt)
		if err != nil {
			return Message{}, err
		}
		err = s.store.Apply(ctx, records.Tx{Puts: []records.Put{{
			Record: records.Record{
				Owner:      account,
				Collection: CollectionBroadcastReceipt,
				Key:        messageID,
				Value:      raw,
				Read:       records.OwnerRead,
				Write:      records.Private,
			},
			Expected: receiptVer,
		}}})
		if err == nil {
			return b.toMessage(account, &receipt), nil
		}
		if errors.Is(err, records.ErrChanged) {
			runtime.Gosched()
			continue
		}
		return Message{}, s.storeErr("mark broadcast read", err)
	}
	return Message{}, fmt.Errorf("%w: concurrent write retries exhausted", ErrUnavailable)
}

// Claim atomically claims the economy attachments of messageID for account, using messageID
// as the economy idempotency key so retries and concurrent claims across devices grant exactly once.
func (s *Service) Claim(ctx context.Context, account, messageID string) (ClaimResult, error) {
	if err := validateAccount(account); err != nil {
		return ClaimResult{}, err
	}
	if !validID(messageID) {
		return ClaimResult{}, ErrMessageNotFound
	}
	segs, err := s.accountSegments(ctx, account)
	if err != nil {
		return ClaimResult{}, err
	}
	for range maxTxRetries {
		if err := ctx.Err(); err != nil {
			return ClaimResult{}, err
		}
		now := s.now().UTC()
		rec, err := s.store.Get(ctx, account, CollectionInboxMessage, messageID)
		if err == nil {
			var dm storedDirectMessage
			if err := json.Unmarshal(rec.Value, &dm); err != nil {
				return ClaimResult{}, s.storeErr("decode direct message", err)
			}
			if dm.Claimed {
				return ClaimResult{Message: dm.Message, Entry: dm.ClaimEntry, Already: true}, nil
			}
			if isExpired(dm.Expires, now) {
				return ClaimResult{}, ErrMessageExpired
			}
			if dm.Attachment.empty() {
				return ClaimResult{}, ErrNoAttachment
			}
			reason := dm.Reason
			if reason == "" {
				reason = "inbox:" + dm.ID
			}
			grantTx, entry, replayed, err := s.econ.PlanGrantBundle(ctx, account, dm.Attachment.Currencies, dm.Attachment.Items, messageID, reason)
			if err != nil {
				return ClaimResult{}, err
			}
			dm.Read = true
			if dm.ReadAt == nil {
				dm.ReadAt = &now
			}
			dm.Claimed = true
			dm.ClaimedAt = &now
			entryCopy := entry
			dm.ClaimEntry = &entryCopy
			raw, err := json.Marshal(dm)
			if err != nil {
				return ClaimResult{}, err
			}
			combined := grantTx
			combined.Puts = append(slices.Clone(grantTx.Puts), records.Put{
				Record: records.Record{
					Owner:      account,
					Collection: CollectionInboxMessage,
					Key:        messageID,
					Value:      raw,
					Read:       records.OwnerRead,
					Write:      records.Private,
				},
				Expected: rec.Version,
			})
			err = s.store.Apply(ctx, combined)
			if err == nil {
				return ClaimResult{Message: dm.Message, Entry: &entryCopy, Already: replayed}, nil
			}
			if errors.Is(err, records.ErrChanged) {
				runtime.Gosched()
				continue
			}
			return ClaimResult{}, s.storeErr("claim direct message", err)
		}
		if !errors.Is(err, records.ErrNotFound) {
			return ClaimResult{}, s.storeErr("read direct message", err)
		}

		// Broadcast path.
		brec, err := s.store.Get(ctx, SystemOwner, CollectionBroadcast, messageID)
		if errors.Is(err, records.ErrNotFound) {
			return ClaimResult{}, ErrMessageNotFound
		}
		if err != nil {
			return ClaimResult{}, s.storeErr("read broadcast", err)
		}
		var b storedBroadcast
		if err := json.Unmarshal(brec.Value, &b); err != nil {
			return ClaimResult{}, s.storeErr("decode broadcast", err)
		}
		if !segmentMatches(b.Segment, segs) {
			return ClaimResult{}, ErrMessageNotFound
		}
		var receipt storedBroadcastReceipt
		var receiptVer int64
		rrec, err := s.store.Get(ctx, account, CollectionBroadcastReceipt, messageID)
		if err == nil {
			if err := json.Unmarshal(rrec.Value, &receipt); err != nil {
				return ClaimResult{}, s.storeErr("decode broadcast receipt", err)
			}
			receiptVer = rrec.Version
			if receipt.Claimed {
				return ClaimResult{Message: b.toMessage(account, &receipt), Entry: receipt.ClaimEntry, Already: true}, nil
			}
		} else if !errors.Is(err, records.ErrNotFound) {
			return ClaimResult{}, s.storeErr("read broadcast receipt", err)
		}
		if isExpired(b.Expires, now) {
			return ClaimResult{}, ErrMessageExpired
		}
		if b.Attachment.empty() {
			return ClaimResult{}, ErrNoAttachment
		}
		reason := b.Reason
		if reason == "" {
			reason = "inbox:" + b.ID
		}
		grantTx, entry, replayed, err := s.econ.PlanGrantBundle(ctx, account, b.Attachment.Currencies, b.Attachment.Items, messageID, reason)
		if err != nil {
			return ClaimResult{}, err
		}
		receipt.Read = true
		if receipt.ReadAt == nil {
			receipt.ReadAt = &now
		}
		receipt.Claimed = true
		receipt.ClaimedAt = &now
		entryCopy := entry
		receipt.ClaimEntry = &entryCopy
		raw, err := json.Marshal(receipt)
		if err != nil {
			return ClaimResult{}, err
		}
		combined := grantTx
		combined.Puts = append(slices.Clone(grantTx.Puts), records.Put{
			Record: records.Record{
				Owner:      account,
				Collection: CollectionBroadcastReceipt,
				Key:        messageID,
				Value:      raw,
				Read:       records.OwnerRead,
				Write:      records.Private,
			},
			Expected: receiptVer,
		})
		err = s.store.Apply(ctx, combined)
		if err == nil {
			return ClaimResult{Message: b.toMessage(account, &receipt), Entry: &entryCopy, Already: replayed}, nil
		}
		if errors.Is(err, records.ErrChanged) {
			runtime.Gosched()
			continue
		}
		return ClaimResult{}, s.storeErr("claim broadcast", err)
	}
	return ClaimResult{}, fmt.Errorf("%w: concurrent write retries exhausted", ErrUnavailable)
}

func uniqueCodeKey(normalizedCode string) string {
	sum := sha256.Sum256([]byte(normalizedCode))
	return hex.EncodeToString(sum[:])
}

// RegisterUniqueCodes stores pre-generated Crockford Base32 unique codes (each verified with ValidateCheckDigit)
// for a CodeKindUnique campaign in the backing store. Codes already registered for the same campaign are skipped.
func (s *Service) RegisterUniqueCodes(ctx context.Context, campaignID string, codes []string) (int, error) {
	camp, ok := s.campaigns[campaignID]
	if !ok {
		return 0, ErrUnknownCampaign
	}
	if camp.Kind != CodeKindUnique {
		return 0, fmt.Errorf("inbox: campaign %q is %q, want %q", campaignID, camp.Kind, CodeKindUnique)
	}
	return RegisterUniqueCodesInStore(ctx, s.store, campaignID, codes)
}

// RegisterUniqueCodesInStore stores validated Crockford Base32 unique codes directly into store for campaignID.
// Used by CLI tooling (such as economyd codes generate) and Service.RegisterUniqueCodes.
func RegisterUniqueCodesInStore(ctx context.Context, store economy.RecordStore, campaignID string, codes []string) (int, error) {
	if store == nil {
		return 0, errors.New("inbox: nil store")
	}
	if !validID(campaignID) {
		return 0, ErrUnknownCampaign
	}
	inserted := 0
	for _, raw := range codes {
		if !ValidateCheckDigit(raw) {
			return inserted, fmt.Errorf("inbox: code %q failed Crockford Base32 check-digit validation", raw)
		}
		norm := NormalizeCode(raw)
		key := uniqueCodeKey(norm)
		recVal, err := json.Marshal(storedUniqueCode{CampaignID: campaignID})
		if err != nil {
			return inserted, err
		}
		err = store.Apply(ctx, records.Tx{Puts: []records.Put{{
			Record: records.Record{
				Owner:      SystemOwner,
				Collection: CollectionCodeUnique,
				Key:        key,
				Value:      recVal,
				Read:       records.Private,
				Write:      records.Private,
			},
			Expected: 0,
		}}})
		if err == nil {
			inserted++
			continue
		}
		if errors.Is(err, records.ErrChanged) {
			existingRec, gerr := store.Get(ctx, SystemOwner, CollectionCodeUnique, key)
			if gerr != nil {
				return inserted, fmt.Errorf("%w: read unique code: %v", ErrUnavailable, gerr)
			}
			var existing storedUniqueCode
			if err := json.Unmarshal(existingRec.Value, &existing); err != nil {
				return inserted, fmt.Errorf("%w: decode unique code: %v", ErrUnavailable, err)
			}
			if existing.CampaignID == campaignID {
				continue
			}
			return inserted, fmt.Errorf("inbox: code %q is already registered for campaign %q", raw, existing.CampaignID)
		}
		return inserted, fmt.Errorf("%w: register unique code: %v", ErrUnavailable, err)
	}
	return inserted, nil
}

// GenerateUniqueCodes generates count distinct Crockford Base32 codes with a GF(32) check digit,
// registers them in the backing store for campaignID, and returns the formatted codes.
func (s *Service) GenerateUniqueCodes(ctx context.Context, campaignID string, count int, length int) ([]string, error) {
	camp, ok := s.campaigns[campaignID]
	if !ok {
		return nil, ErrUnknownCampaign
	}
	if camp.Kind != CodeKindUnique {
		return nil, fmt.Errorf("inbox: campaign %q is %q, want %q", campaignID, camp.Kind, CodeKindUnique)
	}
	codes, err := GenerateCodes(count, length, s.rng)
	if err != nil {
		return nil, err
	}
	if _, err := RegisterUniqueCodesInStore(ctx, s.store, campaignID, codes); err != nil {
		return nil, err
	}
	return codes, nil
}

// DisableCampaign persistently disables campaignID so subsequent redemptions fail with ErrCodeDisabled.
func (s *Service) DisableCampaign(ctx context.Context, campaignID, actor, reason string) error {
	if _, ok := s.campaigns[campaignID]; !ok {
		return ErrUnknownCampaign
	}
	if len(reason) > maxReasonLength || !utf8.ValidString(reason) || hasControlChar(reason) {
		return fmt.Errorf("%w: invalid reason", ErrInvalidMessage)
	}
	for range maxTxRetries {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := s.now().UTC()
		var st storedCampaignState
		var ver int64
		rec, err := s.store.Get(ctx, SystemOwner, CollectionCodeCampaign, campaignID)
		if err == nil {
			if err := json.Unmarshal(rec.Value, &st); err != nil {
				return s.storeErr("decode campaign state", err)
			}
			ver = rec.Version
		} else if !errors.Is(err, records.ErrNotFound) {
			return s.storeErr("read campaign state", err)
		}
		if st.Disabled {
			return nil
		}
		st.Disabled = true
		st.DisabledBy = actor
		st.DisabledReason = reason
		st.DisabledAt = &now
		raw, err := json.Marshal(st)
		if err != nil {
			return err
		}
		err = s.store.Apply(ctx, records.Tx{Puts: []records.Put{{
			Record: records.Record{
				Owner:      SystemOwner,
				Collection: CollectionCodeCampaign,
				Key:        campaignID,
				Value:      raw,
				Read:       records.Private,
				Write:      records.Private,
			},
			Expected: ver,
		}}})
		if err == nil {
			return nil
		}
		if errors.Is(err, records.ErrChanged) {
			runtime.Gosched()
			continue
		}
		return s.storeErr("disable campaign", err)
	}
	return fmt.Errorf("%w: concurrent write retries exhausted", ErrUnavailable)
}

// Redeem validates and redeems rawCode for account, enforcing per-account and per-IP rate limits,
// campaign validity windows, disabled state, total and per-account limits, and single-use uniqueness.
// On success, the campaign's reward is granted atomically through economy.Service with the canonical code
// as the economy idempotency key.
func (s *Service) Redeem(ctx context.Context, account, rawCode, clientIP string) (RedeemResult, error) {
	if err := validateAccount(account); err != nil {
		return RedeemResult{}, err
	}
	now := s.now().UTC()

	// Enforce rate limits before looking up the code so brute-force callers cannot probe valid vs invalid codes.
	if ok, wait := s.acctLimiter.allow(account, now); !ok {
		return RedeemResult{}, &RateLimitError{RetryAfter: wait}
	}
	if clientIP != "" {
		if ok, wait := s.ipLimiter.allow(clientIP, now); !ok {
			return RedeemResult{}, &RateLimitError{RetryAfter: wait}
		}
	}

	// Resolve whether rawCode matches a shared campaign or a registered unique code.
	sharedNorm := normalizeSharedCode(rawCode)
	if sharedNorm == "" {
		return RedeemResult{}, ErrCodeUnknown
	}
	sharedCampaignID, isShared := s.sharedByCode[sharedNorm]

	var uniqueNorm, uniqueKey string
	if !isShared {
		if !ValidateCheckDigit(rawCode) {
			return RedeemResult{}, ErrCodeUnknown
		}
		uniqueNorm = NormalizeCode(rawCode)
		uniqueKey = uniqueCodeKey(uniqueNorm)
	}

	for range maxTxRetries {
		if err := ctx.Err(); err != nil {
			return RedeemResult{}, err
		}
		now = s.now().UTC()

		var (
			campaignID string
			uniqueRec  storedUniqueCode
			uniqueVer  int64
			baseKey    string
			display    string
		)
		if isShared {
			campaignID = sharedCampaignID
			baseKey = sharedNorm
			display = sharedNorm
		} else {
			rec, err := s.store.Get(ctx, SystemOwner, CollectionCodeUnique, uniqueKey)
			if errors.Is(err, records.ErrNotFound) {
				return RedeemResult{}, ErrCodeUnknown
			}
			if err != nil {
				return RedeemResult{}, s.storeErr("read unique code", err)
			}
			if err := json.Unmarshal(rec.Value, &uniqueRec); err != nil {
				return RedeemResult{}, s.storeErr("decode unique code", err)
			}
			if uniqueRec.RedeemedBy != "" {
				return RedeemResult{}, ErrCodeUsed
			}
			campaignID = uniqueRec.CampaignID
			uniqueVer = rec.Version
			baseKey = uniqueNorm
			display = FormatCode(uniqueNorm)
		}

		camp, ok := s.campaigns[campaignID]
		if !ok {
			return RedeemResult{}, ErrCodeUnknown
		}

		var campState storedCampaignState
		var campVer int64
		crec, err := s.store.Get(ctx, SystemOwner, CollectionCodeCampaign, campaignID)
		if err == nil {
			if err := json.Unmarshal(crec.Value, &campState); err != nil {
				return RedeemResult{}, s.storeErr("decode campaign state", err)
			}
			campVer = crec.Version
		} else if !errors.Is(err, records.ErrNotFound) {
			return RedeemResult{}, s.storeErr("read campaign state", err)
		}

		if camp.Disabled || campState.Disabled {
			return RedeemResult{}, ErrCodeDisabled
		}
		if now.Before(camp.Start) || !now.Before(camp.End) {
			return RedeemResult{}, ErrCodeExpired
		}
		if camp.TotalLimit > 0 && campState.TotalRedeemed >= camp.TotalLimit {
			return RedeemResult{}, ErrCodeLimit
		}

		var acctState storedAccountCodeState
		var acctVer int64
		arec, err := s.store.Get(ctx, account, CollectionCodeAccount, campaignID)
		if err == nil {
			if err := json.Unmarshal(arec.Value, &acctState); err != nil {
				return RedeemResult{}, s.storeErr("decode account code state", err)
			}
			acctVer = arec.Version
		} else if !errors.Is(err, records.ErrNotFound) {
			return RedeemResult{}, s.storeErr("read account code state", err)
		}

		perAcctLimit := camp.PerAccountLimit
		if perAcctLimit <= 0 {
			perAcctLimit = 1
		}
		if acctState.Count >= perAcctLimit {
			return RedeemResult{}, ErrCodeLimit
		}

		idempKey := baseKey
		if isShared && acctState.Count > 0 {
			idempKey = fmt.Sprintf("%s#%d", baseKey, acctState.Count+1)
		}

		grantTx, entry, _, err := s.econ.PlanGrantBundle(ctx, account, camp.Currencies, camp.Items, idempKey, "code:"+camp.ID)
		if err != nil {
			return RedeemResult{}, err
		}

		campState.TotalRedeemed++
		campRaw, err := json.Marshal(campState)
		if err != nil {
			return RedeemResult{}, err
		}
		acctState.Count++
		acctRaw, err := json.Marshal(acctState)
		if err != nil {
			return RedeemResult{}, err
		}

		combined := grantTx
		combined.Puts = append(slices.Clone(grantTx.Puts),
			records.Put{
				Record: records.Record{
					Owner:      SystemOwner,
					Collection: CollectionCodeCampaign,
					Key:        campaignID,
					Value:      campRaw,
					Read:       records.Private,
					Write:      records.Private,
				},
				Expected: campVer,
			},
			records.Put{
				Record: records.Record{
					Owner:      account,
					Collection: CollectionCodeAccount,
					Key:        campaignID,
					Value:      acctRaw,
					Read:       records.Private,
					Write:      records.Private,
				},
				Expected: acctVer,
			},
		)
		if !isShared {
			uniqueRec.RedeemedBy = account
			uniqueRec.RedeemedAt = &now
			uRaw, err := json.Marshal(uniqueRec)
			if err != nil {
				return RedeemResult{}, err
			}
			combined.Puts = append(combined.Puts, records.Put{
				Record: records.Record{
					Owner:      SystemOwner,
					Collection: CollectionCodeUnique,
					Key:        uniqueKey,
					Value:      uRaw,
					Read:       records.Private,
					Write:      records.Private,
				},
				Expected: uniqueVer,
			})
		}

		err = s.store.Apply(ctx, combined)
		if err == nil {
			return RedeemResult{
				CampaignID: camp.ID,
				Code:       display,
				Entry:      entry,
			}, nil
		}
		if errors.Is(err, records.ErrChanged) {
			runtime.Gosched()
			continue
		}
		return RedeemResult{}, s.storeErr("redeem code", err)
	}
	return RedeemResult{}, fmt.Errorf("%w: concurrent write retries exhausted", ErrUnavailable)
}
