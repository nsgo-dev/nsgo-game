package remoteconfig_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
)

func ExampleDocument_Evaluate() {
	raw := []byte(`version: 1
serial: 3
keys:
  - name: starter_pack_price
    type: int
    default: 499
  - name: double_xp
    type: bool
    default: false
rules:
  - id: ios-double-xp
    when:
      platforms: [ios]
    values:
      double_xp: true
experiments:
  - id: starter_pack_ab
    salt: starter-2026
    variants:
      - id: control
        weight: 5000
      - id: discount
        weight: 5000
        values:
          starter_pack_price: 299
`)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	signed, err := remoteconfig.SignBytes(raw, priv)
	if err != nil {
		panic(err)
	}
	doc, err := remoteconfig.VerifyBytes(signed, pub)
	if err != nil {
		panic(err)
	}
	res := doc.Evaluate(remoteconfig.Identity{
		AccountID:  "player-42",
		Platform:   "ios",
		AppVersion: "1.2.0",
	}, remoteconfig.EvalOptions{Now: time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)})

	fmt.Println("double_xp:", res.Bool("double_xp", false))
	fmt.Println("exposures:", len(res.Exposures))
	// Output:
	// double_xp: true
	// exposures: 1
}
