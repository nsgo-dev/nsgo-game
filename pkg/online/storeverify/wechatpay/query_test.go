package wechatpay_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
)

// QueryOrder fixtures computed independently with `openssl dgst -sha256 -hmac <key>`:
//
//	BODY='{"openid":"o-player","offer_id":"1450000000","ts":1764500000,"zone_id":"1","env":1,"out_trade_no":"order-20261128-0001","biz_id":2}'
//	printf '/wxa/game/queryorderinfo&%s' "$BODY" | openssl dgst -sha256 -hmac "app-key-sandbox"
//	printf '%s' "$BODY" | openssl dgst -sha256 -hmac "session-key"
const (
	wantQueryBody   = `{"openid":"o-player","offer_id":"1450000000","ts":1764500000,"zone_id":"1","env":1,"out_trade_no":"order-20261128-0001","biz_id":2}`
	wantQueryPaySig = "4db6a804e3b2e16aa2b5e0cc3abb0e267d893192f3e5c5876eac3744ed7580fe"
	wantQuerySig    = "6c613b901a2dba397f7013da88f5d48d5dc92da3cd02ef6fcf5237ff7ee9f10a"
)

func TestQueryOrderSignsAndDecodesFixture(t *testing.T) {
	var gotPath, gotMethod, gotContentType string
	var gotToken, gotSigMethod, gotPaySig, gotSig, gotBody string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		gotContentType = r.Header.Get("Content-Type")
		q := r.URL.Query()
		gotToken = q.Get("access_token")
		gotSigMethod = q.Get("sig_method")
		gotPaySig = q.Get("pay_sig")
		gotSig = q.Get("signature")
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok","product_id":"gem_60","pay_state":2,"deliver_state":2,"pay_finish_time":1764500012,"out_trade_no":"order-20261128-0001","mch_order_no":"mch-1","transaction_id":"420000999"}`))
	}))
	defer srv.Close()

	client := &wechatpay.Client{
		AppKey:      appKey,
		OfferID:     "1450000000",
		Env:         wechatpay.EnvSandbox,
		AccessToken: func(context.Context) (string, error) { return "tok-123", nil },
		BaseURL:     srv.URL,
		HTTPClient:  srv.Client(),
		Now:         func() time.Time { return time.Unix(1764500000, 0).UTC() },
	}

	info, err := client.QueryOrder(context.Background(), wechatpay.QueryOrderRequest{
		OpenID:     "o-player",
		SessionKey: sessionKey,
		OutTradeNo: "order-20261128-0001",
	})
	if err != nil {
		t.Fatalf("QueryOrder: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/wxa/game/queryorderinfo" {
		t.Errorf("request = %s %s, want POST /wxa/game/queryorderinfo", gotMethod, gotPath)
	}
	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	if gotToken != "tok-123" || gotSigMethod != "hmac_sha256" {
		t.Errorf("query params token=%q sig_method=%q", gotToken, gotSigMethod)
	}
	if gotBody != wantQueryBody {
		t.Errorf("body = %s\nwant   %s", gotBody, wantQueryBody)
	}
	if gotPaySig != wantQueryPaySig {
		t.Errorf("pay_sig = %s, want %s", gotPaySig, wantQueryPaySig)
	}
	if gotSig != wantQuerySig {
		t.Errorf("signature = %s, want %s", gotSig, wantQuerySig)
	}
	wantInfo := wechatpay.OrderInfo{
		ProductID:     "gem_60",
		PayState:      wechatpay.PayStatePaid,
		DeliverState:  wechatpay.DeliverStateDelivered,
		PayFinishTime: 1764500012,
		OutTradeNo:    "order-20261128-0001",
		MchOrderNo:    "mch-1",
		TransactionID: "420000999",
	}
	if info != wantInfo {
		t.Fatalf("info = %+v, want %+v", info, wantInfo)
	}
	if !info.Paid() || !info.Delivered() {
		t.Fatalf("Paid=%v Delivered=%v, want true, true", info.Paid(), info.Delivered())
	}
}

func TestQueryOrderCustomZoneAndBizCurrencyAndUnpaidState(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok","product_id":"coin_100","pay_state":1,"deliver_state":1,"out_trade_no":"order-coin-1"}`))
	}))
	defer srv.Close()

	client := &wechatpay.Client{
		AppKey:      appKey,
		OfferID:     "1450000000",
		Env:         wechatpay.EnvProduction,
		AccessToken: func(context.Context) (string, error) { return "tok", nil },
		BaseURL:     srv.URL,
		HTTPClient:  srv.Client(),
		Now:         func() time.Time { return time.Unix(1764500005, 0).UTC() },
	}
	info, err := client.QueryOrder(context.Background(), wechatpay.QueryOrderRequest{
		OpenID:     "o-player",
		SessionKey: sessionKey,
		OutTradeNo: "order-coin-1",
		ZoneID:     "zone-2",
		BizID:      wechatpay.BizCurrency,
	})
	if err != nil {
		t.Fatalf("QueryOrder: %v", err)
	}
	if !strings.Contains(gotBody, `"zone_id":"zone-2"`) || !strings.Contains(gotBody, `"biz_id":1`) || !strings.Contains(gotBody, `"env":0`) {
		t.Fatalf("unexpected body %s", gotBody)
	}
	if info.Paid() || info.Delivered() {
		t.Fatalf("unpaid order reported Paid=%v Delivered=%v", info.Paid(), info.Delivered())
	}
}

func TestQueryOrderReturnsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"errcode":-15005,"errmsg":"invalid signature"}`))
	}))
	defer srv.Close()

	client := &wechatpay.Client{
		AppKey:      appKey,
		OfferID:     "1450000000",
		Env:         wechatpay.EnvSandbox,
		AccessToken: func(context.Context) (string, error) { return "tok", nil },
		BaseURL:     srv.URL,
		HTTPClient:  srv.Client(),
	}
	_, err := client.QueryOrder(context.Background(), wechatpay.QueryOrderRequest{
		OpenID:     "o-player",
		SessionKey: sessionKey,
		OutTradeNo: "order-1",
	})
	var apiErr *wechatpay.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != -15005 || apiErr.Message != "invalid signature" {
		t.Fatalf("err = %v, want *APIError{-15005, invalid signature}", err)
	}
}

func TestQueryOrderRefusesInvalidConfigAndRequest(t *testing.T) {
	validReq := wechatpay.QueryOrderRequest{
		OpenID:     "o-player",
		SessionKey: sessionKey,
		OutTradeNo: "order-1",
	}
	baseClient := wechatpay.Client{
		AppKey:      appKey,
		OfferID:     "1450000000",
		Env:         wechatpay.EnvSandbox,
		AccessToken: func(context.Context) (string, error) { return "tok", nil },
	}

	var nilClient *wechatpay.Client
	if _, err := nilClient.QueryOrder(context.Background(), validReq); !errors.Is(err, wechatpay.ErrInvalid) {
		t.Errorf("nil client err = %v, want ErrInvalid", err)
	}

	clientCases := map[string]func(*wechatpay.Client){
		"missing app key":  func(c *wechatpay.Client) { c.AppKey = "" },
		"missing offer id": func(c *wechatpay.Client) { c.OfferID = "" },
		"missing token fn": func(c *wechatpay.Client) { c.AccessToken = nil },
		"bad env":          func(c *wechatpay.Client) { c.Env = 2 },
		"empty token":      func(c *wechatpay.Client) { c.AccessToken = func(context.Context) (string, error) { return "  ", nil } },
		"bad base url":     func(c *wechatpay.Client) { c.BaseURL = "://bad" },
	}
	for name, mutate := range clientCases {
		c := baseClient
		mutate(&c)
		if _, err := c.QueryOrder(context.Background(), validReq); !errors.Is(err, wechatpay.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}

	reqCases := map[string]func(*wechatpay.QueryOrderRequest){
		"missing openid":      func(r *wechatpay.QueryOrderRequest) { r.OpenID = "" },
		"missing session key": func(r *wechatpay.QueryOrderRequest) { r.SessionKey = "" },
		"bad out trade no":    func(r *wechatpay.QueryOrderRequest) { r.OutTradeNo = "_bad" },
		"bad biz id":          func(r *wechatpay.QueryOrderRequest) { r.BizID = 9 },
	}
	for name, mutate := range reqCases {
		r := validReq
		mutate(&r)
		if _, err := baseClient.QueryOrder(context.Background(), r); !errors.Is(err, wechatpay.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestQueryOrderHandlesHTTPErrorsAndRedactsSecrets(t *testing.T) {
	t.Run("non-200 status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "upstream down", http.StatusBadGateway)
		}))
		defer srv.Close()
		c := &wechatpay.Client{
			AppKey:      appKey,
			OfferID:     "1450000000",
			Env:         wechatpay.EnvSandbox,
			AccessToken: func(context.Context) (string, error) { return "secret-token-xyz", nil },
			BaseURL:     srv.URL,
			HTTPClient:  srv.Client(),
		}
		_, err := c.QueryOrder(context.Background(), wechatpay.QueryOrderRequest{OpenID: "o1", SessionKey: sessionKey, OutTradeNo: "ord1"})
		if err == nil || !strings.Contains(err.Error(), "502") {
			t.Fatalf("err = %v, want HTTP 502", err)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("{not-json"))
		}))
		defer srv.Close()
		c := &wechatpay.Client{
			AppKey:      appKey,
			OfferID:     "1450000000",
			Env:         wechatpay.EnvSandbox,
			AccessToken: func(context.Context) (string, error) { return "tok", nil },
			BaseURL:     srv.URL,
			HTTPClient:  srv.Client(),
		}
		if _, err := c.QueryOrder(context.Background(), wechatpay.QueryOrderRequest{OpenID: "o1", SessionKey: sessionKey, OutTradeNo: "ord1"}); err == nil {
			t.Fatal("expected JSON decode error")
		}
	})

	t.Run("oversized body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", (1<<20)+16)))
		}))
		defer srv.Close()
		c := &wechatpay.Client{
			AppKey:      appKey,
			OfferID:     "1450000000",
			Env:         wechatpay.EnvSandbox,
			AccessToken: func(context.Context) (string, error) { return "tok", nil },
			BaseURL:     srv.URL,
			HTTPClient:  srv.Client(),
		}
		if _, err := c.QueryOrder(context.Background(), wechatpay.QueryOrderRequest{OpenID: "o1", SessionKey: sessionKey, OutTradeNo: "ord1"}); err == nil {
			t.Fatal("expected oversized response error")
		}
	})

	t.Run("token provider error", func(t *testing.T) {
		wantErr := errors.New("token fetch failed")
		c := &wechatpay.Client{
			AppKey:      appKey,
			OfferID:     "1450000000",
			Env:         wechatpay.EnvSandbox,
			AccessToken: func(context.Context) (string, error) { return "", wantErr },
		}
		if _, err := c.QueryOrder(context.Background(), wechatpay.QueryOrderRequest{OpenID: "o1", SessionKey: sessionKey, OutTradeNo: "ord1"}); !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
	})

	t.Run("transport error redacts access token and keys", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		url := srv.URL
		srv.Close()
		secretToken := "super-secret-access-token-999"
		secretAppKey := "super-secret-app-key-999"
		secretSession := "super-secret-session-key-999"
		c := &wechatpay.Client{
			AppKey:      secretAppKey,
			OfferID:     "1450000000",
			Env:         wechatpay.EnvSandbox,
			AccessToken: func(context.Context) (string, error) { return secretToken, nil },
			BaseURL:     url,
		}
		_, err := c.QueryOrder(context.Background(), wechatpay.QueryOrderRequest{OpenID: "o1", SessionKey: secretSession, OutTradeNo: "ord1"})
		if err == nil {
			t.Fatal("expected transport error against closed server")
		}
		for _, secret := range []string{secretToken, secretAppKey, secretSession} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error %q leaked secret %q", err.Error(), secret)
			}
		}
	})
}
