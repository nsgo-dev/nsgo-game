package storeverify_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify"
)

func TestSteamMicroTxnInitFinalizeQueryVerify(t *testing.T) {
	var seenPaths []string
	var lastInitForm map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPaths = append(seenPaths, r.URL.Path)
		switch r.URL.Path {
		case "/ISteamMicroTxn/InitTxn/v3/", "/ISteamMicroTxnSandbox/InitTxn/v3/":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			_ = r.ParseForm()
			lastInitForm = map[string]string{
				"key":            r.FormValue("key"),
				"appid":          r.FormValue("appid"),
				"orderid":        r.FormValue("orderid"),
				"steamid":        r.FormValue("steamid"),
				"itemcount":      r.FormValue("itemcount"),
				"currency":       r.FormValue("currency"),
				"usersession":    r.FormValue("usersession"),
				"itemid[0]":      r.FormValue("itemid[0]"),
				"qty[0]":         r.FormValue("qty[0]"),
				"amount[0]":      r.FormValue("amount[0]"),
				"description[0]": r.FormValue("description[0]"),
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": map[string]any{
					"result": "OK",
					"params": map[string]any{
						"orderid":  "1001",
						"transid":  "998877665544332211",
						"steamurl": "https://checkout.steampowered.com/pay/1001",
					},
				},
			})
		case "/ISteamMicroTxn/FinalizeTxn/v2/":
			_ = r.ParseForm()
			switch r.FormValue("orderid") {
			case "1001":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"response": map[string]any{
						"result": "OK",
						"params": map[string]any{"orderid": "1001", "transid": "998877665544332211"},
					},
				})
			case "1002":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"response": map[string]any{
						"result": "Failure",
						"error":  map[string]any{"errorcode": 6, "errordesc": "Transaction has already been committed"},
					},
				})
			case "1003":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"response": map[string]any{
						"result": "Failure",
						"error":  map[string]any{"errorcode": 101, "errordesc": "Time limit for finalization has been exceeded"},
					},
				})
			case "1004":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"response": map[string]any{
						"result": "Failure",
						"error":  map[string]any{"errorcode": 104, "errordesc": "Denied due to fraud detection"},
					},
				})
			}
		case "/ISteamMicroTxn/QueryTxn/v2/", "/ISteamMicroTxnSandbox/QueryTxn/v2/":
			oid := r.URL.Query().Get("orderid")
			switch oid {
			case "3001":
				_, _ = w.Write([]byte(`{"response":{"result":"OK","params":null}}`))
				return
			case "3002":
				_, _ = w.Write([]byte(`{"response":{"result":"OK","params":{"orderid":"3002","transid":"1","status":"Succeeded","items":[{"itemid":4294967296,"qty":1,"amount":100}]}}}`))
				return
			case "3003":
				_, _ = w.Write([]byte(`{"response":{"result":"OK","params":{"orderid":"3003","transid":"1","status":"Succeeded","items":[{"itemid":1,"qty":4294967296,"amount":100}]}}}`))
				return
			case "3004":
				_, _ = w.Write([]byte(`{"response":{"result":"OK","params":{"orderid":"3004","transid":0,"status":"Succeeded","currency":"USD","items":[{"itemid":501,"qty":1,"amount":100}]}}}`))
				return
			}
			status := "Succeeded"
			switch oid {
			case "2001":
				status = "Refunded"
			case "2002":
				status = "ChargedBack"
			case "2003":
				status = "Init"
			case "2004":
				status = "Failed"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": map[string]any{
					"result": "OK",
					"params": map[string]any{
						"orderid":  oid,
						"transid":  998877665544332211,
						"steamid":  "76561198000000001",
						"status":   status,
						"currency": "USD",
						"time":     "2026-06-01T12:00:00Z",
						"country":  "US",
						"usstate":  "WA",
						"items": []map[string]any{
							{
								"itemid":     "501",
								"qty":        2,
								"amount":     "998",
								"vat":        0,
								"itemstatus": status,
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	v := &storeverify.SteamMicroTxnVerifier{
		WebAPIKey:  "pub-key-demo",
		AppID:      480,
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	initRes, err := v.InitTxn(context.Background(), storeverify.SteamInitTxnRequest{
		OrderID:  1001,
		SteamID:  "76561198000000001",
		Currency: "USD",
		Items: []storeverify.SteamTxnItem{
			{ItemID: 501, Quantity: 2, Amount: 998, Description: "500 Gems"},
		},
	})
	if err != nil {
		t.Fatalf("InitTxn: %v", err)
	}
	if initRes.OrderID != 1001 || initRes.TransID != 998877665544332211 || initRes.SteamURL == "" {
		t.Fatalf("unexpected InitTxn result: %+v", initRes)
	}
	if lastInitForm["appid"] != "480" || lastInitForm["itemcount"] != "1" || lastInitForm["usersession"] != "client" || lastInitForm["amount[0]"] != "998" {
		t.Fatalf("unexpected form: %+v", lastInitForm)
	}

	// Sandbox mode switches to ISteamMicroTxnSandbox.
	sandbox := *v
	sandbox.Sandbox = true
	if _, err := sandbox.InitTxn(context.Background(), storeverify.SteamInitTxnRequest{
		OrderID:  1001,
		SteamID:  "76561198000000001",
		Currency: "USD",
		Items:    []storeverify.SteamTxnItem{{ItemID: 501, Quantity: 1, Amount: 499, Description: "Pack"}},
	}); err != nil {
		t.Fatalf("sandbox InitTxn: %v", err)
	}
	if seenPaths[1] != "/ISteamMicroTxnSandbox/InitTxn/v3/" {
		t.Fatalf("sandbox path = %q", seenPaths[1])
	}

	// FinalizeTxn OK + error code mappings.
	fin, err := v.FinalizeTxn(context.Background(), 1001)
	if err != nil || fin.OrderID != 1001 || fin.TransID != 998877665544332211 {
		t.Fatalf("FinalizeTxn OK: fin=%+v err=%v", fin, err)
	}
	if _, err := v.FinalizeTxn(context.Background(), 1002); !errors.Is(err, storeverify.ErrPurchaseConsumed) {
		t.Fatalf("already committed: err=%v, want ErrPurchaseConsumed", err)
	}
	if _, err := v.FinalizeTxn(context.Background(), 1003); !errors.Is(err, storeverify.ErrPurchaseExpired) {
		t.Fatalf("expired finalize: err=%v, want ErrPurchaseExpired", err)
	}
	_, err = v.FinalizeTxn(context.Background(), 1004)
	var steamErr *storeverify.SteamAPIError
	if !errors.As(err, &steamErr) || steamErr.Code != 104 || !errors.Is(err, storeverify.ErrPurchaseRevoked) {
		t.Fatalf("fraud finalize: err=%v", err)
	}

	// VerifyTxn across Succeeded, Refunded, ChargedBack, Init, and Failed.
	st, err := v.VerifyTxn(context.Background(), 1001, 0)
	if err != nil {
		t.Fatalf("VerifyTxn Succeeded: %v", err)
	}
	if !st.Succeeded() || st.Revoked() || st.Pending() || !st.Time.Equal(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected status: %+v", st)
	}
	tx := st.ToTransaction("gems_500")
	if tx.TransactionID != "1001" || tx.ProductID != "gems_500" || tx.Quantity != 2 || tx.Price != 998 || tx.Currency != "USD" {
		t.Fatalf("unexpected tx: %+v", tx)
	}
	if _, err := v.VerifyTxn(context.Background(), 2001, 0); !errors.Is(err, storeverify.ErrPurchaseRevoked) {
		t.Fatalf("Refunded: err=%v, want ErrPurchaseRevoked", err)
	}
	if _, err := v.VerifyTxn(context.Background(), 2002, 0); !errors.Is(err, storeverify.ErrPurchaseRevoked) {
		t.Fatalf("ChargedBack: err=%v, want ErrPurchaseRevoked", err)
	}
	if _, err := v.VerifyTxn(context.Background(), 2003, 0); !errors.Is(err, storeverify.ErrPurchasePending) {
		t.Fatalf("Init: err=%v, want ErrPurchasePending", err)
	}
	if _, err := v.VerifyTxn(context.Background(), 2004, 0); !errors.Is(err, storeverify.ErrInvalidResponse) {
		t.Fatalf("Failed: err=%v, want ErrInvalidResponse", err)
	}

	// Sandbox QueryTxn propagates Sandbox=true to ToTransaction().Environment == EnvSandbox.
	sandboxStatus, err := sandbox.VerifyTxn(context.Background(), 1001, 0)
	if err != nil || !sandboxStatus.Sandbox {
		t.Fatalf("sandbox VerifyTxn: st=%+v err=%v", sandboxStatus, err)
	}
	if got := sandboxStatus.ToTransaction("gems_500").Environment; got != storeverify.EnvSandbox {
		t.Fatalf("sandbox ToTransaction Environment = %q, want %q", got, storeverify.EnvSandbox)
	}

	// Zero TransID emits empty OriginalTransactionID (not "0").
	zeroTrans, err := v.VerifyTxn(context.Background(), 3004, 0)
	if err != nil {
		t.Fatalf("zero TransID VerifyTxn: %v", err)
	}
	if got := zeroTrans.ToTransaction("").OriginalTransactionID; got != "" {
		t.Fatalf("zero TransID OriginalTransactionID = %q, want empty", got)
	}

	// "params": null and uint64 -> uint32 itemid/qty overflow return ErrInvalidResponse.
	if _, err := v.QueryTxn(context.Background(), 3001, 0); !errors.Is(err, storeverify.ErrInvalidResponse) {
		t.Fatalf("params null: err=%v, want ErrInvalidResponse", err)
	}
	if _, err := v.QueryTxn(context.Background(), 3002, 0); !errors.Is(err, storeverify.ErrInvalidResponse) {
		t.Fatalf("itemid overflow: err=%v, want ErrInvalidResponse", err)
	}
	if _, err := v.QueryTxn(context.Background(), 3003, 0); !errors.Is(err, storeverify.ErrInvalidResponse) {
		t.Fatalf("qty overflow: err=%v, want ErrInvalidResponse", err)
	}
}

func TestSteamMicroTxnValidationAndKeyRedaction(t *testing.T) {
	// Closed server triggers transport error; WebAPIKey in QueryTxn URL must never leak.
	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	v := &storeverify.SteamMicroTxnVerifier{
		WebAPIKey: "secret-steam-key",
		AppID:     480,
		BaseURL:   closedURL,
	}
	_, err := v.QueryTxn(context.Background(), 1001, 0)
	if err == nil {
		t.Fatal("expected transport error")
	}
	if strings.Contains(err.Error(), "secret-steam-key") {
		t.Fatalf("WebAPIKey leaked in error: %v", err)
	}

	// Config and parameter validation.
	if _, err := (&storeverify.SteamMicroTxnVerifier{}).QueryTxn(context.Background(), 1, 0); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("missing config: err=%v", err)
	}
	if _, err := v.QueryTxn(context.Background(), 0, 0); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("zero ids: err=%v", err)
	}
	if _, err := v.InitTxn(context.Background(), storeverify.SteamInitTxnRequest{
		OrderID:     1,
		SteamID:     "76561198000000001",
		Currency:    "USD",
		UserSession: "web", // missing IPAddress
		Items:       []storeverify.SteamTxnItem{{ItemID: 1, Quantity: 1, Amount: 100, Description: "Item"}},
	}); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("web without ip: err=%v", err)
	}
	if _, err := v.InitTxn(context.Background(), storeverify.SteamInitTxnRequest{
		OrderID:  1,
		SteamID:  "not-digits",
		Currency: "USD",
		Items:    []storeverify.SteamTxnItem{{ItemID: 1, Quantity: 1, Amount: 100, Description: "Item"}},
	}); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("bad steamid: err=%v", err)
	}
	for _, badSteamID := range []string{"0", "000", "18446744073709551616", "+76561198000000001"} {
		if _, err := v.InitTxn(context.Background(), storeverify.SteamInitTxnRequest{
			OrderID:  1,
			SteamID:  badSteamID,
			Currency: "USD",
			Items:    []storeverify.SteamTxnItem{{ItemID: 1, Quantity: 1, Amount: 100, Description: "Item"}},
		}); !errors.Is(err, storeverify.ErrInvalidConfig) {
			t.Fatalf("bad steamid %q: err=%v, want ErrInvalidConfig", badSteamID, err)
		}
	}
	if _, err := v.InitTxn(context.Background(), storeverify.SteamInitTxnRequest{
		OrderID:  1,
		SteamID:  "76561198000000001",
		Currency: "usd", // lowercase rejected
		Items:    []storeverify.SteamTxnItem{{ItemID: 1, Quantity: 1, Amount: 100, Description: "Item"}},
	}); !errors.Is(err, storeverify.ErrInvalidConfig) {
		t.Fatalf("bad currency: err=%v", err)
	}

	// HTTP 307/308 redirects must be refused so WebAPIKey is never forwarded to another host.
	var targetHit bool
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/stolen", http.StatusTemporaryRedirect)
	}))
	defer redirectSrv.Close()

	rv := &storeverify.SteamMicroTxnVerifier{
		WebAPIKey:  "secret-redirect-key",
		AppID:      480,
		BaseURL:    redirectSrv.URL,
		HTTPClient: redirectSrv.Client(),
	}
	_, err = rv.QueryTxn(context.Background(), 1001, 0)
	if err == nil {
		t.Fatal("expected redirect refusal error")
	}
	if targetHit {
		t.Fatal("redirect target was contacted; WebAPIKey could leak")
	}
	if strings.Contains(err.Error(), "secret-redirect-key") {
		t.Fatalf("WebAPIKey leaked in redirect error: %v", err)
	}
}
