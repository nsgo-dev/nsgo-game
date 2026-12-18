package admin_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

// printAudit prints each record a Server logs.
type printAudit struct{}

func (printAudit) Log(r audit.Record) { fmt.Println("audit:", r.Actor, r.Action, r.Subject) }

// A service registers its operator routes on a Server, each behind one permission. The Server authenticates the operator, checks the permission and writes the audit record; a request without a session or token gets 401.
func ExampleServer_Handle() {
	ops, err := admin.ParseOperators([]byte("version: 1\noperators:\n  - id: ci\n    role: viewer\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	srv, err := admin.New(admin.Options{Service: "accounts", Operators: ops, Audit: printAudit{}})
	if err != nil {
		fmt.Println(err)
		return
	}
	err = srv.Handle(admin.Route{
		Method:     http.MethodPost,
		Path:       "/admin/v1/accounts/{id}/suspend",
		Permission: "accounts.suspend",
		Handler: func(w http.ResponseWriter, r *http.Request, c *admin.Call) {
			c.SetSubject("account:" + r.PathValue("id"))
			w.WriteHeader(http.StatusNoContent)
		},
	})
	fmt.Println(err)

	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/admin/v1/accounts/42/suspend", nil))
	fmt.Println(w.Code)

	viewer := &admin.Principal{Operator: "ci", Role: admin.RoleViewer, Permissions: []string{"*.read"}}
	fmt.Println(viewer.Can("accounts.read"), viewer.Can("accounts.suspend"), viewer.Actor())
	// Output:
	// <nil>
	// audit: anonymous admin.denied /admin/v1/accounts/42/suspend
	// 401
	// true false op:ci
}
