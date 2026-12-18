package console_test

import (
	"fmt"
	"net/http/httptest"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console"
)

// Example serves the console of an account service whose cloud save admin listener is on another origin, and reads the configuration the console loads first.
func Example() {
	h, err := console.Handler(console.Options{
		Service: console.ServiceAccounts,
		Config: &console.Config{Version: console.Version, Title: "Star Catcher", Services: console.Services{
			Cloudsave: "https://admin-cloudsave.example.com",
		}},
	})
	if err != nil {
		panic(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", console.ConfigPath, nil))
	fmt.Println(rec.Body.String())
	// Output: {"title":"Star Catcher","service":"accounts","services":{"accounts":"","cloudsave":"https://admin-cloudsave.example.com"}}
}
