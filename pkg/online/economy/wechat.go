package economy

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
)

// CreditWeChatDelivery validates d and grants the configured contents of d.GoodsInfo.ProductID
// (multiplied by d.GoodsInfo.Quantity) to account idempotently, using d.OutTradeNo as the
// transaction idempotency key. Replaying the same OutTradeNo for the same account returns the
// first PurchaseResult without granting again; another account claiming the same OutTradeNo
// receives ErrPurchaseClaimed.
func (s *Service) CreditWeChatDelivery(ctx context.Context, account string, d wechatpay.Delivery) (PurchaseResult, error) {
	if err := d.Validate(); err != nil {
		return PurchaseResult{}, fmt.Errorf("%w: %v", ErrInvalidPurchase, err)
	}
	return s.CreditPurchase(ctx, account, storeverify.Transaction{
		TransactionID: d.OutTradeNo,
		ProductID:     d.GoodsInfo.ProductID,
		Quantity:      d.GoodsInfo.Quantity,
	})
}
