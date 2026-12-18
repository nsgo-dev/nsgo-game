// Package storetest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storetest checks a wechatpay.DeliveryStore against the contract wechatpay.Handler relies on. A store's tests call Run with a function that opens an empty store, and a store several processes share also calls RunShared.
package storetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
)

const appKey = "storetest-app-key"

// Run runs the contract tests as subtests of t, each on a fresh store from open.
func Run(t *testing.T, open func(t *testing.T) wechatpay.DeliveryStore) {
	tests := []struct {
		name string
		f    func(*testing.T, wechatpay.DeliveryStore)
	}{
		{"Empty", testEmpty},
		{"PutThenGet", testPutThenGet},
		{"FirstPutWins", testFirstPutWins},
		{"OrdersAreSeparate", testOrdersAreSeparate},
		{"PayloadsAreCopied", testPayloadsAreCopied},
		{"ConcurrentPuts", testConcurrentPuts},
		{"HandlerDeliversOnce", testHandlerDeliversOnce},
		{"HandlerRetriesFailedDelivery", testHandlerRetriesFailedDelivery},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { tc.f(t, open(t)) })
	}
}

// RunShared runs the tests of a store several server processes share as subtests of t. Each call of open returns two stores on one fresh database, as two processes would open it; both must implement wechatpay.DeliveryLocker.
func RunShared(t *testing.T, open func(t *testing.T) (a, b wechatpay.DeliveryStore)) {
	tests := []struct {
		name string
		f    func(*testing.T, wechatpay.DeliveryStore, wechatpay.DeliveryStore)
	}{
		{"SeesTheOtherProcess", testSeesTheOtherProcess},
		{"LockExcludesTheOtherProcess", testLockExcludesTheOtherProcess},
		{"TwoHandlersDeliverOnce", testTwoHandlersDeliverOnce},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, b := open(t)
			tc.f(t, a, b)
		})
	}
}

func mustGet(t *testing.T, s wechatpay.DeliveryStore, outTradeNo string) ([]byte, bool) {
	t.Helper()
	payload, ok, err := s.Get(context.Background(), outTradeNo)
	if err != nil {
		t.Fatalf("Get %s: %v", outTradeNo, err)
	}
	return payload, ok
}

func mustPut(t *testing.T, s wechatpay.DeliveryStore, outTradeNo, payload string) {
	t.Helper()
	if err := s.Put(context.Background(), outTradeNo, []byte(payload)); err != nil {
		t.Fatalf("Put %s: %v", outTradeNo, err)
	}
}

func wantPayload(t *testing.T, s wechatpay.DeliveryStore, outTradeNo, want string) {
	t.Helper()
	got, ok := mustGet(t, s, outTradeNo)
	if !ok || string(got) != want {
		t.Fatalf("Get %s = %q, %v; want %q, true", outTradeNo, got, ok, want)
	}
}

func testEmpty(t *testing.T, s wechatpay.DeliveryStore) {
	if got, ok := mustGet(t, s, "order-1"); ok || len(got) != 0 {
		t.Fatalf("Get on an empty store = %q, %v; want nothing", got, ok)
	}
}

func testPutThenGet(t *testing.T, s wechatpay.DeliveryStore) {
	// The payload is kept byte for byte, including bytes that are not UTF-8, as the store keeps the raw push.
	payload := "{\"OutTradeNo\":\"order-1\",\"Attach\":\"\xff\"}"
	mustPut(t, s, "order-1", payload)
	wantPayload(t, s, "order-1", payload)
}

func testFirstPutWins(t *testing.T, s wechatpay.DeliveryStore) {
	mustPut(t, s, "order-1", `{"first":true}`)
	mustPut(t, s, "order-1", `{"second":true}`)
	wantPayload(t, s, "order-1", `{"first":true}`)
}

func testOrdersAreSeparate(t *testing.T, s wechatpay.DeliveryStore) {
	mustPut(t, s, "order-1", `{"n":1}`)
	mustPut(t, s, "order-2", `{"n":2}`)
	wantPayload(t, s, "order-1", `{"n":1}`)
	wantPayload(t, s, "order-2", `{"n":2}`)
	if _, ok := mustGet(t, s, "order-3"); ok {
		t.Fatal("Get order-3 found an order nobody put")
	}
}

func testPayloadsAreCopied(t *testing.T, s wechatpay.DeliveryStore) {
	in := []byte(`{"n":1}`)
	if err := s.Put(context.Background(), "order-1", in); err != nil {
		t.Fatal(err)
	}
	in[0] = 'x'
	got, _ := mustGet(t, s, "order-1")
	got[0] = 'y'
	wantPayload(t, s, "order-1", `{"n":1}`)
}

func testConcurrentPuts(t *testing.T, s wechatpay.DeliveryStore) {
	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, 2*n)
	for i := range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			errs <- s.Put(context.Background(), "order-shared", fmt.Appendf(nil, `{"n":%d}`, i))
		}()
		go func() {
			defer wg.Done()
			errs <- s.Put(context.Background(), fmt.Sprintf("order-%d", i), fmt.Appendf(nil, `{"n":%d}`, i))
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Put: %v", err)
		}
	}
	got, ok := mustGet(t, s, "order-shared")
	if !ok || !bytes.HasPrefix(got, []byte(`{"n":`)) {
		t.Fatalf("Get order-shared = %q, %v; want one of the payloads put", got, ok)
	}
	for i := range n {
		wantPayload(t, s, fmt.Sprintf("order-%d", i), fmt.Sprintf(`{"n":%d}`, i))
	}
}

// push returns a signed goods delivery Payload for outTradeNo in the sandbox.
func push(outTradeNo string) (payload, sig string) {
	payload = `{"OpenId":"openid-1","Env":1,"OutTradeNo":"` + outTradeNo + `","GoodsInfo":{"ProductId":"gem_60","Quantity":1,"OrigPrice":600,"ActualPrice":600}}`
	return payload, wechatpay.PayEventSig(appKey, wechatpay.EventGoodsDeliver, payload)
}

func handler(s wechatpay.DeliveryStore, deliver func(context.Context, wechatpay.Delivery) error) *wechatpay.Handler {
	return &wechatpay.Handler{AppKey: appKey, Env: wechatpay.EnvSandbox, Store: s, Deliver: deliver}
}

func testHandlerDeliversOnce(t *testing.T, s wechatpay.DeliveryStore) {
	var delivered atomic.Int32
	h := handler(s, func(context.Context, wechatpay.Delivery) error {
		delivered.Add(1)
		return nil
	})
	payload, sig := push("order-retried")
	for i := range 10 {
		if err := h.Handle(context.Background(), wechatpay.EventGoodsDeliver, payload, sig); err != nil {
			t.Fatalf("retry %d: %v", i, err)
		}
	}
	if n := delivered.Load(); n != 1 {
		t.Fatalf("ten retries delivered %d times, want once", n)
	}
	wantPayload(t, s, "order-retried", payload)
}

func testHandlerRetriesFailedDelivery(t *testing.T, s wechatpay.DeliveryStore) {
	fail := errors.New("grant failed")
	var calls atomic.Int32
	h := handler(s, func(context.Context, wechatpay.Delivery) error {
		if calls.Add(1) == 1 {
			return fail
		}
		return nil
	})
	payload, sig := push("order-failed")
	if err := h.Handle(context.Background(), wechatpay.EventGoodsDeliver, payload, sig); !errors.Is(err, fail) {
		t.Fatalf("first push = %v, want the Deliver error", err)
	}
	if _, ok := mustGet(t, s, "order-failed"); ok {
		t.Fatal("a failed delivery was recorded")
	}
	for range 3 {
		if err := h.Handle(context.Background(), wechatpay.EventGoodsDeliver, payload, sig); err != nil {
			t.Fatal(err)
		}
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("Deliver called %d times, want a failure and one delivery", n)
	}
}

func testSeesTheOtherProcess(t *testing.T, a, b wechatpay.DeliveryStore) {
	mustPut(t, a, "order-1", `{"by":"a"}`)
	mustPut(t, b, "order-1", `{"by":"b"}`)
	wantPayload(t, b, "order-1", `{"by":"a"}`)
}

func lockers(t *testing.T, a, b wechatpay.DeliveryStore) (wechatpay.DeliveryLocker, wechatpay.DeliveryLocker) {
	t.Helper()
	la, okA := a.(wechatpay.DeliveryLocker)
	lb, okB := b.(wechatpay.DeliveryLocker)
	if !okA || !okB {
		t.Fatalf("stores %T and %T must implement wechatpay.DeliveryLocker", a, b)
	}
	return la, lb
}

func testLockExcludesTheOtherProcess(t *testing.T, a, b wechatpay.DeliveryStore) {
	la, lb := lockers(t, a, b)
	ctx := context.Background()
	unlock, err := la.Lock(ctx, "order-1")
	if err != nil {
		t.Fatal(err)
	}
	// Another order is not held up.
	other, err := lb.Lock(ctx, "order-2")
	if err != nil {
		t.Fatalf("Lock order-2 while order-1 is locked: %v", err)
	}
	other()
	// The same order waits until ctx ends.
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	if u, err := lb.Lock(short, "order-1"); err == nil {
		u()
		cancel()
		unlock()
		t.Fatal("the other process locked order-1 while it was locked")
	}
	cancel()
	// And gets the lock once it is released.
	got := make(chan error, 1)
	go func() {
		u, err := lb.Lock(ctx, "order-1")
		if err == nil {
			u()
		}
		got <- err
	}()
	unlock()
	select {
	case err := <-got:
		if err != nil {
			t.Fatalf("Lock order-1 after it was released: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Lock order-1 still waits after it was released")
	}
}

func testTwoHandlersDeliverOnce(t *testing.T, a, b wechatpay.DeliveryStore) {
	lockers(t, a, b)
	var delivered atomic.Int32
	deliver := func(context.Context, wechatpay.Delivery) error {
		delivered.Add(1)
		// A slow grant widens the window in which a store without a lock lets both processes deliver.
		time.Sleep(20 * time.Millisecond)
		return nil
	}
	handlers := []*wechatpay.Handler{handler(a, deliver), handler(b, deliver)}
	payload, sig := push("order-shared")
	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			errs <- handlers[i%2].Handle(context.Background(), wechatpay.EventGoodsDeliver, payload, sig)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent retry: %v", err)
		}
	}
	if n := delivered.Load(); n != 1 {
		t.Fatalf("16 concurrent retries across two processes delivered %d times, want once", n)
	}
}
