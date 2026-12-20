package liveops

import (
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/accountwire"
	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/miniprogram"
)

// MiniGameMinorLimitCode is the WeChat mini game virtual payment errCode (-15009) returned when
// the platform's minor-protection spending limit refuses a payment.
const MiniGameMinorLimitCode = -15009

const (
	defaultMiniGamePollInterval   = 1 * time.Second
	defaultMiniGameConfirmTimeout = 15 * time.Second
)

// MiniGameOrder is a server-signed virtual payment order returned by MiniGamePurchasesOptions.CreateOrder.
type MiniGameOrder struct {
	// OutTradeNo is the game server's unique order ID used to confirm delivery. Required.
	OutTradeNo string
	// Payment is the signed platform request passed to miniprogram.RequestPayment.
	// For WeChat mini game direct item purchases (wx.requestMidasPaymentGameItem),
	// build it with NewWeChatGameItemPayment(signData, paySig, signature).
	Payment miniprogram.Payment
}

// NewWeChatGameItemPayment builds a miniprogram.Payment for WeChat's
// wx.requestMidasPaymentGameItem from the signData, paySig and signature strings
// returned by wechatpay.SignOrder on the server.
func NewWeChatGameItemPayment(signData, paySig, signature string) miniprogram.Payment {
	return miniprogram.Payment{
		Item: true,
		Params: map[string]any{
			"signData":  signData,
			"paySig":    paySig,
			"signature": signature,
		},
	}
}

// MiniGamePurchasesOptions configures mini game virtual payments in PurchasesOptions.MiniGame.
// Buy asks the game's server for a signed order via CreateOrder, invokes NSGo's
// miniprogram.RequestPayment, and reports Bought only after the server confirms delivery
// (through CheckDelivery polling or Purchases.ConfirmMiniGameDelivery from a realtime push),
// keeping Pending(product) true and answering BuyPending while waiting past ConfirmTimeout.
// Platform minor-protection refusals (WeChat errCode -15009) are mapped so errors.Is matches
// antiaddiction.ErrSpendCapExceeded and accounts.ErrSpendCapExceeded, letting a game display
// one spending-limit message for both server PreCheck caps and platform refusals.
type MiniGamePurchasesOptions struct {
	// CreateOrder asks the game's server to create and sign a virtual payment order for quantity of product.
	// Required. Call done once with the signed order or an error, from any goroutine.
	CreateOrder func(product string, quantity int, done func(MiniGameOrder, error))
	// CheckDelivery asks the game's server whether outTradeNo has been delivered.
	// Call done once with (true, nil) when delivered, (false, nil) while delivery is still pending,
	// or (false, err) on a terminal error, from any goroutine. Optional when delivery is confirmed
	// solely through Purchases.ConfirmMiniGameDelivery (for example from a realtime push).
	CheckDelivery func(outTradeNo string, done func(delivered bool, err error))
	// OnDelivered runs on the scope's goroutine once per confirmed order, including orders that
	// finish delivering after Buy already answered BuyPending. Optional.
	OnDelivered func(product, outTradeNo string)
	// PollInterval is how often CheckDelivery is polled after payment succeeds. Defaults to 1s when <= 0.
	PollInterval time.Duration
	// ConfirmTimeout is how long Buy waits for server delivery confirmation before answering BuyPending
	// while keeping Pending(product) true until delivery arrives. Defaults to 15s when 0; negative values
	// answer BuyPending immediately after the payment sheet succeeds.
	ConfirmTimeout time.Duration
	// RequestPayment overrides miniprogram.RequestPayment when non-nil (for tests or custom hosts).
	// Call done once with nil on payment sheet success, core.PurchaseCancelled or miniprogram.ErrCancelled
	// on cancellation, or another error, from any goroutine.
	RequestPayment func(p miniprogram.Payment, done func(error))
}

type miniOrderPhase int

const (
	miniOrderPaying miniOrderPhase = iota
	miniOrderPending
)

type miniGamePendingOrder struct {
	product     string
	outTradeNo  string
	phase       miniOrderPhase
	done        func(BuyResult, error)
	stopPoll    func() bool
	stopTimeout func() bool
	polling     bool
}

func (o *miniGamePendingOrder) stopTimers() {
	if o.stopPoll != nil {
		o.stopPoll()
		o.stopPoll = nil
	}
	if o.stopTimeout != nil {
		o.stopTimeout()
		o.stopTimeout = nil
	}
}

func (o *miniGamePendingOrder) finish(r BuyResult, err error) {
	fn := o.done
	o.done = nil
	if fn != nil {
		fn(r, err)
	}
}

type miniGameSpendLimitError struct {
	err error
}

func (e miniGameSpendLimitError) Error() string {
	if e.err == nil {
		return antiaddiction.ErrSpendCapExceeded.Error()
	}
	return fmt.Sprintf("%s: %v", antiaddiction.ErrSpendCapExceeded, e.err)
}

func (e miniGameSpendLimitError) Unwrap() []error {
	return []error{antiaddiction.ErrSpendCapExceeded, accountwire.ErrSpendCapExceeded, e.err}
}

func mapMiniGamePaymentError(err error) error {
	if err == nil {
		return nil
	}
	var he *miniprogram.HostError
	if errors.As(err, &he) && he.Code == MiniGameMinorLimitCode {
		return miniGameSpendLimitError{err: err}
	}
	return err
}

func miniGameUnsupportedOfferError() error {
	return errors.Join(core.PurchasesUnavailable, miniprogram.ErrUnsupported)
}

// ConfirmMiniGameDelivery notifies Purchases that the game's server confirmed delivery of
// outTradeNo (for example after receiving a realtime notification push). If Buy is still waiting
// for that order (even if the client payment callback has not returned yet), Buy answers Bought;
// if Buy already answered BuyPending, Pending(product) clears and MiniGamePurchasesOptions.OnDelivered
// runs. Calling ConfirmMiniGameDelivery for an unknown or already-confirmed order is a no-op.
func (p *Purchases) ConfirmMiniGameDelivery(outTradeNo string) {
	if p.disposed || outTradeNo == "" {
		return
	}
	ord, ok := p.miniOrders[outTradeNo]
	if !ok {
		return
	}
	p.confirmMiniOrder(ord)
}

func (p *Purchases) buyMiniGame(product string, qty int, answer func(BuyResult, error)) {
	mg := p.opts.MiniGame
	if mg.CreateOrder == nil {
		answer(BuyFailed, errors.New("liveops: mini game purchases need CreateOrder"))
		return
	}
	var created atomic.Bool
	mg.CreateOrder(product, qty, func(order MiniGameOrder, err error) {
		if created.Swap(true) {
			return
		}
		p.cx.Post(func() {
			if p.disposed {
				return
			}
			if err != nil {
				answer(BuyFailed, err)
				return
			}
			if order.OutTradeNo == "" {
				answer(BuyFailed, errors.New("liveops: mini game order has empty OutTradeNo"))
				return
			}
			if p.miniOrders[order.OutTradeNo] != nil {
				answer(BuyFailed, fmt.Errorf("liveops: duplicate mini game order %q", order.OutTradeNo))
				return
			}
			ord := &miniGamePendingOrder{
				product:    product,
				outTradeNo: order.OutTradeNo,
				phase:      miniOrderPaying,
				done:       answer,
			}
			p.miniOrders[order.OutTradeNo] = ord
			p.requestMiniGamePayment(order.Payment, func(payErr error) {
				if p.disposed || p.miniOrders[ord.outTradeNo] != ord {
					return
				}
				switch {
				case errors.Is(payErr, core.PurchaseCancelled) || errors.Is(payErr, miniprogram.ErrCancelled):
					p.removeMiniOrder(ord)
					ord.finish(BuyCancelled, nil)
				case payErr != nil:
					p.removeMiniOrder(ord)
					ord.finish(BuyFailed, mapMiniGamePaymentError(payErr))
				default:
					// Platform sheet succeeded; wait for server delivery confirmation before reporting Bought.
					ord.phase = miniOrderPending
					p.syncMiniPending(ord.product)
					p.startMiniConfirm(ord)
				}
			})
		})
	})
}

func (p *Purchases) requestMiniGamePayment(pay miniprogram.Payment, done func(error)) {
	var answered atomic.Bool
	if fn := p.opts.MiniGame.RequestPayment; fn != nil {
		fn(pay, func(err error) {
			if answered.Swap(true) {
				return
			}
			p.cx.Post(func() { done(err) })
		})
		return
	}
	miniprogram.RequestPayment(p.cx, pay, func(err error) {
		if answered.Swap(true) {
			return
		}
		done(err)
	})
}

func (p *Purchases) startMiniConfirm(ord *miniGamePendingOrder) {
	mg := p.opts.MiniGame
	if mg.ConfirmTimeout < 0 {
		ord.finish(BuyPending, nil)
		return
	}
	timeout := mg.ConfirmTimeout
	if timeout == 0 {
		timeout = defaultMiniGameConfirmTimeout
	}
	ord.stopTimeout = p.cx.AfterFunc(timeout, func() {
		if p.disposed || p.miniOrders[ord.outTradeNo] != ord {
			return
		}
		ord.stopTimers()
		ord.finish(BuyPending, nil)
	})
	if mg.CheckDelivery != nil {
		p.pollMiniOrder(ord)
	}
}

func (p *Purchases) pollMiniOrder(ord *miniGamePendingOrder) {
	mg := p.opts.MiniGame
	if p.disposed || mg == nil || mg.CheckDelivery == nil || p.miniOrders[ord.outTradeNo] != ord || ord.done == nil || ord.polling {
		return
	}
	ord.polling = true
	var answered atomic.Bool
	mg.CheckDelivery(ord.outTradeNo, func(delivered bool, err error) {
		if answered.Swap(true) {
			return
		}
		p.cx.Post(func() {
			ord.polling = false
			if p.disposed || p.miniOrders[ord.outTradeNo] != ord {
				return
			}
			if delivered {
				p.confirmMiniOrder(ord)
				return
			}
			if err != nil {
				p.removeMiniOrder(ord)
				if ord.done != nil {
					ord.finish(BuyFailed, err)
				} else {
					p.report(core.Transaction{ID: ord.outTradeNo, ProductID: ord.product}, err)
				}
				return
			}
			if ord.done == nil {
				// ConfirmTimeout already answered BuyPending while this poll was in flight.
				return
			}
			interval := mg.PollInterval
			if interval <= 0 {
				interval = defaultMiniGamePollInterval
			}
			ord.stopPoll = p.cx.AfterFunc(interval, func() {
				p.pollMiniOrder(ord)
			})
		})
	})
}

func (p *Purchases) confirmMiniOrder(ord *miniGamePendingOrder) {
	p.removeMiniOrder(ord)
	if p.opts.MiniGame != nil && p.opts.MiniGame.OnDelivered != nil {
		p.opts.MiniGame.OnDelivered(ord.product, ord.outTradeNo)
	}
	ord.finish(Bought, nil)
}

func (p *Purchases) removeMiniOrder(ord *miniGamePendingOrder) {
	ord.stopTimers()
	if p.miniOrders[ord.outTradeNo] == ord {
		delete(p.miniOrders, ord.outTradeNo)
	}
	p.syncMiniPending(ord.product)
}

func (p *Purchases) syncMiniPending(product string) {
	hasPending := false
	for _, o := range p.miniOrders {
		if o.product == product && o.phase == miniOrderPending {
			hasPending = true
			break
		}
	}
	if hasPending {
		if !p.pending[product] {
			p.pending[product] = true
			p.changed()
		}
	} else if p.pending[product] {
		delete(p.pending, product)
		p.changed()
	}
}

func (p *Purchases) stopAllMiniOrders() {
	for _, ord := range p.miniOrders {
		ord.stopTimers()
	}
	clear(p.miniOrders)
}

func (p *Purchases) refreshMiniGame(done func(error)) {
	finish := func(err error) {
		switch {
		case done != nil:
			done(err)
		case err != nil:
			p.report(core.Transaction{}, err)
		}
	}
	mg := p.opts.MiniGame
	if p.disposed || mg == nil || mg.CheckDelivery == nil {
		finish(nil)
		return
	}
	var keys []string
	for k, ord := range p.miniOrders {
		if ord.phase == miniOrderPending {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		finish(nil)
		return
	}
	slices.Sort(keys)
	remaining := len(keys)
	var firstErr error
	for _, outTradeNo := range keys {
		ord := p.miniOrders[outTradeNo]
		var answered atomic.Bool
		mg.CheckDelivery(outTradeNo, func(delivered bool, err error) {
			if answered.Swap(true) {
				return
			}
			p.cx.Post(func() {
				if !p.disposed {
					if delivered && p.miniOrders[outTradeNo] == ord {
						p.confirmMiniOrder(ord)
					} else if err != nil && firstErr == nil {
						firstErr = err
					}
				}
				remaining--
				if remaining == 0 {
					finish(firstErr)
				}
			})
		})
	}
}
