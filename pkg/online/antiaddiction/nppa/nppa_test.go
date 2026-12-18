package nppa_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction/nppa"
)

func testAESKeyHex() string {
	return hex.EncodeToString([]byte{
		0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef,
		0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10,
	})
}

func makeTestResidentID(area6, birth8, seq3 string) string {
	weights := [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	checks := [11]byte{'1', '0', 'X', '9', '8', '7', '6', '5', '4', '3', '2'}
	body := area6 + birth8 + seq3
	sum := 0
	for i := range 17 {
		sum += int(body[i]-'0') * weights[i]
	}
	return body + string(checks[sum%11])
}

type recordedRequestFixture struct {
	Method     string `json:"method"`
	Path       string `json:"path"`
	AppID      string `json:"appId"`
	BizID      string `json:"bizId"`
	Timestamps string `json:"timestamps"`
	Sign       string `json:"sign"`
	Body       string `json:"body"`
}

func TestCheckRecordedRequestFixture(t *testing.T) {
	keyHex := testAESKeyHex()
	fixedNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	fixedNonce := bytes.Repeat([]byte{0x42}, 12)
	idNum := makeTestResidentID("110105", "20080512", "001")

	var captured recordedRequestFixture
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		captured = recordedRequestFixture{
			Method:     r.Method,
			Path:       r.URL.Path,
			AppID:      r.Header.Get("appId"),
			BizID:      r.Header.Get("bizId"),
			Timestamps: r.Header.Get("timestamps"),
			Sign:       r.Header.Get("sign"),
			Body:       string(rawBody),
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"OK","data":{"result":{"status":0,"pi":"pi-test-001"}}}`))
	}))
	defer srv.Close()

	client, err := nppa.NewClient(nppa.Config{
		AppID:   "app-demo-01",
		BizID:   "1101999999",
		Key:     keyHex,
		BaseURL: srv.URL,
		Now:     func() time.Time { return fixedNow },
		Rand:    bytes.NewReader(fixedNonce),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	res, err := client.Check(context.Background(), "acct001", "张三", idNum)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if res.Status != nppa.StatusVerified || res.PI != "pi-test-001" {
		t.Fatalf("result = %+v, want verified pi-test-001", res)
	}

	// Verify server-side signature check and decryption.
	headers := map[string]string{
		"appId":      captured.AppID,
		"bizId":      captured.BizID,
		"timestamps": captured.Timestamps,
	}
	if !client.VerifySignature(headers, nil, captured.Body, captured.Sign) {
		t.Fatal("VerifySignature failed on captured request")
	}
	var env struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal([]byte(captured.Body), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	plain, err := client.DecryptData(env.Data)
	if err != nil {
		t.Fatalf("DecryptData: %v", err)
	}
	var payload map[string]string
	if err := json.Unmarshal(plain, &payload); err != nil {
		t.Fatalf("unmarshal plaintext: %v", err)
	}
	if payload["ai"] != "acct001" || payload["name"] != "张三" || payload["idNum"] != idNum {
		t.Fatalf("decrypted payload = %v", payload)
	}

	// Compare against the recorded fixture on disk (testdata/check_request_fixture.json).
	fixturePath := filepath.Join("testdata", "check_request_fixture.json")
	fixtureBytes, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var want recordedRequestFixture
	if err := json.Unmarshal(fixtureBytes, &want); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if captured != want {
		t.Fatalf("recorded request mismatch\ngot:  %+v\nwant: %+v", captured, want)
	}
}

func TestEncryptDecryptTamperAndConfigValidation(t *testing.T) {
	if _, err := nppa.NewClient(nppa.Config{AppID: "", BizID: "b", Key: testAESKeyHex()}); !errors.Is(err, nppa.ErrInvalidConfig) {
		t.Fatalf("missing AppID err = %v", err)
	}
	if _, err := nppa.NewClient(nppa.Config{AppID: "a", BizID: "b", Key: "short"}); !errors.Is(err, nppa.ErrInvalidConfig) {
		t.Fatalf("short key err = %v", err)
	}
	if _, err := nppa.NewClient(nppa.Config{AppID: "a", BizID: "b", Key: strings.Repeat("z", 32)}); !errors.Is(err, nppa.ErrInvalidConfig) {
		t.Fatalf("non-hex key err = %v", err)
	}
	if _, err := nppa.NewClient(nppa.Config{AppID: "a\r\nX-Inject: 1", BizID: "b", Key: testAESKeyHex()}); !errors.Is(err, nppa.ErrInvalidConfig) {
		t.Fatalf("CRLF AppID err = %v", err)
	}
	if _, err := nppa.NewClient(nppa.Config{AppID: "a", BizID: "b\n", Key: testAESKeyHex()}); !errors.Is(err, nppa.ErrInvalidConfig) {
		t.Fatalf("LF BizID err = %v", err)
	}
	if _, err := nppa.NewClient(nppa.Config{AppID: "a", BizID: "b", Key: testAESKeyHex(), BaseURL: "file:///etc/passwd"}); !errors.Is(err, nppa.ErrInvalidConfig) {
		t.Fatalf("file:// BaseURL err = %v", err)
	}
	if _, err := nppa.NewClient(nppa.Config{AppID: "a", BizID: "b", Key: testAESKeyHex(), BaseURL: "/relative"}); !errors.Is(err, nppa.ErrInvalidConfig) {
		t.Fatalf("relative BaseURL err = %v", err)
	}

	c, err := nppa.NewClient(nppa.Config{AppID: "a", BizID: "b", Key: testAESKeyHex()})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "!!!not-base64!!!", "AAAA"} {
		if _, err := c.DecryptData(bad); !errors.Is(err, nppa.ErrInvalidCiphertext) {
			t.Fatalf("DecryptData(%q) err = %v, want ErrInvalidCiphertext", bad, err)
		}
	}
	enc, err := c.EncryptData([]byte(`{"hello":"world"}`))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := c.DecryptData(enc)
	if err != nil || string(plain) != `{"hello":"world"}` {
		t.Fatalf("DecryptData = (%q, %v)", plain, err)
	}
	// Flip a byte in the base64 ciphertext to verify GCM tag rejection.
	tampered := []byte(enc)
	tampered[len(tampered)-2] ^= 0x01
	if _, err := c.DecryptData(string(tampered)); !errors.Is(err, nppa.ErrInvalidCiphertext) {
		t.Fatalf("tampered DecryptData err = %v, want ErrInvalidCiphertext", err)
	}
}

func TestCheckValidationErrorsAndQuery(t *testing.T) {
	keyHex := testAESKeyHex()
	fixedNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	var verifierClient *nppa.Client
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		headers := map[string]string{
			"appId":      r.Header.Get("appId"),
			"bizId":      r.Header.Get("bizId"),
			"timestamps": r.Header.Get("timestamps"),
		}
		if !verifierClient.VerifySignature(headers, r.URL.Query(), string(rawBody), r.Header.Get("sign")) {
			http.Error(w, "bad sign", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/authentication/query":
			if r.URL.Query().Get("ai") == "pending-acct" {
				_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"OK","data":{"result":{"status":1,"pi":""}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"OK","data":{"result":{"status":0,"pi":"pi-queried"}}}`))
		case "/authentication/check":
			_, _ = w.Write([]byte(`{"errcode":1005,"errmsg":"SYS_REQ_EXPIRED"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var err error
	verifierClient, err = nppa.NewClient(nppa.Config{
		AppID:   "app1",
		BizID:   "biz1",
		Key:     keyHex,
		BaseURL: srv.URL,
		Now:     func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatal(err)
	}

	// Bad ID rejected locally without hitting the server, and error never leaks raw ID.
	if _, err := verifierClient.Check(context.Background(), "acct1", "李四", "110105199001010019"); !errors.Is(err, antiaddiction.ErrInvalidResidentID) {
		t.Fatalf("bad ID err = %v", err)
	}

	// NPPA API errorcode surfaces as *APIError without leaking PII.
	validID := makeTestResidentID("110105", "19950601", "001")
	_, err = verifierClient.Check(context.Background(), "acct1", "李四", validID)
	var apiErr *nppa.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 1005 {
		t.Fatalf("err = %v, want *APIError(1005)", err)
	}
	if strings.Contains(err.Error(), validID) || strings.Contains(err.Error(), "李四") {
		t.Fatalf("error leaked PII: %q", err.Error())
	}

	// Query endpoint verifies query parameter signature ("ai").
	res, err := verifierClient.Query(context.Background(), "pending-acct")
	if err != nil || res.Status != nppa.StatusPending {
		t.Fatalf("Query(pending) = (%+v, %v)", res, err)
	}
	res, err = verifierClient.Query(context.Background(), "done-acct")
	if err != nil || res.Status != nppa.StatusVerified || res.PI != "pi-queried" {
		t.Fatalf("Query(done) = (%+v, %v)", res, err)
	}
}

func TestReportBehaviorBatchingAndConcurrentBatchReporter(t *testing.T) {
	keyHex := testAESKeyHex()
	fixedNow := time.Date(2026, 12, 1, 20, 0, 0, 0, antiaddiction.BeijingLocation())

	var mu sync.Mutex
	var batchSizes []int
	var failNext atomic.Bool
	var client *nppa.Client

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/behavior/collection/loginout" {
			http.NotFound(w, r)
			return
		}
		if failNext.Swap(false) {
			http.Error(w, "upstream error", http.StatusBadGateway)
			return
		}
		rawBody, _ := io.ReadAll(r.Body)
		headers := map[string]string{
			"appId":      r.Header.Get("appId"),
			"bizId":      r.Header.Get("bizId"),
			"timestamps": r.Header.Get("timestamps"),
		}
		if !client.VerifySignature(headers, nil, string(rawBody), r.Header.Get("sign")) {
			http.Error(w, "bad sign", http.StatusUnauthorized)
			return
		}
		var env struct {
			Data string `json:"data"`
		}
		if err := json.Unmarshal(rawBody, &env); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		plain, err := client.DecryptData(env.Data)
		if err != nil {
			http.Error(w, "bad cipher", http.StatusBadRequest)
			return
		}
		var payload struct {
			Collections []struct {
				No int    `json:"no"`
				SI string `json:"si"`
				BT int    `json:"bt"`
				CT int    `json:"ct"`
				PI string `json:"pi"`
			} `json:"collections"`
		}
		if err := json.Unmarshal(plain, &payload); err != nil {
			http.Error(w, "bad payload", http.StatusBadRequest)
			return
		}
		mu.Lock()
		batchSizes = append(batchSizes, len(payload.Collections))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"OK","data":{"results":[]}}`))
	}))
	defer srv.Close()

	var err error
	client, err = nppa.NewClient(nppa.Config{
		AppID:   "app1",
		BizID:   "biz1",
		Key:     keyHex,
		BaseURL: srv.URL,
		Now:     func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatal(err)
	}

	// 130 records split automatically into 128 + 2.
	records := make([]nppa.BehaviorRecord, 130)
	for i := range records {
		records[i] = nppa.BehaviorRecord{
			SessionID:    "sess001",
			BehaviorType: nppa.BehaviorLogin,
			OccurredAt:   fixedNow,
			UserType:     nppa.UserTypeVerified,
			PI:           "pi-user-1",
		}
	}
	itemErrs, err := client.ReportBehavior(context.Background(), records)
	if err != nil || len(itemErrs) != 0 {
		t.Fatalf("ReportBehavior(130) = (%v, %v)", itemErrs, err)
	}
	mu.Lock()
	gotSizes := append([]int(nil), batchSizes...)
	batchSizes = nil
	mu.Unlock()
	if len(gotSizes) != 2 || gotSizes[0] != 128 || gotSizes[1] != 2 {
		t.Fatalf("batchSizes = %v, want [128 2]", gotSizes)
	}

	// BatchReporter concurrent Enqueue + transient failure requeue + retry flush.
	br := nppa.NewBatchReporter(client, 10)
	var wg sync.WaitGroup
	for range 25 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			br.Enqueue(nppa.BehaviorRecord{
				SessionID:    "sess-conc",
				BehaviorType: nppa.BehaviorLogout,
				OccurredAt:   fixedNow,
				UserType:     nppa.UserTypeGuest,
				DeviceID:     "dev-1",
			})
		}()
	}
	wg.Wait()
	if br.Pending() != 25 {
		t.Fatalf("Pending = %d, want 25", br.Pending())
	}

	failNext.Store(true)
	if err := br.Flush(context.Background()); err == nil {
		t.Fatal("expected Flush error on simulated 502")
	}
	if br.Pending() != 25 {
		t.Fatalf("Pending after failed flush = %d, want 25 (requeued)", br.Pending())
	}
	if err := br.Flush(context.Background()); err != nil {
		t.Fatalf("retry Flush: %v", err)
	}
	if br.Pending() != 0 {
		t.Fatalf("Pending after successful flush = %d, want 0", br.Pending())
	}
}

func TestAuthResponseRejectsMissingStatusEmptyPIAndUnknownStatus(t *testing.T) {
	keyHex := testAESKeyHex()
	fixedNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	bodies := []struct {
		name string
		body string
	}{
		{"empty_object", `{}`},
		{"missing_status", `{"errcode":0,"errmsg":"OK","data":{"result":{"pi":"pi-1"}}}`},
		{"verified_missing_pi", `{"errcode":0,"errmsg":"OK","data":{"result":{"status":0,"pi":""}}}`},
		{"unknown_status", `{"errcode":0,"errmsg":"OK","data":{"result":{"status":9,"pi":"pi-1"}}}`},
	}

	for _, tc := range bodies {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c, err := nppa.NewClient(nppa.Config{
				AppID:   "app1",
				BizID:   "biz1",
				Key:     keyHex,
				BaseURL: srv.URL,
				Now:     func() time.Time { return fixedNow },
			})
			if err != nil {
				t.Fatal(err)
			}
			validID := makeTestResidentID("110105", "19950601", "001")
			if res, err := c.Check(context.Background(), "acct1", "李四", validID); err == nil {
				t.Fatalf("Check(%s) unexpectedly succeeded with %+v", tc.name, res)
			}
			if res, err := c.Query(context.Background(), "acct1"); err == nil {
				t.Fatalf("Query(%s) unexpectedly succeeded with %+v", tc.name, res)
			}
		})
	}
}
