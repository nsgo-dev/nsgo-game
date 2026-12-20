package economy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/records"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
)

// Limits of service requests and queries.
const (
	// MaxAccountLength is the longest account ID in bytes: the longest token subject.
	MaxAccountLength = authtoken.MaxSubjectBytes
	// MaxKeyLength is the longest idempotency key in bytes.
	MaxKeyLength = 128
	// MaxReasonLength is the longest reason string in bytes.
	MaxReasonLength = 256
	// DefaultHistoryLimit is how many ledger entries History returns when limit is 0.
	DefaultHistoryLimit = 50
	// MaxHistoryLimit is the most ledger entries History returns in one page.
	MaxHistoryLimit = 200
	// maxTxRetries bounds optimistic compare-and-set retries on records.ErrChanged.
	maxTxRetries = 128
)

// EntryKind classifies one append-only ledger entry.
type EntryKind string

const (
	EntryGrant          EntryKind = "grant"
	EntrySpend          EntryKind = "spend"
	EntryExchange       EntryKind = "exchange"
	EntryPurchaseCredit EntryKind = "purchase_credit"
	EntryPurchaseRevoke EntryKind = "purchase_revoke"
	EntryAdminGrant     EntryKind = "admin_grant"
	EntryAdminDebit     EntryKind = "admin_debit"
)

// PurchaseStatus records whether a store transaction ID is credited or revoked.
type PurchaseStatus string

const (
	PurchaseCredited PurchaseStatus = "credited"
	PurchaseRevoked  PurchaseStatus = "revoked"
)

// BalanceDelta records one currency change and the balance immediately after it.
type BalanceDelta struct {
	Currency string `json:"currency"`
	Amount   int64  `json:"amount"`
	Balance  int64  `json:"balance"`
}

// ItemDelta records one item quantity change and the quantity immediately after it.
type ItemDelta struct {
	Item     string `json:"item"`
	Amount   int64  `json:"amount"`
	Quantity int64  `json:"quantity"`
}

// AccountState is a snapshot of one account's balances, inventory and ledger sequence.
type AccountState struct {
	Account   string           `json:"account"`
	Balances  map[string]int64 `json:"balances"`
	Inventory map[string]int64 `json:"inventory"`
	Sequence  int64            `json:"sequence"`
}

// LedgerEntry is one immutable entry in an account's append-only transaction history.
type LedgerEntry struct {
	Seq        int64          `json:"seq"`
	Kind       EntryKind      `json:"kind"`
	Key        string         `json:"key"`
	CatalogID  string         `json:"catalogId,omitempty"`
	ProductID  string         `json:"productId,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Actor      string         `json:"actor,omitempty"`
	Currencies []BalanceDelta `json:"currencies,omitempty"`
	Items      []ItemDelta    `json:"items,omitempty"`
	Created    time.Time      `json:"created"`
}

// LedgerPage is one page of an account's transaction history, newest first.
type LedgerPage struct {
	Entries    []LedgerEntry `json:"entries"`
	NextCursor int64         `json:"nextCursor,omitempty"`
}

// PurchaseResult is the outcome of CreditPurchase or RevokePurchase.
type PurchaseResult struct {
	TransactionID string         `json:"transactionId"`
	ProductID     string         `json:"productId,omitempty"`
	Account       string         `json:"account,omitempty"`
	Status        PurchaseStatus `json:"status"`
	Quantity      int            `json:"quantity,omitempty"`
	Currencies    []BalanceDelta `json:"currencies,omitempty"`
	Items         []ItemDelta    `json:"items,omitempty"`
	Entry         *LedgerEntry   `json:"entry,omitempty"`
}

// Options configures New.
type Options struct {
	// Store persists server-owned records; required.
	Store RecordStore
	// Tokens verifies player bearer tokens for Handler (audience Config.TokenAudience). Build with authtoken.NewVerifierFor; New refuses a verifier that accepts game server tokens or another audience.
	Tokens *authtoken.Verifier
	// ServerTokens verifies game server / backend service bearer tokens for server routes (audience Config.ServerTokenAudience). When nil and Config.ServerKeys is non-empty, New builds a verifier from Config.ServerKeys automatically.
	ServerTokens *authtoken.Verifier
	// AppStore verifies StoreKit 2 JWS transactions and App Store Server Notifications V2 payloads. Optional; purchase verification and App Store webhook routes fail closed with ErrStoreNotConfigured when nil.
	AppStore *storeverify.AppStore
	// Logger receives store and webhook errors; nil discards them.
	Logger *slog.Logger
	// Now is the service's clock; nil uses time.Now.
	Now func() time.Time
	// Stats, when set, counts accounts and ledger entries for metrics (used by economyd with a SQLite reader handle).
	Stats func(context.Context) (Stats, error)
}

// Service is the server-owned wallet and inventory service. Every mutation runs inside an atomic records.Tx over its RecordStore. It is safe for concurrent use.
type Service struct {
	cfg          Config
	store        RecordStore
	tokens       *authtoken.Verifier
	serverTokens *authtoken.Verifier
	appStore     *storeverify.AppStore
	log          *slog.Logger
	now          func() time.Time
	statsFn      func(context.Context) (Stats, error)

	currencies map[string]Currency
	items      map[string]Item
	exchanges  map[string]CatalogExchange
	products   map[string]Product

	statsMu    sync.Mutex
	statsCache Stats
	statsAt    time.Time
}

// New validates cfg and opts and returns a Service.
func New(cfg Config, opts Options) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if opts.Store == nil {
		return nil, errors.New("economy: Options.Store is required")
	}
	if opts.Tokens != nil {
		wantAud := cfg.TokenAudience()
		if opts.Tokens.Audience() != wantAud {
			return nil, fmt.Errorf("economy: player token verifier audience %q does not match config audience %q", opts.Tokens.Audience(), wantAud)
		}
		if opts.Tokens.AcceptsGameServerTokens() {
			return nil, errors.New("economy: player token verifier must not accept game server tokens; build it with authtoken.NewVerifierFor for the economy audience")
		}
	}
	srvTokens := opts.ServerTokens
	if srvTokens == nil && len(cfg.ServerKeys) > 0 {
		ks := &authtoken.KeySet{
			Version:  authtoken.KeySetVersion,
			Issuer:   cfg.ServerTokenIssuer(),
			Audience: cfg.ServerTokenAudience(),
			Keys:     slices.Clone(cfg.ServerKeys),
		}
		v, err := authtoken.NewVerifierFor(ks, cfg.ServerTokenAudience())
		if err != nil {
			return nil, fmt.Errorf("economy: server keys: %w", err)
		}
		srvTokens = v
	}
	if srvTokens != nil {
		wantSrvAud := cfg.ServerTokenAudience()
		if srvTokens.Audience() != wantSrvAud {
			return nil, fmt.Errorf("economy: server token verifier audience %q does not match config serverAudience %q", srvTokens.Audience(), wantSrvAud)
		}
		if srvTokens.Audience() == cfg.TokenAudience() {
			return nil, errors.New("economy: server token audience must differ from player audience")
		}
		if srvTokens.Audience() == authtoken.AccountServiceAudience || srvTokens.Audience() == authtoken.AdminAudience {
			return nil, fmt.Errorf("economy: server token audience %q is reserved", srvTokens.Audience())
		}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	s := &Service{
		cfg:          cfg,
		store:        opts.Store,
		tokens:       opts.Tokens,
		serverTokens: srvTokens,
		appStore:     opts.AppStore,
		log:          opts.Logger,
		now:          now,
		statsFn:      opts.Stats,
		currencies:   make(map[string]Currency, len(cfg.Currencies)),
		items:        make(map[string]Item, len(cfg.Items)),
		exchanges:    make(map[string]CatalogExchange, len(cfg.Exchanges)),
		products:     make(map[string]Product, len(cfg.Products)),
	}
	for _, c := range cfg.Currencies {
		s.currencies[c.ID] = c
	}
	for _, it := range cfg.Items {
		s.items[it.ID] = it
	}
	for _, ex := range cfg.Exchanges {
		s.exchanges[ex.ID] = ex
	}
	for _, p := range cfg.Products {
		s.products[p.ID] = p
	}
	return s, nil
}

// Config returns a copy of the service's validated configuration.
func (s *Service) Config() Config { return s.cfg }

// Store returns the underlying RecordStore.
func (s *Service) Store() RecordStore { return s.store }

// Stats returns coarse store counts, cached for 15 seconds.
func (s *Service) Stats(ctx context.Context) (Stats, error) {
	if s.statsFn == nil {
		return Stats{}, nil
	}
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	now := s.now()
	if !s.statsAt.IsZero() && now.Sub(s.statsAt) < 15*time.Second {
		return s.statsCache, nil
	}
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := s.statsFn(qctx)
	if err != nil {
		return Stats{}, err
	}
	s.statsCache = st
	s.statsAt = now
	return st, nil
}

// walletState is the JSON payload stored under CollectionWallet / WalletKey.
type walletState struct {
	Balances  map[string]int64 `json:"balances,omitempty"`
	Inventory map[string]int64 `json:"inventory,omitempty"`
	Seq       int64            `json:"seq"`
}

type idempotencyRecord struct {
	Kind      EntryKind   `json:"kind"`
	CatalogID string      `json:"catalogId,omitempty"`
	SpendCur  []Amount    `json:"spendCurrencies,omitempty"`
	SpendItem []Amount    `json:"spendItems,omitempty"`
	GrantCur  []Amount    `json:"grantCurrencies,omitempty"`
	GrantItem []Amount    `json:"grantItems,omitempty"`
	Entry     LedgerEntry `json:"entry"`
}

type purchaseRecord struct {
	TransactionID      string          `json:"transactionId"`
	ProductID          string          `json:"productId,omitempty"`
	Account            string          `json:"account,omitempty"`
	Status             PurchaseStatus  `json:"status"`
	Quantity           int             `json:"quantity,omitempty"`
	CreditedCurrencies []Amount        `json:"creditedCurrencies,omitempty"`
	CreditedItems      []Amount        `json:"creditedItems,omitempty"`
	CreditResult       *PurchaseResult `json:"creditResult,omitempty"`
	RevokeResult       *PurchaseResult `json:"revokeResult,omitempty"`
	CreditedAt         time.Time       `json:"creditedAt,omitempty"`
	RevokedAt          time.Time       `json:"revokedAt,omitempty"`
}

type mutationSpec struct {
	kind      EntryKind
	key       string
	catalogID string
	productID string
	reason    string
	actor     string
	spendCur  []Amount
	spendItem []Amount
	grantCur  []Amount
	grantItem []Amount
}

// validateAccount checks account by the token subject rule every online service shares, authtoken.ValidSubject, and refuses SystemOwner.
func validateAccount(account string) error {
	if account == SystemOwner || authtoken.ValidSubject(account) != nil {
		return ErrInvalidAccount
	}
	return nil
}

func validateKey(key string) error {
	if len(key) == 0 || len(key) > MaxKeyLength || !utf8.ValidString(key) {
		return ErrInvalidAmount
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return ErrInvalidAmount
		}
	}
	return nil
}

func validateReason(reason string) error {
	if len(reason) > MaxReasonLength || !utf8.ValidString(reason) {
		return ErrInvalidReason
	}
	for _, r := range reason {
		if r < 0x20 || r == 0x7f {
			return ErrInvalidReason
		}
	}
	return nil
}

func historyKey(seq int64) string {
	return fmt.Sprintf("%020d", seq)
}

func (s *Service) readWallet(ctx context.Context, account string) (walletState, int64, error) {
	rec, err := s.store.Get(ctx, account, CollectionWallet, WalletKey)
	if errors.Is(err, records.ErrNotFound) {
		return walletState{
			Balances:  map[string]int64{},
			Inventory: map[string]int64{},
		}, 0, nil
	}
	if err != nil {
		return walletState{}, 0, s.storeErr("read wallet", err)
	}
	var st walletState
	if err := json.Unmarshal(rec.Value, &st); err != nil {
		return walletState{}, 0, s.storeErr("decode wallet", err)
	}
	if st.Balances == nil {
		st.Balances = map[string]int64{}
	}
	if st.Inventory == nil {
		st.Inventory = map[string]int64{}
	}
	return st, rec.Version, nil
}

func (s *Service) storeErr(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if s.log != nil {
		s.log.Error("economy: store error", "op", op, "err", err)
	}
	return fmt.Errorf("%w: %s: %v", ErrUnavailable, op, err)
}

// Balance returns account's current balance of currency, or ErrUnknownCurrency.
func (s *Service) Balance(ctx context.Context, account, currency string) (int64, error) {
	if err := validateAccount(account); err != nil {
		return 0, err
	}
	if _, ok := s.currencies[currency]; !ok {
		return 0, ErrUnknownCurrency
	}
	st, _, err := s.readWallet(ctx, account)
	if err != nil {
		return 0, err
	}
	return st.Balances[currency], nil
}

// Balances returns account's balances for all configured currencies.
func (s *Service) Balances(ctx context.Context, account string) (map[string]int64, error) {
	st, err := s.State(ctx, account)
	if err != nil {
		return nil, err
	}
	return st.Balances, nil
}

// Inventory returns account's quantities for all configured items (including 0 for unheld configured items, or current quantities).
func (s *Service) Inventory(ctx context.Context, account string) (map[string]int64, error) {
	st, err := s.State(ctx, account)
	if err != nil {
		return nil, err
	}
	return st.Inventory, nil
}

// State returns account's balances across all configured currencies, inventory across all held/configured items, and current ledger sequence.
func (s *Service) State(ctx context.Context, account string) (AccountState, error) {
	if err := validateAccount(account); err != nil {
		return AccountState{}, err
	}
	st, _, err := s.readWallet(ctx, account)
	if err != nil {
		return AccountState{}, err
	}
	bals := make(map[string]int64, len(s.cfg.Currencies))
	for _, c := range s.cfg.Currencies {
		bals[c.ID] = st.Balances[c.ID]
	}
	inv := make(map[string]int64, len(s.cfg.Items))
	for _, it := range s.cfg.Items {
		if q := st.Inventory[it.ID]; q > 0 {
			inv[it.ID] = q
		}
	}
	return AccountState{
		Account:   account,
		Balances:  bals,
		Inventory: inv,
		Sequence:  st.Seq,
	}, nil
}

// History returns account's append-only transaction history, newest first.
// When beforeSeq > 0, only entries with Seq < beforeSeq are returned.
// limit defaults to DefaultHistoryLimit when 0 and must be at most MaxHistoryLimit.
func (s *Service) History(ctx context.Context, account string, limit int, beforeSeq int64) (LedgerPage, error) {
	if err := validateAccount(account); err != nil {
		return LedgerPage{}, err
	}
	if limit < 0 || limit > MaxHistoryLimit || beforeSeq < 0 {
		return LedgerPage{}, ErrInvalidQuery
	}
	if limit == 0 {
		limit = DefaultHistoryLimit
	}
	recs, err := s.store.List(ctx, account, CollectionHistory)
	if err != nil {
		return LedgerPage{}, s.storeErr("list history", err)
	}
	entries := make([]LedgerEntry, 0, min(limit, len(recs)))
	var nextCursor int64
	for i := len(recs) - 1; i >= 0; i-- {
		var e LedgerEntry
		if err := json.Unmarshal(recs[i].Value, &e); err != nil {
			return LedgerPage{}, s.storeErr("decode history", err)
		}
		if beforeSeq > 0 && e.Seq >= beforeSeq {
			continue
		}
		if len(entries) == limit {
			nextCursor = entries[len(entries)-1].Seq
			break
		}
		entries = append(entries, e)
	}
	return LedgerPage{Entries: entries, NextCursor: nextCursor}, nil
}

// Grant adds amount of currency to account under idempotency key.
func (s *Service) Grant(ctx context.Context, account, currency string, amount int64, key, reason string) (LedgerEntry, error) {
	return s.grantWithActor(ctx, account, []Amount{{ID: currency, Amount: amount}}, nil, key, reason, EntryGrant, "server")
}

// GrantItem adds amount of item to account's inventory under idempotency key.
func (s *Service) GrantItem(ctx context.Context, account, item string, amount int64, key, reason string) (LedgerEntry, error) {
	return s.grantWithActor(ctx, account, nil, []Amount{{ID: item, Amount: amount}}, key, reason, EntryGrant, "server")
}

// GrantBundle atomically grants multiple currencies and/or items to account under idempotency key.
func (s *Service) GrantBundle(ctx context.Context, account string, currencies, items []Amount, key, reason string) (LedgerEntry, error) {
	return s.grantWithActor(ctx, account, currencies, items, key, reason, EntryGrant, "server")
}

// AdminGrant adds amount of currency to account on behalf of an operator, requiring a non-empty reason.
func (s *Service) AdminGrant(ctx context.Context, account, currency string, amount int64, key, reason, actor string) (LedgerEntry, error) {
	if reason == "" {
		return LedgerEntry{}, ErrInvalidReason
	}
	return s.grantWithActor(ctx, account, []Amount{{ID: currency, Amount: amount}}, nil, key, reason, EntryAdminGrant, actor)
}

func (s *Service) grantWithActor(ctx context.Context, account string, currencies, items []Amount, key, reason string, kind EntryKind, actor string) (LedgerEntry, error) {
	if len(currencies) == 0 && len(items) == 0 {
		return LedgerEntry{}, ErrInvalidAmount
	}
	cur, err := s.normalizeCurrencies(currencies)
	if err != nil {
		return LedgerEntry{}, err
	}
	it, err := s.normalizeItems(items)
	if err != nil {
		return LedgerEntry{}, err
	}
	return s.applyMutation(ctx, account, mutationSpec{
		kind:      kind,
		key:       key,
		reason:    reason,
		actor:     actor,
		grantCur:  cur,
		grantItem: it,
	})
}

// Spend removes amount of currency from account under idempotency key; fails with ErrInsufficient if the balance would go below zero.
func (s *Service) Spend(ctx context.Context, account, currency string, amount int64, key, reason string) (LedgerEntry, error) {
	return s.spendWithActor(ctx, account, []Amount{{ID: currency, Amount: amount}}, nil, key, reason, EntrySpend, "server")
}

// SpendItem removes amount of item from account's inventory under idempotency key; fails with ErrInsufficient if the quantity would go below zero.
func (s *Service) SpendItem(ctx context.Context, account, item string, amount int64, key, reason string) (LedgerEntry, error) {
	return s.spendWithActor(ctx, account, nil, []Amount{{ID: item, Amount: amount}}, key, reason, EntrySpend, "server")
}

// AdminDebit removes amount of currency from account on behalf of an operator, requiring a non-empty reason; fails with ErrInsufficient if the balance would go below zero.
func (s *Service) AdminDebit(ctx context.Context, account, currency string, amount int64, key, reason, actor string) (LedgerEntry, error) {
	if reason == "" {
		return LedgerEntry{}, ErrInvalidReason
	}
	return s.spendWithActor(ctx, account, []Amount{{ID: currency, Amount: amount}}, nil, key, reason, EntryAdminDebit, actor)
}

func (s *Service) spendWithActor(ctx context.Context, account string, currencies, items []Amount, key, reason string, kind EntryKind, actor string) (LedgerEntry, error) {
	if len(currencies) == 0 && len(items) == 0 {
		return LedgerEntry{}, ErrInvalidAmount
	}
	cur, err := s.normalizeCurrencies(currencies)
	if err != nil {
		return LedgerEntry{}, err
	}
	it, err := s.normalizeItems(items)
	if err != nil {
		return LedgerEntry{}, err
	}
	return s.applyMutation(ctx, account, mutationSpec{
		kind:      kind,
		key:       key,
		reason:    reason,
		actor:     actor,
		spendCur:  cur,
		spendItem: it,
	})
}

// Exchange atomically spends amount of from and grants receive of to for account under idempotency key.
func (s *Service) Exchange(ctx context.Context, account, from, to string, amount, receive int64, key, reason string) (LedgerEntry, error) {
	return s.exchangeWithActor(ctx, account, from, to, amount, receive, key, reason, "server")
}

func (s *Service) exchangeWithActor(ctx context.Context, account, from, to string, amount, receive int64, key, reason, actor string) (LedgerEntry, error) {
	if from == to {
		return LedgerEntry{}, ErrInvalidAmount
	}
	sp, err := s.normalizeCurrencies([]Amount{{ID: from, Amount: amount}})
	if err != nil {
		return LedgerEntry{}, err
	}
	gr, err := s.normalizeCurrencies([]Amount{{ID: to, Amount: receive}})
	if err != nil {
		return LedgerEntry{}, err
	}
	return s.applyMutation(ctx, account, mutationSpec{
		kind:     EntryExchange,
		key:      key,
		reason:   reason,
		actor:    actor,
		spendCur: sp,
		grantCur: gr,
	})
}

// CatalogExchange executes a catalog-defined exchange from Config.Exchanges for account under idempotency key.
func (s *Service) CatalogExchange(ctx context.Context, account, exchangeID, key string) (LedgerEntry, error) {
	ex, ok := s.exchanges[exchangeID]
	if !ok {
		return LedgerEntry{}, ErrUnknownExchange
	}
	spCur, err := s.normalizeCurrencies(ex.SpendCurrencies)
	if err != nil {
		return LedgerEntry{}, err
	}
	spItem, err := s.normalizeItems(ex.SpendItems)
	if err != nil {
		return LedgerEntry{}, err
	}
	grCur, err := s.normalizeCurrencies(ex.GrantCurrencies)
	if err != nil {
		return LedgerEntry{}, err
	}
	grItem, err := s.normalizeItems(ex.GrantItems)
	if err != nil {
		return LedgerEntry{}, err
	}
	return s.applyMutation(ctx, account, mutationSpec{
		kind:      EntryExchange,
		key:       key,
		catalogID: ex.ID,
		actor:     "player",
		spendCur:  spCur,
		spendItem: spItem,
		grantCur:  grCur,
		grantItem: grItem,
	})
}

// PlanGrant prepares a records.Tx for granting amount of currency to account under idempotency key without applying it, so callers such as match result commits can append additional record puts or deletes and commit everything in one atomic RecordStore.Apply.
// If key was already applied for the same grant, replayed is true and tx is empty. If Store.Apply returns records.ErrChanged, call PlanGrant again to rebuild against the latest version.
func (s *Service) PlanGrant(ctx context.Context, account, currency string, amount int64, key, reason string) (records.Tx, LedgerEntry, bool, error) {
	return s.PlanGrantBundle(ctx, account, []Amount{{ID: currency, Amount: amount}}, nil, key, reason)
}

// PlanGrantBundle prepares a records.Tx for atomically granting currencies and/or items to account under idempotency key without applying it, so callers such as inbox claims or code redemptions can append additional record puts or deletes and commit everything in one atomic RecordStore.Apply.
// If key was already applied for the same bundle, replayed is true and tx is empty. If Store.Apply returns records.ErrChanged, call PlanGrantBundle again to rebuild against the latest version.
func (s *Service) PlanGrantBundle(ctx context.Context, account string, currencies, items []Amount, key, reason string) (records.Tx, LedgerEntry, bool, error) {
	if len(currencies) == 0 && len(items) == 0 {
		return records.Tx{}, LedgerEntry{}, false, ErrInvalidAmount
	}
	cur, err := s.normalizeCurrencies(currencies)
	if err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}
	it, err := s.normalizeItems(items)
	if err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}
	return s.planMutation(ctx, account, mutationSpec{
		kind:      EntryGrant,
		key:       key,
		reason:    reason,
		actor:     "server",
		grantCur:  cur,
		grantItem: it,
	})
}

func (s *Service) normalizeCurrencies(in []Amount) ([]Amount, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]Amount, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, a := range in {
		if _, ok := s.currencies[a.ID]; !ok {
			return nil, ErrUnknownCurrency
		}
		if a.Amount <= 0 || seen[a.ID] {
			return nil, ErrInvalidAmount
		}
		seen[a.ID] = true
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Service) normalizeItems(in []Amount) ([]Amount, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]Amount, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, a := range in {
		if _, ok := s.items[a.ID]; !ok {
			return nil, ErrUnknownItem
		}
		if a.Amount <= 0 || seen[a.ID] {
			return nil, ErrInvalidAmount
		}
		seen[a.ID] = true
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func sameFingerprint(a, b idempotencyRecord) bool {
	return a.Kind == b.Kind &&
		a.CatalogID == b.CatalogID &&
		slices.Equal(a.SpendCur, b.SpendCur) &&
		slices.Equal(a.SpendItem, b.SpendItem) &&
		slices.Equal(a.GrantCur, b.GrantCur) &&
		slices.Equal(a.GrantItem, b.GrantItem)
}

func (s *Service) applyMutation(ctx context.Context, account string, spec mutationSpec) (LedgerEntry, error) {
	for attempt := 0; attempt < maxTxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return LedgerEntry{}, err
		}
		tx, entry, replayed, err := s.planMutation(ctx, account, spec)
		if err != nil {
			return LedgerEntry{}, err
		}
		if replayed {
			return entry, nil
		}
		err = s.store.Apply(ctx, tx)
		if err == nil {
			return entry, nil
		}
		if errors.Is(err, records.ErrChanged) {
			runtime.Gosched()
			continue
		}
		return LedgerEntry{}, s.storeErr("apply mutation", err)
	}
	return LedgerEntry{}, fmt.Errorf("%w: concurrent write retries exhausted", ErrUnavailable)
}

func (s *Service) planMutation(ctx context.Context, account string, spec mutationSpec) (records.Tx, LedgerEntry, bool, error) {
	if err := validateAccount(account); err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}
	if err := validateKey(spec.key); err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}
	if err := validateReason(spec.reason); err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}

	want := idempotencyRecord{
		Kind:      spec.kind,
		CatalogID: spec.catalogID,
		SpendCur:  spec.spendCur,
		SpendItem: spec.spendItem,
		GrantCur:  spec.grantCur,
		GrantItem: spec.grantItem,
	}

	idempRec, err := s.store.Get(ctx, account, CollectionIdempotency, spec.key)
	if err == nil {
		var prior idempotencyRecord
		if err := json.Unmarshal(idempRec.Value, &prior); err != nil {
			return records.Tx{}, LedgerEntry{}, false, s.storeErr("decode idempotency", err)
		}
		if !sameFingerprint(prior, want) {
			return records.Tx{}, LedgerEntry{}, false, ErrDuplicateKey
		}
		return records.Tx{}, prior.Entry, true, nil
	}
	if !errors.Is(err, records.ErrNotFound) {
		return records.Tx{}, LedgerEntry{}, false, s.storeErr("read idempotency", err)
	}

	st, walletVer, err := s.readWallet(ctx, account)
	if err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}

	// Clone working maps so validation failures leave nothing mutated.
	nextBal := make(map[string]int64, len(st.Balances)+len(spec.grantCur))
	for k, v := range st.Balances {
		nextBal[k] = v
	}
	nextInv := make(map[string]int64, len(st.Inventory)+len(spec.grantItem))
	for k, v := range st.Inventory {
		nextInv[k] = v
	}

	var curDeltas []BalanceDelta
	var itemDeltas []ItemDelta

	for _, sp := range spec.spendCur {
		old := nextBal[sp.ID]
		if old < sp.Amount {
			return records.Tx{}, LedgerEntry{}, false, ErrInsufficient
		}
		next := old - sp.Amount
		nextBal[sp.ID] = next
		curDeltas = append(curDeltas, BalanceDelta{Currency: sp.ID, Amount: -sp.Amount, Balance: next})
	}
	for _, sp := range spec.spendItem {
		old := nextInv[sp.ID]
		if old < sp.Amount {
			return records.Tx{}, LedgerEntry{}, false, ErrInsufficient
		}
		next := old - sp.Amount
		if next == 0 {
			delete(nextInv, sp.ID)
		} else {
			nextInv[sp.ID] = next
		}
		itemDeltas = append(itemDeltas, ItemDelta{Item: sp.ID, Amount: -sp.Amount, Quantity: next})
	}
	for _, gr := range spec.grantCur {
		old := nextBal[gr.ID]
		capLimit := s.currencies[gr.ID].Cap
		if gr.Amount > math.MaxInt64-old || (capLimit > 0 && old+gr.Amount > capLimit) {
			return records.Tx{}, LedgerEntry{}, false, ErrCapExceeded
		}
		next := old + gr.Amount
		nextBal[gr.ID] = next
		curDeltas = append(curDeltas, BalanceDelta{Currency: gr.ID, Amount: gr.Amount, Balance: next})
	}
	for _, gr := range spec.grantItem {
		old := nextInv[gr.ID]
		capLimit := s.items[gr.ID].Cap
		if gr.Amount > math.MaxInt64-old || (capLimit > 0 && old+gr.Amount > capLimit) {
			return records.Tx{}, LedgerEntry{}, false, ErrCapExceeded
		}
		next := old + gr.Amount
		nextInv[gr.ID] = next
		itemDeltas = append(itemDeltas, ItemDelta{Item: gr.ID, Amount: gr.Amount, Quantity: next})
	}

	seq := st.Seq + 1
	now := s.now().UTC().Truncate(time.Millisecond)
	entry := LedgerEntry{
		Seq:        seq,
		Kind:       spec.kind,
		Key:        spec.key,
		CatalogID:  spec.catalogID,
		ProductID:  spec.productID,
		Reason:     spec.reason,
		Actor:      spec.actor,
		Currencies: curDeltas,
		Items:      itemDeltas,
		Created:    now,
	}
	want.Entry = entry

	nextState := walletState{Balances: nextBal, Inventory: nextInv, Seq: seq}
	stateRaw, err := json.Marshal(nextState)
	if err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}
	idempRaw, err := json.Marshal(want)
	if err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}
	entryRaw, err := json.Marshal(entry)
	if err != nil {
		return records.Tx{}, LedgerEntry{}, false, err
	}

	tx := records.Tx{
		Puts: []records.Put{
			{
				Record: records.Record{
					Owner:      account,
					Collection: CollectionWallet,
					Key:        WalletKey,
					Value:      stateRaw,
					Read:       records.OwnerRead,
					Write:      records.Private,
				},
				Expected: walletVer,
			},
			{
				Record: records.Record{
					Owner:      account,
					Collection: CollectionIdempotency,
					Key:        spec.key,
					Value:      idempRaw,
					Read:       records.Private,
					Write:      records.Private,
				},
				Expected: 0,
			},
			{
				Record: records.Record{
					Owner:      account,
					Collection: CollectionHistory,
					Key:        historyKey(seq),
					Value:      entryRaw,
					Read:       records.OwnerRead,
					Write:      records.Private,
				},
				Expected: 0,
			},
		},
	}
	return tx, entry, false, nil
}

// VerifyAndCreditPurchase verifies a StoreKit 2 JWS transaction with Options.AppStore and credits its configured product contents to account idempotently.
func (s *Service) VerifyAndCreditPurchase(ctx context.Context, account, signedTransaction string) (PurchaseResult, error) {
	if s.appStore == nil {
		return PurchaseResult{}, ErrStoreNotConfigured
	}
	if err := validateAccount(account); err != nil {
		return PurchaseResult{}, err
	}
	if signedTransaction == "" {
		return PurchaseResult{}, ErrInvalidPurchase
	}
	tx, err := s.appStore.VerifyTransaction(signedTransaction)
	if err != nil {
		return PurchaseResult{}, fmt.Errorf("%w: %v", ErrInvalidPurchase, err)
	}
	return s.CreditPurchase(ctx, account, tx)
}

// CreditPurchase grants the configured contents of tx.ProductID (multiplied by tx.Quantity, defaulting 0 to 1) to account, keyed globally by tx.TransactionID so retries return the first result and another account cannot claim the same transaction.
func (s *Service) CreditPurchase(ctx context.Context, account string, tx storeverify.Transaction) (PurchaseResult, error) {
	if err := validateAccount(account); err != nil {
		return PurchaseResult{}, err
	}
	if tx.TransactionID == "" || len(tx.TransactionID) > MaxKeyLength || tx.Quantity < 0 {
		return PurchaseResult{}, ErrInvalidPurchase
	}
	if !tx.RevocationDate.IsZero() {
		return PurchaseResult{}, ErrPurchaseRevoked
	}
	prod, ok := s.products[tx.ProductID]
	if !ok {
		return PurchaseResult{}, ErrUnknownProduct
	}
	qty := tx.Quantity
	if qty == 0 {
		qty = 1
	}
	grantCur, err := scaleAmounts(prod.Currencies, qty)
	if err != nil {
		return PurchaseResult{}, err
	}
	grantItem, err := scaleAmounts(prod.Items, qty)
	if err != nil {
		return PurchaseResult{}, err
	}

	for attempt := 0; attempt < maxTxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return PurchaseResult{}, err
		}
		pRec, err := s.store.Get(ctx, SystemOwner, CollectionPurchase, tx.TransactionID)
		if err == nil {
			var existing purchaseRecord
			if err := json.Unmarshal(pRec.Value, &existing); err != nil {
				return PurchaseResult{}, s.storeErr("decode purchase", err)
			}
			if existing.Status == PurchaseRevoked {
				return PurchaseResult{}, ErrPurchaseRevoked
			}
			if existing.Account != account {
				return PurchaseResult{}, ErrPurchaseClaimed
			}
			if existing.CreditResult != nil {
				return *existing.CreditResult, nil
			}
			return PurchaseResult{
				TransactionID: existing.TransactionID,
				ProductID:     existing.ProductID,
				Account:       existing.Account,
				Status:        existing.Status,
				Quantity:      existing.Quantity,
			}, nil
		}
		if !errors.Is(err, records.ErrNotFound) {
			return PurchaseResult{}, s.storeErr("read purchase", err)
		}

		st, walletVer, err := s.readWallet(ctx, account)
		if err != nil {
			return PurchaseResult{}, err
		}
		nextBal := make(map[string]int64, len(st.Balances)+len(grantCur))
		for k, v := range st.Balances {
			nextBal[k] = v
		}
		nextInv := make(map[string]int64, len(st.Inventory)+len(grantItem))
		for k, v := range st.Inventory {
			nextInv[k] = v
		}

		var curDeltas []BalanceDelta
		for _, gr := range grantCur {
			old := nextBal[gr.ID]
			capLimit := s.currencies[gr.ID].Cap
			if gr.Amount > math.MaxInt64-old || (capLimit > 0 && old+gr.Amount > capLimit) {
				return PurchaseResult{}, ErrCapExceeded
			}
			next := old + gr.Amount
			nextBal[gr.ID] = next
			curDeltas = append(curDeltas, BalanceDelta{Currency: gr.ID, Amount: gr.Amount, Balance: next})
		}
		var itemDeltas []ItemDelta
		for _, gr := range grantItem {
			old := nextInv[gr.ID]
			capLimit := s.items[gr.ID].Cap
			if gr.Amount > math.MaxInt64-old || (capLimit > 0 && old+gr.Amount > capLimit) {
				return PurchaseResult{}, ErrCapExceeded
			}
			next := old + gr.Amount
			nextInv[gr.ID] = next
			itemDeltas = append(itemDeltas, ItemDelta{Item: gr.ID, Amount: gr.Amount, Quantity: next})
		}

		seq := st.Seq + 1
		now := s.now().UTC().Truncate(time.Millisecond)
		entry := LedgerEntry{
			Seq:        seq,
			Kind:       EntryPurchaseCredit,
			Key:        "purchase:" + tx.TransactionID,
			ProductID:  prod.ID,
			Actor:      "store",
			Currencies: curDeltas,
			Items:      itemDeltas,
			Created:    now,
		}
		res := PurchaseResult{
			TransactionID: tx.TransactionID,
			ProductID:     prod.ID,
			Account:       account,
			Status:        PurchaseCredited,
			Quantity:      qty,
			Currencies:    curDeltas,
			Items:         itemDeltas,
			Entry:         &entry,
		}
		prec := purchaseRecord{
			TransactionID:      tx.TransactionID,
			ProductID:          prod.ID,
			Account:            account,
			Status:             PurchaseCredited,
			Quantity:           qty,
			CreditedCurrencies: grantCur,
			CreditedItems:      grantItem,
			CreditResult:       &res,
			CreditedAt:         now,
		}

		stateRaw, err := json.Marshal(walletState{Balances: nextBal, Inventory: nextInv, Seq: seq})
		if err != nil {
			return PurchaseResult{}, err
		}
		entryRaw, err := json.Marshal(entry)
		if err != nil {
			return PurchaseResult{}, err
		}
		precRaw, err := json.Marshal(prec)
		if err != nil {
			return PurchaseResult{}, err
		}

		rtx := records.Tx{
			Puts: []records.Put{
				{
					Record: records.Record{
						Owner:      account,
						Collection: CollectionWallet,
						Key:        WalletKey,
						Value:      stateRaw,
						Read:       records.OwnerRead,
						Write:      records.Private,
					},
					Expected: walletVer,
				},
				{
					Record: records.Record{
						Owner:      account,
						Collection: CollectionHistory,
						Key:        historyKey(seq),
						Value:      entryRaw,
						Read:       records.OwnerRead,
						Write:      records.Private,
					},
					Expected: 0,
				},
				{
					Record: records.Record{
						Owner:      SystemOwner,
						Collection: CollectionPurchase,
						Key:        tx.TransactionID,
						Value:      precRaw,
						Read:       records.Private,
						Write:      records.Private,
					},
					Expected: 0,
				},
			},
		}
		err = s.store.Apply(ctx, rtx)
		if err == nil {
			return res, nil
		}
		if errors.Is(err, records.ErrChanged) {
			runtime.Gosched()
			continue
		}
		return PurchaseResult{}, s.storeErr("credit purchase", err)
	}
	return PurchaseResult{}, fmt.Errorf("%w: concurrent purchase retries exhausted", ErrUnavailable)
}

// RevokePurchase takes back the contents credited for tx.TransactionID (clamping balances and item counts at zero so they never go negative) and marks the transaction revoked.
// If tx.TransactionID was never credited, RevokePurchase records a revocation tombstone so a late CreditPurchase is refused with ErrPurchaseRevoked.
// Replaying RevokePurchase for an already-revoked transaction returns the first revocation result idempotently.
func (s *Service) RevokePurchase(ctx context.Context, tx storeverify.Transaction) (PurchaseResult, error) {
	if tx.TransactionID == "" || len(tx.TransactionID) > MaxKeyLength {
		return PurchaseResult{}, ErrInvalidPurchase
	}

	for attempt := 0; attempt < maxTxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return PurchaseResult{}, err
		}
		now := s.now().UTC().Truncate(time.Millisecond)
		pRec, err := s.store.Get(ctx, SystemOwner, CollectionPurchase, tx.TransactionID)
		if errors.Is(err, records.ErrNotFound) {
			res := PurchaseResult{
				TransactionID: tx.TransactionID,
				ProductID:     tx.ProductID,
				Status:        PurchaseRevoked,
			}
			prec := purchaseRecord{
				TransactionID: tx.TransactionID,
				ProductID:     tx.ProductID,
				Status:        PurchaseRevoked,
				RevokeResult:  &res,
				RevokedAt:     now,
			}
			precRaw, err := json.Marshal(prec)
			if err != nil {
				return PurchaseResult{}, err
			}
			err = s.store.Apply(ctx, records.Tx{
				Puts: []records.Put{{
					Record: records.Record{
						Owner:      SystemOwner,
						Collection: CollectionPurchase,
						Key:        tx.TransactionID,
						Value:      precRaw,
						Read:       records.Private,
						Write:      records.Private,
					},
					Expected: 0,
				}},
			})
			if err == nil {
				return res, nil
			}
			if errors.Is(err, records.ErrChanged) {
				runtime.Gosched()
				continue
			}
			return PurchaseResult{}, s.storeErr("tombstone purchase", err)
		}
		if err != nil {
			return PurchaseResult{}, s.storeErr("read purchase", err)
		}

		var existing purchaseRecord
		if err := json.Unmarshal(pRec.Value, &existing); err != nil {
			return PurchaseResult{}, s.storeErr("decode purchase", err)
		}
		if existing.Status == PurchaseRevoked {
			if existing.RevokeResult != nil {
				return *existing.RevokeResult, nil
			}
			return PurchaseResult{
				TransactionID: existing.TransactionID,
				ProductID:     existing.ProductID,
				Account:       existing.Account,
				Status:        PurchaseRevoked,
				Quantity:      existing.Quantity,
			}, nil
		}

		st, walletVer, err := s.readWallet(ctx, existing.Account)
		if err != nil {
			return PurchaseResult{}, err
		}
		nextBal := make(map[string]int64, len(st.Balances))
		for k, v := range st.Balances {
			nextBal[k] = v
		}
		nextInv := make(map[string]int64, len(st.Inventory))
		for k, v := range st.Inventory {
			nextInv[k] = v
		}

		var curDeltas []BalanceDelta
		for _, cr := range existing.CreditedCurrencies {
			old := nextBal[cr.ID]
			take := min(old, cr.Amount)
			next := old - take
			nextBal[cr.ID] = next
			curDeltas = append(curDeltas, BalanceDelta{Currency: cr.ID, Amount: -take, Balance: next})
		}
		var itemDeltas []ItemDelta
		for _, cr := range existing.CreditedItems {
			old := nextInv[cr.ID]
			take := min(old, cr.Amount)
			next := old - take
			if next == 0 {
				delete(nextInv, cr.ID)
			} else {
				nextInv[cr.ID] = next
			}
			itemDeltas = append(itemDeltas, ItemDelta{Item: cr.ID, Amount: -take, Quantity: next})
		}

		seq := st.Seq + 1
		entry := LedgerEntry{
			Seq:        seq,
			Kind:       EntryPurchaseRevoke,
			Key:        "revoke:" + tx.TransactionID,
			ProductID:  existing.ProductID,
			Actor:      "store",
			Currencies: curDeltas,
			Items:      itemDeltas,
			Created:    now,
		}
		res := PurchaseResult{
			TransactionID: existing.TransactionID,
			ProductID:     existing.ProductID,
			Account:       existing.Account,
			Status:        PurchaseRevoked,
			Quantity:      existing.Quantity,
			Currencies:    curDeltas,
			Items:         itemDeltas,
			Entry:         &entry,
		}
		existing.Status = PurchaseRevoked
		existing.RevokeResult = &res
		existing.RevokedAt = now

		stateRaw, err := json.Marshal(walletState{Balances: nextBal, Inventory: nextInv, Seq: seq})
		if err != nil {
			return PurchaseResult{}, err
		}
		entryRaw, err := json.Marshal(entry)
		if err != nil {
			return PurchaseResult{}, err
		}
		precRaw, err := json.Marshal(existing)
		if err != nil {
			return PurchaseResult{}, err
		}

		rtx := records.Tx{
			Puts: []records.Put{
				{
					Record: records.Record{
						Owner:      existing.Account,
						Collection: CollectionWallet,
						Key:        WalletKey,
						Value:      stateRaw,
						Read:       records.OwnerRead,
						Write:      records.Private,
					},
					Expected: walletVer,
				},
				{
					Record: records.Record{
						Owner:      existing.Account,
						Collection: CollectionHistory,
						Key:        historyKey(seq),
						Value:      entryRaw,
						Read:       records.OwnerRead,
						Write:      records.Private,
					},
					Expected: 0,
				},
				{
					Record: records.Record{
						Owner:      SystemOwner,
						Collection: CollectionPurchase,
						Key:        tx.TransactionID,
						Value:      precRaw,
						Read:       records.Private,
						Write:      records.Private,
					},
					Expected: pRec.Version,
				},
			},
		}
		err = s.store.Apply(ctx, rtx)
		if err == nil {
			return res, nil
		}
		if errors.Is(err, records.ErrChanged) {
			runtime.Gosched()
			continue
		}
		return PurchaseResult{}, s.storeErr("revoke purchase", err)
	}
	return PurchaseResult{}, fmt.Errorf("%w: concurrent revoke retries exhausted", ErrUnavailable)
}

// HandleAppStoreNotification handles a verified App Store Server Notification V2 payload from storeverify.AppStore.NotificationHandler.
// REFUND and REVOKE notifications invoke RevokePurchase; other notification types are acknowledged with nil.
func (s *Service) HandleAppStoreNotification(ctx context.Context, n storeverify.Notification) error {
	switch n.NotificationType {
	case storeverify.NotificationRefund, storeverify.NotificationRevoke:
		if n.Transaction == nil {
			return nil
		}
		_, err := s.RevokePurchase(ctx, *n.Transaction)
		return err
	default:
		return nil
	}
}

func scaleAmounts(in []Amount, qty int) ([]Amount, error) {
	if len(in) == 0 {
		return nil, nil
	}
	q := int64(qty)
	out := make([]Amount, 0, len(in))
	for _, a := range in {
		if a.Amount > math.MaxInt64/q {
			return nil, ErrCapExceeded
		}
		out = append(out, Amount{ID: a.ID, Amount: a.Amount * q})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
