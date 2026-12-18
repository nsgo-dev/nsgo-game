package economy

import (
	"net/http"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

// Permissions of the operator routes AdminRoutes returns. The built-in admin roles grant them: viewer has PermRead ("*.read"), support has PermRead, PermGrant and PermDebit, operator and owner have all three.
const (
	// PermRead lets an operator inspect an account's wallet, inventory and ledger.
	PermRead = "economy.read"
	// PermGrant lets an operator grant currency to an account for support adjustments.
	PermGrant = "economy.grant"
	// PermDebit lets an operator debit currency from an account for support adjustments.
	PermDebit = "economy.debit"
)

// adminBase is the path every economy operator route starts with.
const adminBase = admin.RoutePrefix + "economy"

// AdminRoutes returns the service's operator routes for the admin listener (admin.ListenOptions.Routes or admin.Server.Handle). The admin server authenticates the operator, checks the permission and writes an audit record for every grant and debit with subject "account:<id>".
//
//	GET  /admin/v1/economy/accounts/{id}/wallet   economy.read   -> {"account", "balances", "inventory", "sequence"}
//	GET  /admin/v1/economy/accounts/{id}/ledger   economy.read   -> {"entries": [...], "nextCursor"}
//	POST /admin/v1/economy/accounts/{id}/grant    economy.grant  {"currency", "amount", "key", "reason"} -> LedgerEntry
//	POST /admin/v1/economy/accounts/{id}/debit    economy.debit  {"currency", "amount", "key", "reason"} -> LedgerEntry
//
// Both grant and debit are idempotent by key and require a non-empty reason (taken from the JSON body, falling back to admin.ReasonHeader when omitted from the body). Their audit records record currency, amount, key, reason, seq and balance.
func (s *Service) AdminRoutes() []admin.Route {
	acct := adminBase + "/accounts/{id}"
	return []admin.Route{
		{Method: http.MethodGet, Path: acct + "/wallet", Permission: PermRead, Handler: s.adminWallet},
		{Method: http.MethodGet, Path: acct + "/ledger", Permission: PermRead, Handler: s.adminLedger},
		{Method: http.MethodPost, Path: acct + "/grant", Permission: PermGrant, Handler: s.adminGrant},
		{Method: http.MethodPost, Path: acct + "/debit", Permission: PermDebit, Handler: s.adminDebit},
	}
}

type adminAdjustRequest struct {
	Currency string `json:"currency"`
	Amount   int64  `json:"amount"`
	Key      string `json:"key"`
	Reason   string `json:"reason"`
}

func (s *Service) adminWallet(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	account := r.PathValue("id")
	c.SetSubject("account:" + account)
	st, err := s.State(r.Context(), account)
	if err != nil {
		writeError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, walletResponseFrom(st))
}

func (s *Service) adminLedger(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	account := r.PathValue("id")
	c.SetSubject("account:" + account)
	limit, before, ok := parseHistoryQuery(r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	page, err := s.History(r.Context(), account, limit, before)
	if err != nil {
		writeError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, ledgerPageResponseFrom(page))
}

func (s *Service) adminGrant(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	s.adminAdjust(w, r, c, true)
}

func (s *Service) adminDebit(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	s.adminAdjust(w, r, c, false)
}

func (s *Service) adminAdjust(w http.ResponseWriter, r *http.Request, c *admin.Call, isGrant bool) {
	account := r.PathValue("id")
	c.SetSubject("account:" + account)
	var req adminAdjustRequest
	if !decodeStrictJSON(w, r, &req) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	reason := req.Reason
	if reason == "" {
		reason = r.Header.Get(admin.ReasonHeader)
	}
	c.Set("currency", req.Currency)
	c.Set("amount", req.Amount)
	c.Set("key", req.Key)
	if reason != "" {
		c.Set("reason", reason)
	}
	actor := c.Principal.Actor()
	var (
		entry LedgerEntry
		err   error
	)
	if isGrant {
		entry, err = s.AdminGrant(r.Context(), account, req.Currency, req.Amount, req.Key, reason, actor)
	} else {
		entry, err = s.AdminDebit(r.Context(), account, req.Currency, req.Amount, req.Key, reason, actor)
	}
	if err != nil {
		writeError(w, err, false)
		return
	}
	c.Set("seq", entry.Seq)
	if len(entry.Currencies) > 0 {
		c.Set("balance", entry.Currencies[0].Balance)
	}
	writeJSON(w, http.StatusOK, ledgerEntryResponseFrom(entry))
}
