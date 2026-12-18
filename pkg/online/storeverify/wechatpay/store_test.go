package wechatpay_test

import (
	"context"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/storetest"
)

func TestMemoryStoreContract(t *testing.T) {
	storetest.Run(t, func(*testing.T) wechatpay.DeliveryStore { return wechatpay.NewMemoryStore() })
}

// sharedLocks holds order locks across processStores, as an advisory lock in a shared database does.
type sharedLocks struct {
	mu   sync.Mutex
	held map[string]chan struct{}
}

// processStore is one process's handle on a MemoryStore that two processes share.
type processStore struct {
	*wechatpay.MemoryStore
	locks *sharedLocks
}

func (s processStore) Lock(ctx context.Context, outTradeNo string) (func(), error) {
	for {
		s.locks.mu.Lock()
		released, held := s.locks.held[outTradeNo]
		if !held {
			released = make(chan struct{})
			s.locks.held[outTradeNo] = released
			s.locks.mu.Unlock()
			return func() {
				s.locks.mu.Lock()
				delete(s.locks.held, outTradeNo)
				s.locks.mu.Unlock()
				close(released)
			}, nil
		}
		s.locks.mu.Unlock()
		select {
		case <-released:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Handle takes the store's DeliveryLocker lock, so two Handlers, which share no in-process lock, deliver an order once.
func TestHandleTakesTheStoreLock(t *testing.T) {
	storetest.RunShared(t, func(*testing.T) (wechatpay.DeliveryStore, wechatpay.DeliveryStore) {
		mem := wechatpay.NewMemoryStore()
		locks := &sharedLocks{held: map[string]chan struct{}{}}
		return processStore{mem, locks}, processStore{mem, locks}
	})
}
