package economy_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
)

func newWeChatTestEconomy(t *testing.T) *economy.Service {
	t.Helper()
	cfg := economy.Config{
		Version:        economy.ConfigVersion,
		Audience:       economy.DefaultAudience,
		ServerAudience: economy.DefaultServerAudience,
		Currencies: []economy.Currency{
			{ID: "gems"},
		},
		Items: []economy.Item{
			{ID: "ticket"},
		},
		Products: []economy.Product{
			{
				ID:         "gem_60",
				Currencies: []economy.Amount{{ID: "gems", Amount: 60}},
				Items:      []economy.Amount{{ID: "ticket", Amount: 1}},
			},
		},
	}
	svc, err := economy.New(cfg, economy.Options{Store: economy.NewMemoryStore()})
	if err != nil {
		t.Fatalf("economy.New: %v", err)
	}
	return svc
}

func TestCreditWeChatDeliveryIdempotentAndHandlerIntegration(t *testing.T) {
	ctx := context.Background()
	svc := newWeChatTestEconomy(t)

	const (
		appKey  = "app-key-sandbox"
		payload = `{"OpenId":"o-player-1","Env":1,"OutTradeNo":"order-20261206-0001","GoodsInfo":{"ProductId":"gem_60","Quantity":2,"ZoneId":"1","OrigPrice":1200,"ActualPrice":1200,"OrderSource":1}}`
	)
	sig := wechatpay.PayEventSig(appKey, wechatpay.EventGoodsDeliver, payload)

	openIDToAccount := map[string]string{"o-player-1": "acc-1"}
	handler := &wechatpay.Handler{
		AppKey: appKey,
		Env:    wechatpay.EnvSandbox,
		Store:  wechatpay.NewMemoryStore(),
		Deliver: func(ctx context.Context, d wechatpay.Delivery) error {
			acc := openIDToAccount[d.OpenID]
			_, err := svc.CreditWeChatDelivery(ctx, acc, d)
			return err
		},
	}

	// Ten sequential retries and sixteen concurrent retries through Handler grant once.
	for i := 0; i < 10; i++ {
		if err := handler.Handle(ctx, wechatpay.EventGoodsDeliver, payload, sig); err != nil {
			t.Fatalf("Handle retry %d: %v", i, err)
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- handler.Handle(ctx, wechatpay.EventGoodsDeliver, payload, sig)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Handle: %v", err)
		}
	}

	// Simulate a restart with an empty DeliveryStore: economy still deduplicates by OutTradeNo.
	restarted := &wechatpay.Handler{
		AppKey: appKey,
		Env:    wechatpay.EnvSandbox,
		Store:  wechatpay.NewMemoryStore(),
		Deliver: func(ctx context.Context, d wechatpay.Delivery) error {
			acc := openIDToAccount[d.OpenID]
			_, err := svc.CreditWeChatDelivery(ctx, acc, d)
			return err
		},
	}
	if err := restarted.Handle(ctx, wechatpay.EventGoodsDeliver, payload, sig); err != nil {
		t.Fatalf("restarted Handle: %v", err)
	}

	wallet, err := svc.State(ctx, "acc-1")
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if got := wallet.Balances["gems"]; got != 120 {
		t.Fatalf("gems = %d, want 120 (60 * 2 once)", got)
	}
	if got := wallet.Inventory["ticket"]; got != 2 {
		t.Fatalf("tickets = %d, want 2 (1 * 2 once)", got)
	}

	// Another account claiming the same OutTradeNo is refused.
	delivery := wechatpay.Delivery{
		OpenID:     "o-player-2",
		Env:        wechatpay.EnvSandbox,
		OutTradeNo: "order-20261206-0001",
		GoodsInfo:  wechatpay.GoodsInfo{ProductID: "gem_60", Quantity: 2},
	}
	if _, err := svc.CreditWeChatDelivery(ctx, "acc-2", delivery); !errors.Is(err, economy.ErrPurchaseClaimed) {
		t.Fatalf("cross-account CreditWeChatDelivery err = %v, want ErrPurchaseClaimed", err)
	}
}

func TestCreditWeChatDeliveryValidationAndUnknownProduct(t *testing.T) {
	ctx := context.Background()
	svc := newWeChatTestEconomy(t)

	invalidCases := []wechatpay.Delivery{
		{Env: wechatpay.EnvSandbox, OutTradeNo: "ord-1", GoodsInfo: wechatpay.GoodsInfo{ProductID: "gem_60", Quantity: 1}},
		{OpenID: "o1", Env: wechatpay.EnvSandbox, OutTradeNo: "_bad", GoodsInfo: wechatpay.GoodsInfo{ProductID: "gem_60", Quantity: 1}},
		{OpenID: "o1", Env: wechatpay.EnvSandbox, OutTradeNo: "ord-1", GoodsInfo: wechatpay.GoodsInfo{ProductID: "gem_60", Quantity: 0}},
		{OpenID: "o1", Env: wechatpay.EnvSandbox, OutTradeNo: "ord-1", GoodsInfo: wechatpay.GoodsInfo{ProductID: "", Quantity: 1}},
	}
	for i, d := range invalidCases {
		if _, err := svc.CreditWeChatDelivery(ctx, "acc-1", d); !errors.Is(err, economy.ErrInvalidPurchase) {
			t.Errorf("case %d: err = %v, want ErrInvalidPurchase", i, err)
		}
	}

	unknown := wechatpay.Delivery{
		OpenID:     "o1",
		Env:        wechatpay.EnvSandbox,
		OutTradeNo: "ord-unknown",
		GoodsInfo:  wechatpay.GoodsInfo{ProductID: "no_such_item", Quantity: 1},
	}
	if _, err := svc.CreditWeChatDelivery(ctx, "acc-1", unknown); !errors.Is(err, economy.ErrUnknownProduct) {
		t.Fatalf("unknown product err = %v, want ErrUnknownProduct", err)
	}
}
