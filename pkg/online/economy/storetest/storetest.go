// Package storetest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storetest checks an economy.RecordStore against the transactional and economy service contracts (concurrent spends never overdraw, idempotent replay returns the first result, exchanges are all or nothing, purchase credits/revocations are idempotent and bound to one account, and multi-record transactions compose atomically).
package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/records"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
)

var epoch = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// Run runs the economy store and service contract tests as subtests of t, each on a fresh store from open.
func Run(t *testing.T, open func(t *testing.T) economy.RecordStore) {
	tests := []struct {
		name string
		f    func(*testing.T, economy.RecordStore)
	}{
		{"RecordsContract", testRecordsContract},
		{"ConcurrentSpendsNeverOverdraw", testConcurrentSpendsNeverOverdraw},
		{"IdempotencyReplayAndDuplicateKey", testIdempotencyReplayAndDuplicateKey},
		{"ExchangeAllOrNothing", testExchangeAllOrNothing},
		{"CatalogExchangeAndItems", testCatalogExchangeAndItems},
		{"PurchaseCreditAndRevoke", testPurchaseCreditAndRevoke},
		{"HistoryAppendOnlyAndPaging", testHistoryAppendOnlyAndPaging},
		{"PlanGrantAtomicWithOtherRecords", testPlanGrantAtomicWithOtherRecords},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { tc.f(t, open(t)) })
	}
}

func testConfig() economy.Config {
	return economy.Config{
		Version:        economy.ConfigVersion,
		Audience:       economy.DefaultAudience,
		ServerAudience: economy.DefaultServerAudience,
		Currencies: []economy.Currency{
			{ID: "coins", Cap: 500},
			{ID: "gems", Cap: 100},
		},
		Items: []economy.Item{
			{ID: "potion", Cap: 5},
			{ID: "sword", Cap: 1},
		},
		Exchanges: []economy.CatalogExchange{
			{
				ID:              "buy-potion",
				SpendCurrencies: []economy.Amount{{ID: "coins", Amount: 50}},
				GrantItems:      []economy.Amount{{ID: "potion", Amount: 1}},
			},
			{
				ID:              "coins-to-gems",
				SpendCurrencies: []economy.Amount{{ID: "coins", Amount: 100}},
				GrantCurrencies: []economy.Amount{{ID: "gems", Amount: 10}},
			},
		},
		Products: []economy.Product{
			{
				ID:         "com.example.gems50",
				Currencies: []economy.Amount{{ID: "gems", Amount: 50}},
				Items:      []economy.Amount{{ID: "potion", Amount: 2}},
			},
		},
	}
}

func newService(t *testing.T, st economy.RecordStore) *economy.Service {
	t.Helper()
	tick := 0
	var mu sync.Mutex
	svc, err := economy.New(testConfig(), economy.Options{
		Store: st,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			tick++
			return epoch.Add(time.Duration(tick) * time.Second)
		},
	})
	if err != nil {
		t.Fatalf("economy.New: %v", err)
	}
	return svc
}

func testRecordsContract(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	if _, err := st.Get(ctx, "a", "col", "k"); !errors.Is(err, records.ErrNotFound) {
		t.Fatalf("empty Get = %v, want ErrNotFound", err)
	}
	if list, err := st.List(ctx, "a", "col"); err != nil || len(list) != 0 {
		t.Fatalf("empty List = %v, %v", list, err)
	}
	// Invalid transaction: malformed JSON, duplicate key, empty owner.
	for _, bad := range []records.Tx{
		{Puts: []records.Put{{Record: records.Record{Owner: "", Collection: "c", Key: "k", Value: json.RawMessage(`1`)}, Expected: 0}}},
		{Puts: []records.Put{{Record: records.Record{Owner: "a", Collection: "c", Key: "k", Value: json.RawMessage(`{bad`)}, Expected: 0}}},
		{Puts: []records.Put{
			{Record: records.Record{Owner: "a", Collection: "c", Key: "k", Value: json.RawMessage(`1`)}, Expected: 0},
			{Record: records.Record{Owner: "a", Collection: "c", Key: "k", Value: json.RawMessage(`2`)}, Expected: 0},
		}},
	} {
		if err := st.Apply(ctx, bad); !errors.Is(err, records.ErrInvalid) {
			t.Fatalf("invalid Apply = %v, want ErrInvalid", err)
		}
	}
	// Multi-owner put and CAS conflict rollback.
	if err := st.Apply(ctx, records.Tx{Puts: []records.Put{
		{Record: records.Record{Owner: "a", Collection: "c", Key: "k2", Value: json.RawMessage(`2`)}, Expected: 0},
		{Record: records.Record{Owner: "a", Collection: "c", Key: "k1", Value: json.RawMessage(`1`)}, Expected: 0},
		{Record: records.Record{Owner: "b", Collection: "c", Key: "k1", Value: json.RawMessage(`9`)}, Expected: 0},
	}}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	// Conflicting second put must roll back first put.
	if err := st.Apply(ctx, records.Tx{Puts: []records.Put{
		{Record: records.Record{Owner: "a", Collection: "c", Key: "k1", Value: json.RawMessage(`10`)}, Expected: 1},
		{Record: records.Record{Owner: "b", Collection: "c", Key: "k1", Value: json.RawMessage(`99`)}, Expected: 2},
	}}); !errors.Is(err, records.ErrChanged) {
		t.Fatalf("conflicting Apply = %v, want ErrChanged", err)
	}
	rec, err := st.Get(ctx, "a", "c", "k1")
	if err != nil || rec.Version != 1 || string(rec.Value) != "1" {
		t.Fatalf("after rollback Get = %+v, %v", rec, err)
	}
	list, err := st.List(ctx, "a", "c")
	if err != nil || len(list) != 2 || list[0].Key != "k1" || list[1].Key != "k2" {
		t.Fatalf("List sorted = %+v, %v", list, err)
	}
	if err := st.Apply(ctx, records.Tx{Deletes: []records.Delete{{Owner: "a", Collection: "c", Key: "k2", Expected: 1}}}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Get(ctx, "a", "c", "k2"); !errors.Is(err, records.ErrNotFound) {
		t.Fatalf("Get after delete = %v", err)
	}
}

func testConcurrentSpendsNeverOverdraw(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	svc := newService(t, st)
	if _, err := svc.Grant(ctx, "p1", "coins", 100, "seed", "initial"); err != nil {
		t.Fatalf("Grant: %v", err)
	}
	const workers = 20
	var (
		wg           sync.WaitGroup
		mu           sync.Mutex
		succeeded    int
		insufficient int
	)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.Spend(ctx, "p1", "coins", 10, fmt.Sprintf("spend-%d", i), "shop")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, economy.ErrInsufficient):
				insufficient++
			default:
				t.Errorf("worker %d unexpected err: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	if succeeded != 10 || insufficient != 10 {
		t.Fatalf("succeeded=%d insufficient=%d, want 10/10", succeeded, insufficient)
	}
	bal, err := svc.Balance(ctx, "p1", "coins")
	if err != nil || bal != 0 {
		t.Fatalf("final balance = %d, %v; want 0", bal, err)
	}
}

func testIdempotencyReplayAndDuplicateKey(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	svc := newService(t, st)
	first, err := svc.Grant(ctx, "p1", "coins", 100, "k-grant", "quest")
	if err != nil {
		t.Fatalf("Grant: %v", err)
	}
	// Perform another mutation so current balance differs from first.
	if _, err := svc.Grant(ctx, "p1", "coins", 50, "k-grant-2", "bonus"); err != nil {
		t.Fatalf("second Grant: %v", err)
	}
	// Replay must return the exact first result without mutating balance.
	replay, err := svc.Grant(ctx, "p1", "coins", 100, "k-grant", "quest")
	if err != nil {
		t.Fatalf("replay Grant: %v", err)
	}
	if replay.Seq != first.Seq || len(replay.Currencies) != 1 || replay.Currencies[0].Balance != 100 {
		t.Fatalf("replay = %+v, want seq=%d balance=100", replay, first.Seq)
	}
	if bal, _ := svc.Balance(ctx, "p1", "coins"); bal != 150 {
		t.Fatalf("balance after replay = %d, want 150", bal)
	}
	// Reusing the key for a different amount or operation must fail with ErrDuplicateKey.
	if _, err := svc.Grant(ctx, "p1", "coins", 200, "k-grant", "quest"); !errors.Is(err, economy.ErrDuplicateKey) {
		t.Fatalf("different amount = %v, want ErrDuplicateKey", err)
	}
	if _, err := svc.Spend(ctx, "p1", "coins", 100, "k-grant", "shop"); !errors.Is(err, economy.ErrDuplicateKey) {
		t.Fatalf("different op = %v, want ErrDuplicateKey", err)
	}
}

func testExchangeAllOrNothing(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	svc := newService(t, st)
	if _, err := svc.Grant(ctx, "p1", "coins", 100, "g1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Grant(ctx, "p1", "gems", 95, "g2", ""); err != nil {
		t.Fatal(err)
	}
	// Receive would exceed gems cap (100) -> coins must NOT be deducted.
	if _, err := svc.Exchange(ctx, "p1", "coins", "gems", 50, 10, "ex-cap", ""); !errors.Is(err, economy.ErrCapExceeded) {
		t.Fatalf("over-cap exchange = %v, want ErrCapExceeded", err)
	}
	if coins, _ := svc.Balance(ctx, "p1", "coins"); coins != 100 {
		t.Fatalf("coins after failed exchange = %d, want 100", coins)
	}
	if gems, _ := svc.Balance(ctx, "p1", "gems"); gems != 95 {
		t.Fatalf("gems after failed exchange = %d, want 95", gems)
	}
	// Insufficient spend -> gems must NOT be granted.
	if _, err := svc.Exchange(ctx, "p1", "coins", "gems", 150, 5, "ex-insuff", ""); !errors.Is(err, economy.ErrInsufficient) {
		t.Fatalf("under-balance exchange = %v, want ErrInsufficient", err)
	}
	if gems, _ := svc.Balance(ctx, "p1", "gems"); gems != 95 {
		t.Fatalf("gems after insufficient exchange = %d, want 95", gems)
	}
	// Valid exchange commits atomically and replays idempotently.
	ex1, err := svc.Exchange(ctx, "p1", "coins", "gems", 50, 5, "ex-ok", "trade")
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	ex2, err := svc.Exchange(ctx, "p1", "coins", "gems", 50, 5, "ex-ok", "trade")
	if err != nil || ex2.Seq != ex1.Seq {
		t.Fatalf("Exchange replay = %+v, %v", ex2, err)
	}
	if coins, _ := svc.Balance(ctx, "p1", "coins"); coins != 50 {
		t.Fatalf("coins = %d, want 50", coins)
	}
	if gems, _ := svc.Balance(ctx, "p1", "gems"); gems != 100 {
		t.Fatalf("gems = %d, want 100", gems)
	}
}

func testCatalogExchangeAndItems(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	svc := newService(t, st)
	if _, err := svc.Grant(ctx, "p1", "coins", 300, "g1", ""); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if _, err := svc.CatalogExchange(ctx, "p1", "buy-potion", fmt.Sprintf("pot-%d", i)); err != nil {
			t.Fatalf("CatalogExchange %d: %v", i, err)
		}
	}
	// 6th potion exceeds item cap (5): coins (50) must stay untouched.
	if _, err := svc.CatalogExchange(ctx, "p1", "buy-potion", "pot-cap"); !errors.Is(err, economy.ErrCapExceeded) {
		t.Fatalf("over-cap item exchange = %v, want ErrCapExceeded", err)
	}
	state, err := svc.State(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if state.Balances["coins"] != 50 || state.Inventory["potion"] != 5 {
		t.Fatalf("state = %+v, want coins=50 potion=5", state)
	}
}

func testPurchaseCreditAndRevoke(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	svc := newService(t, st)
	tx := storeverify.Transaction{
		TransactionID: "tx-1001",
		ProductID:     "com.example.gems50",
		Quantity:      1,
	}
	r1, err := svc.CreditPurchase(ctx, "p1", tx)
	if err != nil || r1.Status != economy.PurchaseCredited {
		t.Fatalf("CreditPurchase = %+v, %v", r1, err)
	}
	// Replay for same account returns first result without double-crediting.
	r2, err := svc.CreditPurchase(ctx, "p1", tx)
	if err != nil || r2.Entry == nil || r2.Entry.Seq != r1.Entry.Seq {
		t.Fatalf("CreditPurchase replay = %+v, %v", r2, err)
	}
	if gems, _ := svc.Balance(ctx, "p1", "gems"); gems != 50 {
		t.Fatalf("gems = %d, want 50", gems)
	}
	// Different account cannot claim same transaction ID.
	if _, err := svc.CreditPurchase(ctx, "p2", tx); !errors.Is(err, economy.ErrPurchaseClaimed) {
		t.Fatalf("cross-account CreditPurchase = %v, want ErrPurchaseClaimed", err)
	}
	// Player spends 30 gems before refund arrives; revoke clamps balance at 0.
	if _, err := svc.Spend(ctx, "p1", "gems", 30, "s1", ""); err != nil {
		t.Fatal(err)
	}
	rev1, err := svc.RevokePurchase(ctx, tx)
	if err != nil || rev1.Status != economy.PurchaseRevoked {
		t.Fatalf("RevokePurchase = %+v, %v", rev1, err)
	}
	if gems, _ := svc.Balance(ctx, "p1", "gems"); gems != 0 {
		t.Fatalf("gems after revoke = %d, want 0", gems)
	}
	if inv, _ := svc.Inventory(ctx, "p1"); inv["potion"] != 0 {
		t.Fatalf("potion after revoke = %d, want 0", inv["potion"])
	}
	// Revoke replay is idempotent.
	rev2, err := svc.RevokePurchase(ctx, tx)
	if err != nil || rev2.Entry == nil || rev2.Entry.Seq != rev1.Entry.Seq {
		t.Fatalf("RevokePurchase replay = %+v, %v", rev2, err)
	}
	// Tombstone: revoking an unseen tx blocks later credit.
	unseen := storeverify.Transaction{TransactionID: "tx-never-credited", ProductID: "com.example.gems50", Quantity: 1}
	if _, err := svc.RevokePurchase(ctx, unseen); err != nil {
		t.Fatalf("tombstone revoke: %v", err)
	}
	if _, err := svc.CreditPurchase(ctx, "p1", unseen); !errors.Is(err, economy.ErrPurchaseRevoked) {
		t.Fatalf("credit after tombstone = %v, want ErrPurchaseRevoked", err)
	}
}

func testHistoryAppendOnlyAndPaging(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	svc := newService(t, st)
	for i := range 5 {
		if _, err := svc.Grant(ctx, "p1", "coins", 10, fmt.Sprintf("k-%d", i), "reward"); err != nil {
			t.Fatal(err)
		}
	}
	p1, err := svc.History(ctx, "p1", 2, 0)
	if err != nil || len(p1.Entries) != 2 || p1.Entries[0].Seq != 5 || p1.Entries[1].Seq != 4 || p1.NextCursor != 4 {
		t.Fatalf("page1 = %+v, %v", p1, err)
	}
	p2, err := svc.History(ctx, "p1", 2, p1.NextCursor)
	if err != nil || len(p2.Entries) != 2 || p2.Entries[0].Seq != 3 || p2.Entries[1].Seq != 2 || p2.NextCursor != 2 {
		t.Fatalf("page2 = %+v, %v", p2, err)
	}
	p3, err := svc.History(ctx, "p1", 2, p2.NextCursor)
	if err != nil || len(p3.Entries) != 1 || p3.Entries[0].Seq != 1 || p3.NextCursor != 0 {
		t.Fatalf("page3 = %+v, %v", p3, err)
	}
}

func testPlanGrantAtomicWithOtherRecords(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	svc := newService(t, st)
	// Seed a match progression record at version 1.
	if err := st.Apply(ctx, records.Tx{Puts: []records.Put{{
		Record:   records.Record{Owner: "p1", Collection: "match.xp", Key: "season1", Value: json.RawMessage(`{"xp":10}`)},
		Expected: 0,
	}}}); err != nil {
		t.Fatal(err)
	}
	// Plan a coin grant and combine with a stale XP write (Expected: 99) -> whole tx must fail, coins stay 0!
	tx, _, replayed, err := svc.PlanGrant(ctx, "p1", "coins", 75, "match-1", "win")
	if err != nil || replayed {
		t.Fatalf("PlanGrant = %v, replayed=%v", err, replayed)
	}
	badTx := tx
	badTx.Puts = append(badTx.Puts, records.Put{
		Record:   records.Record{Owner: "p1", Collection: "match.xp", Key: "season1", Value: json.RawMessage(`{"xp":20}`)},
		Expected: 99,
	})
	if err := st.Apply(ctx, badTx); !errors.Is(err, records.ErrChanged) {
		t.Fatalf("conflicting combined Apply = %v, want ErrChanged", err)
	}
	if bal, _ := svc.Balance(ctx, "p1", "coins"); bal != 0 {
		t.Fatalf("coins after rolled back combined tx = %d, want 0", bal)
	}
	// Now combine with the right version (1) -> both XP and coins commit together!
	goodTx := tx
	goodTx.Puts = append(goodTx.Puts, records.Put{
		Record:   records.Record{Owner: "p1", Collection: "match.xp", Key: "season1", Value: json.RawMessage(`{"xp":20}`)},
		Expected: 1,
	})
	if err := st.Apply(ctx, goodTx); err != nil {
		t.Fatalf("combined Apply: %v", err)
	}
	if bal, _ := svc.Balance(ctx, "p1", "coins"); bal != 75 {
		t.Fatalf("coins = %d, want 75", bal)
	}
	rec, err := st.Get(ctx, "p1", "match.xp", "season1")
	if err != nil || rec.Version != 2 || string(rec.Value) != `{"xp":20}` {
		t.Fatalf("xp record = %+v, %v", rec, err)
	}
	// Calling PlanGrant again with the same key reports replayed=true.
	_, entry, replayed, err := svc.PlanGrant(ctx, "p1", "coins", 75, "match-1", "win")
	if err != nil || !replayed || entry.Seq != 1 {
		t.Fatalf("replayed PlanGrant = %+v, replayed=%v, %v", entry, replayed, err)
	}
}
