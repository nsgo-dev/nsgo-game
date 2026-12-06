package liveops

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
)

// LedgerLimit is how many transaction IDs each list of a Ledger keeps; the oldest are dropped past it to bound the save's size. A store hands a game only its unfinished transactions again, and a finished transaction is never far back in the list, so no credit repeats. A refund, though, can come weeks after its purchase: one whose ID has been dropped, after LedgerLimit newer consumables were credited, is finished without running Revoke.
const LedgerLimit = 1024

// ErrNoLedger is what Buy and every delivery answer when PurchasesOptions has no Ledger to record credits in.
var ErrNoLedger = errors.New("liveops: purchases need a ledger")

// Ledger records the transactions a game has credited and revoked, so each is applied once across runs. Keep it inside the state PurchasesOptions.Save writes, beside the coins, lives or other state a credit changes: the credit and its record then reach the disk in one write, so a kill before that write loses both and the store's redelivery credits it again, and a kill after it finds the record and only finishes the transaction.
type Ledger struct {
	// Credited are the IDs of consumable transactions credited, oldest first.
	Credited []string `json:"credited,omitempty"`
	// Revoked are the IDs of credited consumable transactions whose refund or revocation was taken back, oldest first.
	Revoked []string `json:"revoked,omitempty"`
}

// HasCredited reports whether the transaction whose ID is id was credited.
func (l Ledger) HasCredited(id string) bool { return slices.Contains(l.Credited, id) }

// HasRevoked reports whether the refund or revocation of the transaction whose ID is id was taken back.
func (l Ledger) HasRevoked(id string) bool { return slices.Contains(l.Revoked, id) }

// record appends id to list, dropping the oldest IDs past LedgerLimit.
func record(list []string, id string) []string {
	list = append(list, id)
	if n := len(list) - LedgerLimit; n > 0 {
		list = slices.Delete(list, 0, n)
	}
	return list
}

// BuyResult is how a Buy ended without an error.
type BuyResult int

const (
	// BuyFailed is the result that goes with an error.
	BuyFailed BuyResult = iota
	// Bought: the purchase went through and was delivered, its credit saved or its unlock owned.
	Bought
	// BuyPending: the purchase waits for approval, as Ask to Buy's does; Pending reports it until its transaction arrives through the store's updates, which deliver it as Buy would have.
	BuyPending
	// BuyCancelled: the user closed the store's sheet.
	BuyCancelled
)

// String returns "failed", "bought", "pending" or "cancelled".
func (r BuyResult) String() string {
	switch r {
	case Bought:
		return "bought"
	case BuyPending:
		return "pending"
	case BuyCancelled:
		return "cancelled"
	default:
		return "failed"
	}
}

// PurchasesOptions configures NewPurchases.
type PurchasesOptions struct {
	// Ledger is the game's record of credited transactions, which Save must persist along with the state Credit and Revoke change. Required unless Economy is set.
	Ledger *Ledger
	// Credit applies a consumable transaction to the game's state, tr.Quantity of tr.ProductID. It runs at most once per transaction ID, across runs too, as long as Save persists Ledger with that state. Not used when Economy is set.
	Credit func(tr core.Transaction)
	// Revoke takes back what a credited consumable gave when the store refunds or revokes it; nil keeps the credit. It runs at most once per transaction ID, as Credit does. Not used when Economy is set.
	Revoke func(tr core.Transaction)
	// Save persists the game's save, Ledger included, after Credit or Revoke changed it. A transaction is finished only once Save returns nil: after an error it stays unfinished, the store hands it to the app again at its next launch, and the ledger kept in memory or on disk keeps Credit from running twice. Required for consumables unless Economy is set.
	Save func() error
	// Verify hands tr, whose Signed is the store's JWS, to the game's server and calls done once with nil to accept it or an error to refuse it, from any goroutine. A refused transaction is neither delivered nor finished. nil accepts what the device verified, Transaction.Verified (or uses Economy for consumables when Economy is set).
	Verify func(tr core.Transaction, done func(error))
	// Economy, when set, verifies and credits consumable transactions directly into the player's server-owned wallet via EconomyClient.VerifyPurchase instead of crediting them into a client-side Ledger and Save. Ledger, Credit, Revoke and Save are not required when Economy is set.
	Economy *EconomyClient
	// AccountToken is the UUID of the game's own that each purchase carries to the store and the game's server, "" for none.
	AccountToken string
	// PreCheck, when set, is consulted synchronously before Buy or BuyOffer opens the store's purchase sheet. Returning a non-nil error (such as a minor spending-cap refusal) aborts the purchase immediately with BuyFailed without invoking the store sheet.
	PreCheck func(product string) error
	// PreCheckAsync, when set, runs after PreCheck before Buy or BuyOffer opens the store's purchase sheet (for example, to call a server-side spend-cap endpoint). Call done once with nil to proceed or an error to refuse the purchase, from any goroutine.
	PreCheckAsync func(product string, quantity int, done func(error))
	// OnError hears failures that no Buy or Restore answers: a transaction from the store's updates refused, unsaved or not finished, or entitlements the store could not answer.
	OnError func(tr core.Transaction, err error)
	// AgeGate, when set and in ChildMode, requires ParentalGate to succeed before Buy or BuyOffer
	// opens the store's sheet. If ChildMode is true and ParentalGate is nil, Buy and BuyOffer refuse
	// immediately with ErrParentalGateRequired.
	AgeGate *AgeGate
	// ParentalGate challenges the user (for example gameui.ParentalGate.Ask) before Buy or BuyOffer
	// proceeds while AgeGate is in ChildMode. A failed or cancelled gate answers BuyFailed with
	// ErrParentalGateFailed without opening the store sheet.
	ParentalGate ParentalGateFunc
	// MiniGame, when set, switches Purchases to mini game virtual payments (such as WeChat's
	// wx.requestMidasPaymentGameItem), where the game's server signs each order, NSGo's
	// miniprogram.RequestPayment runs the platform payment sheet, and the server confirms delivery
	// out-of-band. Ledger, Credit, Revoke and Save are not required when MiniGame is set.
	MiniGame *MiniGamePurchasesOptions
}

// Purchases sells a game's in-app products over NSGo's purchase services: it credits consumables into the save exactly once, keeps unlocks and subscriptions from the store's entitlements, restores them, follows purchases waiting for approval and hands each transaction to an optional server before delivering it. When PurchasesOptions.MiniGame is set, it instead runs the mini game virtual payment flow (server-signed orders, miniprogram.RequestPayment, and server-confirmed delivery). Its methods run on the scope's goroutine, as NSGo's callbacks do.
type Purchases struct {
	cx    *core.Scope
	opts  PurchasesOptions
	rev   *core.Signal[int]
	owned map[string]core.Transaction
	// pending are the products whose purchase waits for approval or server delivery confirmation.
	pending map[string]bool
	// inflight are the transactions being verified, saved and finished, by ID, with what waits for them.
	inflight map[string][]waiter
	// gen counts the unlocks delivered, and delivered holds the count at each product's latest, so a Refresh whose answer was asked for before it keeps it.
	gen       int
	delivered map[string]int
	// revoked are the IDs of unlocks and subscriptions refunded or revoked this run, which an entitlements answer asked for before the refund may still hold.
	revoked map[string]bool
	// miniOrders tracks in-flight and pending mini game orders by OutTradeNo.
	miniOrders map[string]*miniGamePendingOrder
	disposed   bool
}

// waiter is a delivery of tr waiting for the same transaction's delivery in flight.
type waiter struct {
	tr   core.Transaction
	done func(error)
}

// NewPurchases starts selling with opts under cx: it registers for the store's transaction updates, which hand over unfinished transactions as the app starts, and reads the user's current entitlements. When opts.MiniGame is set, it runs in mini game virtual payment mode instead of registering store transaction updates. Call it as the app starts, before the first frame, so no update waits.
func NewPurchases(cx *core.Scope, opts PurchasesOptions) *Purchases {
	p := &Purchases{
		cx:         cx,
		opts:       opts,
		rev:        core.NewSignal(cx, 0),
		owned:      map[string]core.Transaction{},
		pending:    map[string]bool{},
		inflight:   map[string][]waiter{},
		delivered:  map[string]int{},
		revoked:    map[string]bool{},
		miniOrders: map[string]*miniGamePendingOrder{},
	}
	cx.Cleanup(func() {
		p.disposed = true
		p.stopAllMiniOrders()
	})
	if opts.MiniGame != nil {
		return p
	}
	cx.OnPurchaseUpdate(func(tr core.Transaction) {
		p.handle(tr, func(err error) {
			if err != nil {
				p.report(tr, err)
			}
		})
	})
	if core.Untracked(cx, cx.Env().CanPurchase) {
		p.Refresh(nil)
	}
	return p
}

// Available reports whether this platform and build reach a store (core.Env.CanPurchase) or, in MiniGame mode, reach mini program virtual payments (core.Env.HasMiniProgramAPI(core.MiniProgramPayment), or true when MiniGamePurchasesOptions.RequestPayment is provided). Read in a reactive computation, it follows the host capability.
func (p *Purchases) Available() bool {
	if p.opts.MiniGame != nil {
		if p.opts.MiniGame.RequestPayment != nil {
			return true
		}
		return p.cx.Env().HasMiniProgramAPI(core.MiniProgramPayment)
	}
	return p.cx.Env().CanPurchase()
}

// Owned reports whether the user owns product now: a non-consumable or a subscription that is neither refunded nor past its expiration date at the scope's wall time. Read in a reactive computation, it follows purchases, refunds and restores.
func (p *Purchases) Owned(product string) bool {
	p.rev.Get()
	tr, ok := p.owned[product]
	if !ok {
		return false
	}
	return tr.ExpirationDate.IsZero() || p.cx.WallTime().Before(tr.ExpirationDate)
}

// Entitlement returns the latest transaction that gives the user product, and whether there is one, whatever its expiration date.
func (p *Purchases) Entitlement(product string) (core.Transaction, bool) {
	p.rev.Get()
	tr, ok := p.owned[product]
	return tr, ok
}

// Pending reports whether a purchase of product waits for approval. Read in a reactive computation, it follows the approval. A request the approver declines produces no transaction, so Pending stays true until a transaction for product arrives, from a later Buy too, or the app restarts.
func (p *Purchases) Pending(product string) bool {
	p.rev.Get()
	return p.pending[product]
}

func (p *Purchases) requireParentalGate(answer func(BuyResult, error), proceed func()) {
	if p.opts.AgeGate == nil || !p.opts.AgeGate.ChildMode() {
		proceed()
		return
	}
	if p.opts.ParentalGate == nil {
		answer(BuyFailed, ErrParentalGateRequired)
		return
	}
	var answered atomic.Bool
	p.opts.ParentalGate(func(passed bool) {
		if answered.Swap(true) {
			return
		}
		p.cx.Post(func() {
			if !passed {
				answer(BuyFailed, ErrParentalGateFailed)
				return
			}
			proceed()
		})
	})
}

// Buy buys quantity of product (0 is 1) through the store's sheet (or through the MiniGame server-signed order flow when PurchasesOptions.MiniGame is set) and answers done once: Bought after the transaction or server delivery is confirmed, BuyPending or BuyCancelled, or BuyFailed with the error. When PurchasesOptions.AgeGate is in ChildMode, Buy requires PurchasesOptions.ParentalGate to pass first (failing with ErrParentalGateRequired when nil or ErrParentalGateFailed when declined). When PreCheck or PreCheckAsync returns an error, Buy answers BuyFailed before opening the store sheet or creating an order. done may be nil.
func (p *Purchases) Buy(product string, quantity int, done func(BuyResult, error)) {
	answer := func(r BuyResult, err error) {
		if done != nil {
			done(r, err)
		}
	}
	p.requireParentalGate(answer, func() {
		qty := quantity
		if qty <= 0 {
			qty = 1
		}
		if p.opts.MiniGame != nil {
			p.runPreCheck(product, qty, func(err error) {
				if err != nil {
					answer(BuyFailed, err)
					return
				}
				p.buyMiniGame(product, qty, answer)
			})
			return
		}
		if p.opts.Ledger == nil && p.opts.Economy == nil {
			answer(BuyFailed, ErrNoLedger)
			return
		}
		p.runPreCheck(product, qty, func(err error) {
			if err != nil {
				answer(BuyFailed, err)
				return
			}
			p.cx.Purchase(product, core.PurchaseOptions{AccountToken: p.opts.AccountToken, Quantity: quantity}, func(tr core.Transaction, err error) {
				switch {
				case errors.Is(err, core.PurchaseCancelled):
					answer(BuyCancelled, nil)
				case errors.Is(err, core.PurchasePending):
					p.pending[product] = true
					p.changed()
					answer(BuyPending, nil)
				case err != nil:
					answer(BuyFailed, err)
				default:
					p.handle(tr, func(err error) {
						if err != nil {
							answer(BuyFailed, err)
							return
						}
						answer(Bought, nil)
					})
				}
			})
		})
	})
}

// BuyOffer buys a subscription with a server-signed promotional offer. The offer is passed through to StoreKit; other targets (including MiniGame mode) reject it as unsupported. When PurchasesOptions.AgeGate is in ChildMode, BuyOffer requires PurchasesOptions.ParentalGate to pass first. When PreCheck or PreCheckAsync returns an error, BuyOffer answers BuyFailed before opening the store sheet.
func (p *Purchases) BuyOffer(product string, offer *core.PromotionalOffer, done func(BuyResult, error)) {
	answer := func(r BuyResult, err error) {
		if done != nil {
			done(r, err)
		}
	}
	p.requireParentalGate(answer, func() {
		if p.opts.MiniGame != nil {
			answer(BuyFailed, miniGameUnsupportedOfferError())
			return
		}
		if p.opts.Ledger == nil && p.opts.Economy == nil {
			answer(BuyFailed, ErrNoLedger)
			return
		}
		p.runPreCheck(product, 1, func(err error) {
			if err != nil {
				answer(BuyFailed, err)
				return
			}
			p.cx.Purchase(product, core.PurchaseOptions{AccountToken: p.opts.AccountToken, Offer: offer}, func(tr core.Transaction, err error) {
				if errors.Is(err, core.PurchaseCancelled) {
					answer(BuyCancelled, nil)
					return
				}
				if errors.Is(err, core.PurchasePending) {
					p.pending[product] = true
					p.changed()
					answer(BuyPending, nil)
					return
				}
				if err != nil {
					answer(BuyFailed, err)
					return
				}
				p.handle(tr, func(e error) {
					if e != nil {
						answer(BuyFailed, e)
					} else {
						answer(Bought, nil)
					}
				})
			})
		})
	})
}

func (p *Purchases) runPreCheck(product string, quantity int, next func(error)) {
	if p.opts.PreCheck != nil {
		if err := p.opts.PreCheck(product); err != nil {
			next(err)
			return
		}
	}
	if p.opts.PreCheckAsync == nil {
		next(nil)
		return
	}
	var answered atomic.Bool
	p.opts.PreCheckAsync(product, quantity, func(err error) {
		if answered.Swap(true) {
			return
		}
		p.cx.Post(func() { next(err) })
	})
}

// Refresh reads the user's current entitlements from the store and makes them what Owned reports, then answers done, which may be nil. In MiniGame mode, Refresh re-checks any pending mini game orders through MiniGamePurchasesOptions.CheckDelivery and confirms orders the server has delivered. An unlock delivered while the answer was on its way stays, unless the answer holds a later transaction for it, and one refunded meanwhile stays gone. NewPurchases calls it in store mode; call it again as the app returns to the foreground, which is also when Owned next notices a subscription that expired. An error goes to done, or to OnError when done is nil.
func (p *Purchases) Refresh(done func(error)) {
	if p.opts.MiniGame != nil {
		p.refreshMiniGame(done)
		return
	}
	asked := p.gen
	p.cx.CurrentEntitlements(func(txs []core.Transaction, err error) {
		if err == nil {
			owned := make(map[string]core.Transaction, len(txs))
			for _, tr := range txs {
				if tr.ProductType == core.ProductConsumable || !tr.RevocationDate.IsZero() || p.revoked[tr.ID] {
					continue
				}
				if o, ok := owned[tr.ProductID]; !ok || supersedes(tr, o) {
					owned[tr.ProductID] = tr
				}
			}
			for product, g := range p.delivered {
				o, ok := p.owned[product]
				if g <= asked || !ok {
					continue
				}
				if s, ok := owned[product]; !ok || supersedes(o, s) {
					owned[product] = o
				}
			}
			p.owned = owned
			p.changed()
		}
		switch {
		case done != nil:
			done(err)
		case err != nil:
			p.report(core.Transaction{}, err)
		}
	})
}

// Restore has the store bring the user's purchases up to date, which may ask them to sign in, then refreshes what Owned reports, and answers done, which may be nil: nil, or the store's error, core.PurchaseCancelled when the user declined to sign in. In MiniGame mode, Restore delegates to Refresh to reconcile pending orders. Call it only from a Restore Purchases button the user presses.
func (p *Purchases) Restore(done func(error)) {
	if p.opts.MiniGame != nil {
		p.Refresh(done)
		return
	}
	answer := func(err error) {
		if done != nil {
			done(err)
		}
	}
	p.cx.SyncPurchases(func(err error) {
		if err != nil {
			answer(err)
			return
		}
		p.Refresh(answer)
	})
}

// handle verifies, delivers and finishes tr, then calls done with why it was not delivered, or nil. A transaction already in flight waits for that run: the same copy of it takes its answer, and a changed one, such as its refund arriving while the purchase is verified, is handled after it.
func (p *Purchases) handle(tr core.Transaction, done func(error)) {
	if waiting, ok := p.inflight[tr.ID]; ok {
		p.inflight[tr.ID] = append(waiting, waiter{tr, done})
		return
	}
	p.inflight[tr.ID] = []waiter{{tr, done}}
	p.verify(tr, func(err error) {
		if err == nil {
			err = p.deliver(tr)
		}
		if err == nil {
			p.cx.FinishTransaction(tr.ID, func(err error) {
				// An unknown ID was finished already, which is what was asked.
				if err != nil && !errors.Is(err, core.PurchaseNotFound) {
					p.report(tr, err)
				}
			})
		}
		waiting := p.inflight[tr.ID]
		delete(p.inflight, tr.ID)
		p.changed()
		for _, w := range waiting {
			if sameCopy(w.tr, tr) {
				w.done(err)
			} else {
				p.handle(w.tr, w.done)
			}
		}
	})
}

// sameCopy reports whether a and b, which share an ID, say the same about it: neither a refund nor a renewal date tells them apart.
func sameCopy(a, b core.Transaction) bool {
	return a.RevocationDate.Equal(b.RevocationDate) && a.ExpirationDate.Equal(b.ExpirationDate)
}

// supersedes reports whether tr is the store's later word on its product than o: a newer copy of the same transaction, the one whose subscription period ends later, or else the later purchase or renewal.
func supersedes(tr, o core.Transaction) bool {
	switch {
	case tr.ID == o.ID:
		return true
	case !tr.ExpirationDate.IsZero() && !o.ExpirationDate.IsZero():
		return !tr.ExpirationDate.Before(o.ExpirationDate)
	default:
		return !tr.PurchaseDate.Before(o.PurchaseDate)
	}
}

// verify runs Verify (and Economy.VerifyPurchase for consumables when Economy is set) on tr and calls next once on the scope's goroutine.
func (p *Purchases) verify(tr core.Transaction, next func(error)) {
	runEconomy := func(err error) {
		if err != nil {
			next(err)
			return
		}
		if p.opts.Economy == nil || tr.ProductType != core.ProductConsumable {
			next(nil)
			return
		}
		if !tr.RevocationDate.IsZero() {
			// Server-side revocations arrive via App Store Server Notifications V2 -> economy.Service.RevokePurchase.
			next(nil)
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), purchaseVerifyTimeout)
			defer cancel()
			_, err := p.opts.Economy.VerifyPurchase(ctx, tr.Signed)
			p.cx.Post(func() { next(err) })
		}()
	}
	if p.opts.Verify == nil {
		if p.opts.Economy != nil && tr.ProductType == core.ProductConsumable {
			runEconomy(nil)
			return
		}
		if !tr.Verified {
			next(errors.New("liveops: the device could not verify transaction " + tr.ID))
			return
		}
		next(nil)
		return
	}
	var answered atomic.Bool
	p.opts.Verify(tr, func(err error) {
		if answered.Swap(true) {
			return
		}
		p.cx.Post(func() { runEconomy(err) })
	})
}

// deliver applies tr to the game: a consumable's credit or its revocation into the save, once each, or an unlock's ownership. When Economy is set, consumables were already credited into the server wallet in verify.
func (p *Purchases) deliver(tr core.Transaction) error {
	l := p.opts.Ledger
	if l == nil && p.opts.Economy == nil {
		return ErrNoLedger
	}
	delete(p.pending, tr.ProductID)
	if tr.ProductType != core.ProductConsumable {
		if tr.RevocationDate.IsZero() {
			// An older transaction, such as an expired renewal the store hands back unfinished at launch, leaves the later one owned.
			if o, ok := p.owned[tr.ProductID]; !ok || supersedes(tr, o) {
				p.owned[tr.ProductID] = tr
				p.gen++
				p.delivered[tr.ProductID] = p.gen
			}
		} else {
			p.revoked[tr.ID] = true
			if o, ok := p.owned[tr.ProductID]; ok && (o.ID == tr.ID || o.OriginalID == tr.OriginalID) {
				delete(p.owned, tr.ProductID)
			}
		}
		return nil
	}
	if p.opts.Economy != nil {
		// Server-owned wallet already credited this consumable inside verify.
		return nil
	}
	switch {
	case tr.RevocationDate.IsZero() && !l.HasCredited(tr.ID):
		if p.opts.Credit == nil || p.opts.Save == nil {
			return errors.New("liveops: consumable " + tr.ProductID + " needs Credit and Save")
		}
		p.opts.Credit(tr)
		l.Credited = record(l.Credited, tr.ID)
	case !tr.RevocationDate.IsZero() && l.HasCredited(tr.ID) && !l.HasRevoked(tr.ID) && p.opts.Revoke != nil:
		if p.opts.Save == nil {
			return errors.New("liveops: consumable " + tr.ProductID + " needs Save")
		}
		p.opts.Revoke(tr)
		l.Revoked = record(l.Revoked, tr.ID)
	default:
		// Credited or taken back already, maybe saved by a run killed before it finished the transaction, or a refund of one never credited.
		if p.opts.Save == nil {
			return nil
		}
	}
	// Saving again after an earlier run's failed save is what makes its credit durable before the finish.
	return p.opts.Save()
}

func (p *Purchases) changed() { p.rev.Update(func(n int) int { return n + 1 }) }

func (p *Purchases) report(tr core.Transaction, err error) {
	if p.opts.OnError != nil {
		p.opts.OnError(tr, err)
	}
}
