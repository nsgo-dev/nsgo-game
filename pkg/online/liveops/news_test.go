package liveops_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
)

func TestNewsClientETagCacheAndReadState(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	econ, err := economy.New(economy.DefaultConfig(), economy.Options{
		Store: economy.NewMemoryStore(),
		Now:   func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	newsCfg, err := inbox.ParseNews([]byte(`version: 1
posts:
  - id: patch-1-2
    titleKey: news.patch12.title
    bodyKey: news.patch12.body
    title:
      en: Patch 1.2
      zh-Hans: 1.2 更新
    body:
      en: New arena.
      zh-Hans: 全新竞技场。
    audience:
      platforms:
        - ios
      minAppVersion: 1.2.0
      locales:
        - en
        - zh-Hans
  - id: general
    title:
      en: Welcome
    body:
      en: Hello players.
`))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := inbox.New(inbox.Options{
		Economy: econ,
		News:    newsCfg,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	var status304 atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		svc.Handler().ServeHTTP(rec, r)
		if rec.Code == http.StatusNotModified {
			status304.Add(1)
		}
		for k, vals := range rec.Header() {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	client, err := liveops.NewNews(liveops.NewsOptions{
		URL:        srv.URL,
		CacheDir:   cacheDir,
		Platform:   "ios",
		AppVersion: "1.2.0",
		Locale:     "zh-Hans-CN",
	})
	if err != nil {
		t.Fatalf("NewNews: %v", err)
	}

	posts, err := client.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch 1: %v", err)
	}
	if len(posts) != 2 || posts[0].ID != "patch-1-2" || posts[1].ID != "general" {
		t.Fatalf("posts = %+v, want [patch-1-2, general]", posts)
	}
	if got := posts[0].ResolveTitle("zh-Hans-CN", nil); got != "1.2 更新" {
		t.Fatalf("ResolveTitle(zh-Hans-CN) = %q, want 1.2 更新", got)
	}
	if got := posts[0].ResolveTitle("en", func(k string) string { return "L10N:" + k }); got != "L10N:news.patch12.title" {
		t.Fatalf("ResolveTitle(localize) = %q", got)
	}
	if client.ETag() == "" || client.UnreadCount() != 2 {
		t.Fatalf("etag=%q unread=%d", client.ETag(), client.UnreadCount())
	}

	// Mark one post read and persist.
	if err := client.MarkRead("patch-1-2"); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if !client.IsRead("patch-1-2") || client.UnreadCount() != 1 || len(client.Unread()) != 1 {
		t.Fatalf("read tracking failed: isRead=%v unread=%d", client.IsRead("patch-1-2"), client.UnreadCount())
	}

	// Second Fetch sends If-None-Match and receives 304 without dropping cache or read state.
	posts2, err := client.Fetch(context.Background())
	if err != nil || len(posts2) != 2 {
		t.Fatalf("Fetch 2 = %+v, %v", posts2, err)
	}
	if status304.Load() != 1 {
		t.Fatalf("304 count = %d, want 1", status304.Load())
	}

	// Re-open News from the same cache directory on cold restart: cached posts, ETag and read state survive!
	reloaded, err := liveops.NewNews(liveops.NewsOptions{
		URL:        srv.URL,
		CachePath:  filepath.Join(cacheDir, liveops.DefaultNewsCacheFile),
		Platform:   "ios",
		AppVersion: "1.2.0",
		Locale:     "zh-Hans-CN",
	})
	if err != nil {
		t.Fatalf("reloaded NewNews: %v", err)
	}
	if len(reloaded.Posts()) != 2 || !reloaded.IsRead("patch-1-2") || reloaded.UnreadCount() != 1 || reloaded.ETag() == "" {
		t.Fatalf("reloaded state mismatch: posts=%d isRead=%v unread=%d etag=%q", len(reloaded.Posts()), reloaded.IsRead("patch-1-2"), reloaded.UnreadCount(), reloaded.ETag())
	}
	if _, err := reloaded.Fetch(context.Background()); err != nil {
		t.Fatalf("reloaded Fetch: %v", err)
	}
	if status304.Load() != 2 {
		t.Fatalf("304 count after reload = %d, want 2", status304.Load())
	}
}

func TestInboxClientEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	key, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	signer.Now = func() time.Time { return now }
	verifier, err := authtoken.NewVerifierFor(signer.KeySet(), economy.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	verifier.Now = func() time.Time { return now }

	econ, err := economy.New(economy.DefaultConfig(), economy.Options{
		Store:  economy.NewMemoryStore(),
		Tokens: verifier,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	codesCfg, err := inbox.ParseCodes([]byte(`version: 1
campaigns:
  - id: welcome
    kind: shared
    code: HI2026
    currencies:
      - id: coins
        amount: 100
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T00:00:00Z
    perAccountLimit: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := inbox.New(inbox.Options{
		Economy: econ,
		Codes:   codesCfg,
		Tokens:  verifier,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendMessage(context.Background(), inbox.SendMessageRequest{
		ID:         "m1",
		Account:    "p1",
		Title:      "Gift",
		Body:       "Enjoy coins",
		Attachment: &inbox.Attachment{Currencies: []economy.Amount{{ID: "coins", Amount: 50}}},
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(svc.Handler())
	defer srv.Close()

	tok, _, _ := signer.IssueFor("p1", economy.DefaultAudience)
	client, err := liveops.NewInboxClient(liveops.InboxClientOptions{
		URL:   srv.URL,
		Token: func(context.Context) (string, error) { return tok, nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	msgs, err := client.List(context.Background())
	if err != nil || len(msgs) != 1 || msgs[0].ID != "m1" {
		t.Fatalf("List = %+v, %v", msgs, err)
	}
	if _, err := client.MarkRead(context.Background(), "m1"); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	claim, err := client.Claim(context.Background(), "m1")
	if err != nil || claim.Already || claim.Entry == nil {
		t.Fatalf("Claim = %+v, %v", claim, err)
	}
	redeem, err := client.Redeem(context.Background(), "HI2026")
	if err != nil || redeem.CampaignID != "welcome" {
		t.Fatalf("Redeem = %+v, %v", redeem, err)
	}
	if _, err := client.Redeem(context.Background(), "HI2026"); !errors.Is(err, liveops.ErrCodeLimit) {
		t.Fatalf("second Redeem = %v, want ErrCodeLimit", err)
	}
	if bal, _ := econ.Balance(context.Background(), "p1", "coins"); bal != 150 {
		t.Fatalf("coins = %d, want 150", bal)
	}
}

func TestNewsClearsETagWhen200OmitsHeader(t *testing.T) {
	var sendETag atomic.Bool
	sendETag.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sendETag.Load() {
			w.Header().Set("ETag", `"v1"`)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"posts":[{"id":"p1","title":{"en":"Hello"},"body":{"en":"World"}}]}`))
	}))
	defer srv.Close()

	n, err := liveops.NewNews(liveops.NewsOptions{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n.ETag() != `"v1"` {
		t.Fatalf("ETag = %q, want %q", n.ETag(), `"v1"`)
	}
	sendETag.Store(false)
	if _, err := n.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n.ETag() != "" {
		t.Fatalf("ETag after 200 without ETag = %q, want empty", n.ETag())
	}
}
