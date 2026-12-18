package liveops_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/miniprogram"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func miniGameEnv(apis core.MiniProgramAPI) nsgotest.Option {
	return nsgotest.Environment(core.Environment{MiniProgramAPIs: apis})
}

func TestMiniGamePurchasesAvailableFollowsMiniProgramPaymentCapability(t *testing.T) {
	var p *liveops.Purchases
	var avail bool
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
			MiniGame: &liveops.MiniGamePurchasesOptions{
				CreateOrder: func(string, int, func(liveops.MiniGameOrder, error)) {},
			},
		})
		cx.Effect(func() { avail = p.Available() })
	}, miniGameEnv(0))

	if avail {
		t.Fatal("Available = true without MiniProgramPayment capability")
	}
	app.SetEnvironment(core.Environment{MiniProgramAPIs: core.MiniProgramPayment})
	if !avail {
		t.Fatal("Available = false after MiniProgramPayment capability became true")
	}
}

func TestMiniGamePurchasesPollingConfirmsDeliveryAndReportsBought(t *testing.T) {
	var (
		p            *liveops.Purchases
		gotPayment   miniprogram.Payment
		gotRes       liveops.BuyResult
		gotErr       error
		doneCalls    int
		pollCalls    int
		deliveredLog []string
	)

	delivered := false
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
			MiniGame: &liveops.MiniGamePurchasesOptions{
				PollInterval:   500 * time.Millisecond,
				ConfirmTimeout: 5 * time.Second,
				CreateOrder: func(product string, qty int, done func(liveops.MiniGameOrder, error)) {
					signData, paySig, sig, err := wechatpay.SignOrder("app-key", "sess-key", wechatpay.Order{
						OfferID:     "1450000000",
						ProductID:   product,
						GoodsPrice:  600,
						BuyQuantity: qty,
						OutTradeNo:  "ord-poll-1",
						Env:         wechatpay.EnvSandbox,
					})
					if err != nil {
						done(liveops.MiniGameOrder{}, err)
						return
					}
					done(liveops.MiniGameOrder{
						OutTradeNo: "ord-poll-1",
						Payment:    liveops.NewWeChatGameItemPayment(signData, paySig, sig),
					}, nil)
				},
				RequestPayment: func(pay miniprogram.Payment, done func(error)) {
					gotPayment = pay
					done(nil)
				},
				CheckDelivery: func(outTradeNo string, done func(bool, error)) {
					pollCalls++
					done(delivered, nil)
				},
				OnDelivered: func(product, outTradeNo string) {
					deliveredLog = append(deliveredLog, product+":"+outTradeNo)
				},
			},
		})
	}, miniGameEnv(core.MiniProgramPayment))

	p.Buy("gem_60", 2, func(r liveops.BuyResult, err error) {
		doneCalls++
		gotRes, gotErr = r, err
	})
	app.Settle()

	if !gotPayment.Item || gotPayment.Params["signData"] == "" || gotPayment.Params["paySig"] == "" || gotPayment.Params["signature"] == "" {
		t.Fatalf("unexpected WeChat payment params: %+v", gotPayment)
	}
	if doneCalls != 0 {
		t.Fatalf("Buy answered before server confirmed delivery: calls=%d res=%v err=%v", doneCalls, gotRes, gotErr)
	}
	if !p.Pending("gem_60") {
		t.Fatal("Pending(gem_60) = false while waiting for server delivery")
	}
	if pollCalls != 1 {
		t.Fatalf("initial pollCalls = %d, want 1", pollCalls)
	}

	// Second poll still pending; Buy must still not report Bought.
	app.FastForward(500 * time.Millisecond)
	if pollCalls != 2 || doneCalls != 0 {
		t.Fatalf("after 500ms: pollCalls=%d doneCalls=%d, want 2, 0", pollCalls, doneCalls)
	}

	// Server delivers before third poll.
	delivered = true
	app.FastForward(500 * time.Millisecond)
	if doneCalls != 1 || gotRes != liveops.Bought || gotErr != nil {
		t.Fatalf("after delivery: doneCalls=%d res=%v err=%v, want 1, Bought, nil", doneCalls, gotRes, gotErr)
	}
	if p.Pending("gem_60") {
		t.Fatal("Pending(gem_60) = true after delivery confirmed")
	}
	if len(deliveredLog) != 1 || deliveredLog[0] != "gem_60:ord-poll-1" {
		t.Fatalf("deliveredLog = %v, want [gem_60:ord-poll-1]", deliveredLog)
	}
}

func TestMiniGamePurchasesTimeoutReportsPendingThenPushConfirms(t *testing.T) {
	var (
		p            *liveops.Purchases
		gotRes       liveops.BuyResult
		gotErr       error
		doneCalls    int
		deliveredLog []string
	)

	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
			MiniGame: &liveops.MiniGamePurchasesOptions{
				PollInterval:   500 * time.Millisecond,
				ConfirmTimeout: 1200 * time.Millisecond,
				CreateOrder: func(_ string, _ int, done func(liveops.MiniGameOrder, error)) {
					done(liveops.MiniGameOrder{OutTradeNo: "ord-pending-1"}, nil)
				},
				RequestPayment: func(_ miniprogram.Payment, done func(error)) {
					done(nil)
				},
				CheckDelivery: func(_ string, done func(bool, error)) {
					done(false, nil)
				},
				OnDelivered: func(product, outTradeNo string) {
					deliveredLog = append(deliveredLog, product+":"+outTradeNo)
				},
			},
		})
	})

	p.Buy("gem_60", 1, func(r liveops.BuyResult, err error) {
		doneCalls++
		gotRes, gotErr = r, err
	})
	app.Settle()

	app.FastForward(1300 * time.Millisecond)
	if doneCalls != 1 || gotRes != liveops.BuyPending || gotErr != nil {
		t.Fatalf("after timeout: doneCalls=%d res=%v err=%v, want 1, BuyPending, nil", doneCalls, gotRes, gotErr)
	}
	if !p.Pending("gem_60") {
		t.Fatal("Pending(gem_60) = false after BuyPending")
	}

	// Late realtime push confirms delivery once; duplicate push is a no-op.
	p.ConfirmMiniGameDelivery("ord-pending-1")
	p.ConfirmMiniGameDelivery("ord-pending-1")
	p.ConfirmMiniGameDelivery("unknown-order")
	app.Settle()

	if p.Pending("gem_60") {
		t.Fatal("Pending(gem_60) = true after ConfirmMiniGameDelivery")
	}
	if doneCalls != 1 {
		t.Fatalf("Buy done called again after late push: %d", doneCalls)
	}
	if len(deliveredLog) != 1 || deliveredLog[0] != "gem_60:ord-pending-1" {
		t.Fatalf("deliveredLog = %v, want [gem_60:ord-pending-1]", deliveredLog)
	}
}

func TestMiniGamePurchasesRefreshReconcilesPendingOrders(t *testing.T) {
	var (
		p            *liveops.Purchases
		deliveredLog []string
		delivered    bool
		refreshErr   error
	)

	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
			MiniGame: &liveops.MiniGamePurchasesOptions{
				ConfirmTimeout: -1, // immediately BuyPending
				CreateOrder: func(_ string, _ int, done func(liveops.MiniGameOrder, error)) {
					done(liveops.MiniGameOrder{OutTradeNo: "ord-refresh-1"}, nil)
				},
				RequestPayment: func(_ miniprogram.Payment, done func(error)) { done(nil) },
				CheckDelivery:  func(_ string, done func(bool, error)) { done(delivered, nil) },
				OnDelivered: func(product, outTradeNo string) {
					deliveredLog = append(deliveredLog, product+":"+outTradeNo)
				},
			},
		})
	})

	var res liveops.BuyResult
	p.Buy("gem_60", 1, func(r liveops.BuyResult, err error) {
		res = r
		if err != nil {
			t.Errorf("unexpected err: %v", err)
		}
	})
	app.Settle()
	if res != liveops.BuyPending || !p.Pending("gem_60") {
		t.Fatalf("res=%v pending=%v, want BuyPending, true", res, p.Pending("gem_60"))
	}

	delivered = true
	p.Refresh(func(err error) { refreshErr = err })
	app.Settle()
	if refreshErr != nil || p.Pending("gem_60") || len(deliveredLog) != 1 {
		t.Fatalf("after Refresh: err=%v pending=%v delivered=%v", refreshErr, p.Pending("gem_60"), deliveredLog)
	}
}

func TestMiniGamePurchasesPushDuringPaymentHandlesLostClientCallback(t *testing.T) {
	var (
		p            *liveops.Purchases
		payDone      func(error)
		gotRes       liveops.BuyResult
		gotErr       error
		doneCalls    int
		deliveredLog []string
	)

	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
			MiniGame: &liveops.MiniGamePurchasesOptions{
				CreateOrder: func(_ string, _ int, done func(liveops.MiniGameOrder, error)) {
					done(liveops.MiniGameOrder{OutTradeNo: "ord-early-push"}, nil)
				},
				RequestPayment: func(_ miniprogram.Payment, done func(error)) {
					payDone = done // simulate slow or lost client payment callback
				},
				OnDelivered: func(product, outTradeNo string) {
					deliveredLog = append(deliveredLog, product+":"+outTradeNo)
				},
			},
		})
	})

	p.Buy("gem_60", 1, func(r liveops.BuyResult, err error) {
		doneCalls++
		gotRes, gotErr = r, err
	})
	app.Settle()
	if payDone == nil || doneCalls != 0 {
		t.Fatalf("expected payment in flight, payDone=%v doneCalls=%d", payDone != nil, doneCalls)
	}

	// Server push arrives before the client payment callback ever returns.
	p.ConfirmMiniGameDelivery("ord-early-push")
	app.Settle()
	if doneCalls != 1 || gotRes != liveops.Bought || gotErr != nil {
		t.Fatalf("early push: doneCalls=%d res=%v err=%v, want 1, Bought, nil", doneCalls, gotRes, gotErr)
	}
	if len(deliveredLog) != 1 {
		t.Fatalf("deliveredLog = %v, want 1", deliveredLog)
	}

	// Late client payment callback must not fire done or OnDelivered again.
	payDone(nil)
	app.Settle()
	if doneCalls != 1 || len(deliveredLog) != 1 {
		t.Fatalf("after late callback: doneCalls=%d deliveredLog=%v", doneCalls, deliveredLog)
	}
}

func TestMiniGamePurchasesMapsMinorLimitError15009ToSpendCapExceeded(t *testing.T) {
	minorErr := fmt.Errorf("%w: %w", core.PurchaseFailed, &miniprogram.HostError{
		API:     "payment",
		Code:    liveops.MiniGameMinorLimitCode,
		Message: "minor spending limit reached",
	})
	otherErr := fmt.Errorf("%w: %w", core.PurchaseFailed, &miniprogram.HostError{
		API:     "payment",
		Code:    -15001,
		Message: "missing parameter",
	})

	var nextPayErr error
	var p *liveops.Purchases
	orderSeq := 0
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
			MiniGame: &liveops.MiniGamePurchasesOptions{
				CreateOrder: func(_ string, _ int, done func(liveops.MiniGameOrder, error)) {
					orderSeq++
					done(liveops.MiniGameOrder{OutTradeNo: fmt.Sprintf("ord-err-%d", orderSeq)}, nil)
				},
				RequestPayment: func(_ miniprogram.Payment, done func(error)) {
					done(nextPayErr)
				},
			},
		})
	})

	// 1. WeChat -15009 maps to antiaddiction.ErrSpendCapExceeded AND accounts.ErrSpendCapExceeded,
	// while preserving core.PurchaseFailed and *miniprogram.HostError.
	nextPayErr = minorErr
	var res liveops.BuyResult
	var err error
	p.Buy("gem_60", 1, func(r liveops.BuyResult, e error) { res, err = r, e })
	app.Settle()
	if res != liveops.BuyFailed {
		t.Fatalf("-15009 result = %v, want BuyFailed", res)
	}
	if !errors.Is(err, antiaddiction.ErrSpendCapExceeded) {
		t.Fatalf("-15009 err = %v, want errors.Is(antiaddiction.ErrSpendCapExceeded)", err)
	}
	if !errors.Is(err, accounts.ErrSpendCapExceeded) {
		t.Fatalf("-15009 err = %v, want errors.Is(accounts.ErrSpendCapExceeded)", err)
	}
	if !errors.Is(err, core.PurchaseFailed) {
		t.Fatalf("-15009 err = %v, want errors.Is(core.PurchaseFailed)", err)
	}
	var he *miniprogram.HostError
	if !errors.As(err, &he) || he.Code != -15009 {
		t.Fatalf("-15009 HostError = %+v, want Code -15009", he)
	}

	// 2. Non-15009 host error is not misclassified as a spend cap error.
	nextPayErr = otherErr
	p.Buy("gem_60", 1, func(r liveops.BuyResult, e error) { res, err = r, e })
	app.Settle()
	if res != liveops.BuyFailed || errors.Is(err, antiaddiction.ErrSpendCapExceeded) || errors.Is(err, accounts.ErrSpendCapExceeded) {
		t.Fatalf("-15001 res=%v err=%v should not match spend cap", res, err)
	}

	// 3. User cancellation reports BuyCancelled with nil error.
	nextPayErr = errors.Join(core.PurchaseCancelled, miniprogram.ErrCancelled)
	p.Buy("gem_60", 1, func(r liveops.BuyResult, e error) { res, err = r, e })
	app.Settle()
	if res != liveops.BuyCancelled || err != nil {
		t.Fatalf("cancelled res=%v err=%v, want BuyCancelled, nil", res, err)
	}
}

func TestMiniGamePurchasesPreCheckAgeGateAndEdgeCases(t *testing.T) {
	t.Run("PreCheck spend cap uses same error check as -15009", func(t *testing.T) {
		created := false
		var p *liveops.Purchases
		app := nsgotest.StartApp(t, func(cx *core.Scope) {
			p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
				PreCheck: func(string) error { return antiaddiction.ErrSpendCapExceeded },
				MiniGame: &liveops.MiniGamePurchasesOptions{
					CreateOrder: func(string, int, func(liveops.MiniGameOrder, error)) { created = true },
				},
			})
		})
		var res liveops.BuyResult
		var err error
		p.Buy("gem_60", 1, func(r liveops.BuyResult, e error) { res, err = r, e })
		app.Settle()
		if created || res != liveops.BuyFailed || !errors.Is(err, antiaddiction.ErrSpendCapExceeded) {
			t.Fatalf("created=%v res=%v err=%v", created, res, err)
		}
	})

	t.Run("ChildMode enforces ParentalGate before CreateOrder", func(t *testing.T) {
		created := false
		var p *liveops.Purchases
		app := nsgotest.StartApp(t, func(cx *core.Scope) {
			ag := liveops.NewAgeGate(liveops.CoreAgeStorage(cx.Storage()), "")
			if err := ag.SetBand(liveops.Under13); err != nil {
				t.Fatalf("SetBand: %v", err)
			}
			p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
				AgeGate: ag,
				MiniGame: &liveops.MiniGamePurchasesOptions{
					CreateOrder: func(string, int, func(liveops.MiniGameOrder, error)) { created = true },
				},
			})
		})
		var res liveops.BuyResult
		var err error
		p.Buy("gem_60", 1, func(r liveops.BuyResult, e error) { res, err = r, e })
		app.Settle()
		if created || res != liveops.BuyFailed || !errors.Is(err, liveops.ErrParentalGateRequired) {
			t.Fatalf("created=%v res=%v err=%v", created, res, err)
		}
	})

	t.Run("CreateOrder validation, BuyOffer refusal and terminal CheckDelivery error", func(t *testing.T) {
		var p *liveops.Purchases
		var orderOut liveops.MiniGameOrder
		var checkErr error
		app := nsgotest.StartApp(t, func(cx *core.Scope) {
			p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
				MiniGame: &liveops.MiniGamePurchasesOptions{
					CreateOrder: func(_ string, _ int, done func(liveops.MiniGameOrder, error)) {
						done(orderOut, nil)
					},
					RequestPayment: func(_ miniprogram.Payment, done func(error)) { done(nil) },
					CheckDelivery:  func(_ string, done func(bool, error)) { done(false, checkErr) },
				},
			})
		})

		var res liveops.BuyResult
		var err error
		p.Buy("gem_60", 1, func(r liveops.BuyResult, e error) { res, err = r, e })
		app.Settle()
		if res != liveops.BuyFailed || err == nil {
			t.Fatalf("empty OutTradeNo: res=%v err=%v", res, err)
		}

		p.BuyOffer("pass", nil, func(r liveops.BuyResult, e error) { res, err = r, e })
		app.Settle()
		if res != liveops.BuyFailed || !errors.Is(err, core.PurchasesUnavailable) {
			t.Fatalf("BuyOffer in MiniGame mode: res=%v err=%v", res, err)
		}

		orderOut = liveops.MiniGameOrder{OutTradeNo: "ord-term-err"}
		checkErr = errors.New("order cancelled on server")
		p.Buy("gem_60", 1, func(r liveops.BuyResult, e error) { res, err = r, e })
		app.Settle()
		if res != liveops.BuyFailed || !errors.Is(err, checkErr) || p.Pending("gem_60") {
			t.Fatalf("terminal check err: res=%v err=%v pending=%v", res, err, p.Pending("gem_60"))
		}
	})

	t.Run("Concurrent pending orders for same product keep Pending true until all confirm", func(t *testing.T) {
		var p *liveops.Purchases
		seq := 0
		app := nsgotest.StartApp(t, func(cx *core.Scope) {
			p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
				MiniGame: &liveops.MiniGamePurchasesOptions{
					ConfirmTimeout: -1,
					CreateOrder: func(_ string, _ int, done func(liveops.MiniGameOrder, error)) {
						seq++
						done(liveops.MiniGameOrder{OutTradeNo: fmt.Sprintf("ord-multi-%d", seq)}, nil)
					},
					RequestPayment: func(_ miniprogram.Payment, done func(error)) { done(nil) },
				},
			})
		})
		p.Buy("gem_60", 1, nil)
		p.Buy("gem_60", 1, nil)
		app.Settle()
		p.ConfirmMiniGameDelivery("ord-multi-1")
		app.Settle()
		if !p.Pending("gem_60") {
			t.Fatal("Pending(gem_60) cleared while second order still pending")
		}
		p.ConfirmMiniGameDelivery("ord-multi-2")
		app.Settle()
		if p.Pending("gem_60") {
			t.Fatal("Pending(gem_60) stayed true after all orders confirmed")
		}
	})

	t.Run("Default miniprogram.RequestPayment reports PurchasesUnavailable outside mini game host", func(t *testing.T) {
		var p *liveops.Purchases
		app := nsgotest.StartApp(t, func(cx *core.Scope) {
			p = liveops.NewPurchases(cx, liveops.PurchasesOptions{
				MiniGame: &liveops.MiniGamePurchasesOptions{
					CreateOrder: func(_ string, _ int, done func(liveops.MiniGameOrder, error)) {
						done(liveops.MiniGameOrder{OutTradeNo: "ord-unavail"}, nil)
					},
				},
			})
		})
		var res liveops.BuyResult
		var err error
		p.Buy("gem_60", 1, func(r liveops.BuyResult, e error) { res, err = r, e })
		app.Settle()
		if res != liveops.BuyFailed || !errors.Is(err, core.PurchasesUnavailable) || !errors.Is(err, miniprogram.ErrUnsupported) {
			t.Fatalf("default RequestPayment outside host: res=%v err=%v", res, err)
		}
	})
}
