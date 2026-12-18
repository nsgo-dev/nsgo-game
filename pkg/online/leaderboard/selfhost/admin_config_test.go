package selfhost_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

func TestConfigAdminBlock(t *testing.T) {
	const doc = `version: 1
boards:
  - name: high-score
    order: descending
    reset: allTime
admin:
  addr: 127.0.0.1:9092
  operators: operators.yaml
  audit: audit
`
	c, err := selfhost.ParseConfig([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := c.Marshal(); err != nil || !bytes.Equal(out, []byte(doc)) {
		t.Errorf("round trip: %v\n%s", err, out)
	}
	_, err = selfhost.ParseConfig([]byte("version: 1\naudience: admin\nboards:\n  - name: b\n    order: descending\n    reset: allTime\n"))
	if e, ok := loaderr.As(err); !ok || e.Field != "audience" {
		t.Errorf("admin audience: %v", err)
	}
}
