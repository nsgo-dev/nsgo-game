package dialogue_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
)

func FuzzParseYarn(f *testing.F) {
	f.Add([]byte("title: Start\n---\nGuard: Halt! Who goes there?\n-> A friend\n    Guard: Pass.\n-> Nobody\n    <<jump Chase>>\n===\ntitle: Chase\n---\n<<set $alert = true>>\nGuard: Stop!\n===\n"))
	f.Add([]byte("title: Vars\n---\n<<declare $coins = 5>>\n<<if $coins >= 5>>\nMerchant: You have {$coins} coins.\n<<else>>\nMerchant: Come back later.\n<<endif>>\n===\n"))
	f.Add([]byte("title: Empty\n---\n===\n"))
	f.Add([]byte("---\n===\n"))
	f.Add([]byte(""))

	f.Fuzz(func(t *testing.T, data []byte) {
		src := string(data)
		var (
			script *dialogue.Script
			err    error
		)
		fuzztest.CheckAlloc(t, "ParseYarn", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			script, err = dialogue.ParseYarn(src)
		})
		if err != nil {
			return
		}
		if script == nil {
			t.Fatal("ParseYarn returned nil script with nil error")
		}
	})
}
