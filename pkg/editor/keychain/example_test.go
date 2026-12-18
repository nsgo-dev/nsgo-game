package keychain_test

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/keychain"
)

// Memory is the in-memory Store for tests: it validates service, account and secret like the OS keychains and never touches the host keychain.
func ExampleMemory() {
	var store keychain.Store = keychain.NewMemory()
	fmt.Println(store.Set("dev.nsgo.game.publish", "itch.io", "s3cret"))

	// Surrounding spaces are trimmed, so both spellings name the same entry.
	secret, err := store.Get(" dev.nsgo.game.publish ", "itch.io")
	fmt.Println(secret, err)
	fmt.Println(store.Set("dev.nsgo.game.publish", "-flag", "x"))

	fmt.Println(store.Delete("dev.nsgo.game.publish", "itch.io"))
	_, err = store.Get("dev.nsgo.game.publish", "itch.io")
	fmt.Println(errors.Is(err, keychain.ErrNotFound))
	fmt.Println(store.(*keychain.Memory).Len())
	// Output:
	// <nil>
	// s3cret <nil>
	// keychain: keychain service and account must not start with '-'
	// <nil>
	// true
	// 0
}
