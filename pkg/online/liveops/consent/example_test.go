package consent_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/consent"
)

type memoryStore map[string]string

func (m memoryStore) Get(k string) (string, bool) { v, ok := m[k]; return v, ok }
func (m memoryStore) Set(k, v string) error       { m[k] = v; return nil }

func ExampleConsent() {
	store := memoryStore{}
	c := consent.NewConsent(store, "", "2026-11", consent.OptIn)
	fmt.Println("initial analytics:", c.Allowed(consent.AnalyticsPurpose))
	_ = c.Set(consent.AnalyticsPurpose, consent.GrantedChoice, consent.ConsentSourcePrompt)
	fmt.Println("after grant:", c.Allowed(consent.AnalyticsPurpose))
	// Output:
	// initial analytics: false
	// after grant: true
}
