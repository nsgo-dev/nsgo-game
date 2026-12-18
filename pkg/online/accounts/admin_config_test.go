package accounts_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

// TestConfigReservesTheAdminAudience checks that no player can get a token an admin listener accepts: the configuration refuses "admin" as the game's audience and as an audience RefreshFor serves.
func TestConfigReservesTheAdminAudience(t *testing.T) {
	c := accounts.DefaultConfig("https://accounts.example.com", authtoken.AdminAudience)
	if e, ok := loaderr.As(c.Validate()); !ok || e.Field != "audience" {
		t.Errorf("audience admin: %v", c.Validate())
	}
	c = accounts.DefaultConfig("https://accounts.example.com", "my-game")
	c.Audiences = append(c.Audiences, authtoken.AdminAudience)
	if e, ok := loaderr.As(c.Validate()); !ok || e.Field != "audiences[2]" {
		t.Errorf("audiences admin: %v", c.Validate())
	}
	c.Audiences = c.Audiences[:2]
	c.Admin = &admin.Config{Addr: "127.0.0.1:9090", Operators: "operators.yaml", Audit: "audit"}
	data, err := c.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := accounts.ParseConfig(data)
	if err != nil || back.Admin == nil || back.Admin.Audit != "audit" {
		t.Errorf("admin block round trip: %+v, %v", back.Admin, err)
	}
	c.Admin.Audit = ""
	if e, ok := loaderr.As(c.Validate()); !ok || e.Field != "admin.audit" {
		t.Errorf("admin block without audit: %v", c.Validate())
	}
}
