package wechatpay_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
)

// SignOrder builds the signData a mini game client passes to wx.requestMidasPaymentGameItem, signed with the payment AppKey and the player's session key; the AppKey stays on the server.
func ExampleSignOrder() {
	signData, paySig, signature, err := wechatpay.SignOrder("app-key-sandbox", "session-key", wechatpay.Order{
		OfferID:     "1450000000",
		ProductID:   "gem_60",
		GoodsPrice:  600,
		BuyQuantity: 2,
		OutTradeNo:  "order-20261128-0001",
		Env:         wechatpay.EnvSandbox,
		Attach:      "slot=1",
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(signData)
	fmt.Println(paySig)
	fmt.Println(signature)
	// Output:
	// {"mode":"goods","offerId":"1450000000","buyQuantity":2,"env":1,"currencyType":"CNY","productId":"gem_60","goodsPrice":600,"outTradeNo":"order-20261128-0001","attach":"slot=1"}
	// 15f6ad866787629a8bbb042046a5e1414f2f0949612849a57c14b10acd13c1f6
	// 45270062cdf69a404c45b4f7a85b22d1d6b284518c4e4d6d83a54fe3fc00aaf3
}
