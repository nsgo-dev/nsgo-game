package economy

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/records"
)

// Server-owned record collections the economy service stores in a RecordStore.
const (
	// CollectionWallet stores each account's currency balances, inventory counts and monotonic ledger sequence under WalletKey (Read: OwnerRead, Write: Private).
	CollectionWallet = "economy.wallet"
	// WalletKey is the record key within CollectionWallet for an account's wallet and inventory state.
	WalletKey = "state"
	// CollectionIdempotency stores per-account idempotency fingerprints and cached outcomes keyed by idempotency key (Read: Private, Write: Private).
	CollectionIdempotency = "economy.idempotency"
	// CollectionHistory stores append-only per-account ledger entries keyed by zero-padded 20-digit sequence numbers (Read: OwnerRead, Write: Private).
	CollectionHistory = "economy.history"
	// CollectionPurchase stores global store-purchase claim and revocation records under SystemOwner keyed by store transaction ID (Read: Private, Write: Private).
	CollectionPurchase = "economy.purchase"
	// SystemOwner is the fixed server owner used for cross-account purchase transaction deduplication records.
	SystemOwner = "_economy"
)

// RecordStore persists server-owned records and applies multi-record compare-and-set transactions atomically.
// Implementations are *MemoryStore (backed by *records.Store) and *sqlstore.Store (SQLite and Postgres).
type RecordStore interface {
	// Get returns the record for owner, collection and key as server code, or records.ErrNotFound when absent.
	Get(ctx context.Context, owner, collection, key string) (records.Record, error)
	// List returns every record for owner in collection sorted by key ascending.
	List(ctx context.Context, owner, collection string) ([]records.Record, error)
	// Apply applies tx's puts and deletes atomically, returning records.ErrChanged on any expected-version mismatch or records.ErrInvalid on a malformed transaction.
	Apply(ctx context.Context, tx records.Tx) error
}

// Stats are coarse counts of the economy store for metrics and readiness.
type Stats struct {
	Accounts int64
	Entries  int64
}

// MemoryStore is an in-memory RecordStore backed directly by *records.Store. It is safe for concurrent use.
type MemoryStore struct {
	rs *records.Store
}

var _ RecordStore = (*MemoryStore)(nil)

// NewMemoryStore returns an empty MemoryStore backed by a new records.Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rs: records.New(nil)}
}

// NewMemoryStoreWithClock returns an empty MemoryStore whose records.Store reads time from now.
func NewMemoryStoreWithClock(now func() time.Time) *MemoryStore {
	return &MemoryStore{rs: records.New(now)}
}

// NewMemoryStoreFrom wraps an existing *records.Store so economy operations and other server records share one transactional store.
func NewMemoryStoreFrom(rs *records.Store) *MemoryStore {
	if rs == nil {
		rs = records.New(nil)
	}
	return &MemoryStore{rs: rs}
}

// Records returns the underlying *records.Store.
func (m *MemoryStore) Records() *records.Store { return m.rs }

// Get implements RecordStore.
func (m *MemoryStore) Get(ctx context.Context, owner, collection, key string) (records.Record, error) {
	return m.rs.Get(ctx, owner, collection, key, records.Server)
}

// List implements RecordStore.
func (m *MemoryStore) List(ctx context.Context, owner, collection string) ([]records.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.rs.List(ctx, owner, collection, records.Server), nil
}

// Apply implements RecordStore.
func (m *MemoryStore) Apply(ctx context.Context, tx records.Tx) error {
	return m.rs.Apply(ctx, tx)
}
