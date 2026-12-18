package storeverify_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"net/http"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
)

func ExampleAppStore_SignPromotionalOffer() {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	app := &storeverify.AppStore{
		BundleID:   "com.example.game",
		AppAppleID: 6449012345,
	}
	key := storeverify.OfferKey{KeyID: "ABC123DEF4", PrivateKey: priv}
	token := accounts.AppAccountToken("0123456789abcdef0123456789abcdef")

	offer, err := app.SignPromotionalOffer(key, "com.example.pass.monthly", "winback_50", token)
	if err != nil {
		panic(err)
	}
	fmt.Println(offer.ID, offer.KeyID, len(offer.Signature) > 0)
	// Output:
	// winback_50 ABC123DEF4 true
}

func ExampleAppStore_NotificationHandler() {
	verifier := &storeverify.AppStore{
		BundleID:     "com.example.game",
		AppAppleID:   6449012345,
		Environments: []storeverify.Environment{storeverify.EnvProduction},
	}

	mux := http.NewServeMux()
	mux.Handle("/webhooks/appstore", verifier.NotificationHandler(func(ctx context.Context, n storeverify.Notification) error {
		switch n.NotificationType {
		case storeverify.NotificationRefund:
			// Revoke n.Transaction.TransactionID for n.Transaction.AppAccountToken.
		case storeverify.NotificationDidRenew:
			// Extend subscription until n.Transaction.ExpiresDate.
		case storeverify.NotificationExpired:
			// Mark subscription expired for n.Transaction.AppAccountToken.
		}
		return nil
	}))
	fmt.Println(mux != nil)
	// Output:
	// true
}
