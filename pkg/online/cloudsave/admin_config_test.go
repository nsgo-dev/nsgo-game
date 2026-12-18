package cloudsave_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave"
)

const adminConfig = `version: 1
audience: cloudsave
maxSlotBytes: 1048576
maxSlots: 32
keepVersions: 5
admin:
  addr: 127.0.0.1:9091
  operators: operators.yaml
  audit: audit
  allowedOrigins:
    - https://console.example.com
  sessionTTL: 8h
  idleTimeout: 30m
`

func TestConfigAdminBlock(t *testing.T) {
	c, err := cloudsave.ParseConfig([]byte(adminConfig))
	if err != nil {
		t.Fatal(err)
	}
	if c.Admin == nil || c.Admin.Addr != "127.0.0.1:9091" || c.Admin.Operators != "operators.yaml" {
		t.Fatalf("admin = %+v", c.Admin)
	}
	out, err := c.Marshal()
	if err != nil || !bytes.Equal(out, []byte(adminConfig)) {
		t.Errorf("round trip: %v\n%s", err, out)
	}
	if c, err := cloudsave.ParseConfig([]byte("version: 1\nmaxSlotBytes: 1\nmaxSlots: 1\nkeepVersions: 1\n")); err != nil || c.Admin != nil {
		t.Errorf("without the block: %+v, %v", c.Admin, err)
	}
	_, err = cloudsave.ParseConfig([]byte("version: 1\nmaxSlotBytes: 1\nmaxSlots: 1\nkeepVersions: 1\nadmin:\n  operators: operators.yaml\n  audit: audit\n"))
	if e, ok := loaderr.As(err); !ok || e.Field != "admin.addr" || e.Line != 5 {
		t.Errorf("missing addr: %v", err)
	}
	_, err = cloudsave.ParseConfig([]byte("version: 1\nmaxSlotBytes: 1\nmaxSlots: 1\nkeepVersions: 1\nadmin:\n  addr: :1\n  operators: o\n  audit: a\n  port: 2\n"))
	if e, ok := loaderr.As(err); !ok || e.Line != 9 {
		t.Errorf("unknown admin field: %v", err)
	}
	_, err = cloudsave.ParseConfig([]byte("version: 1\naudience: admin\nmaxSlotBytes: 1\nmaxSlots: 1\nkeepVersions: 1\n"))
	if e, ok := loaderr.As(err); !ok || e.Field != "audience" {
		t.Errorf("admin audience: %v", err)
	}
}
