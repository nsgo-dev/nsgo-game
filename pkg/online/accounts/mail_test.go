package accounts_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
)

type sentMail struct {
	to       string
	template string
	data     map[string]string
}

type fakeMailer struct {
	mu    sync.Mutex
	sent  []sentMail
	delay time.Duration
	err   error
}

func (m *fakeMailer) Send(ctx context.Context, to, template string, data map[string]string) error {
	if m.delay > 0 {
		t := time.NewTimer(m.delay)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, sentMail{to: to, template: template, data: maps.Clone(data)})
	return nil
}

func (m *fakeMailer) last() (sentMail, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		return sentMail{}, false
	}
	return m.sent[len(m.sent)-1], true
}

func (m *fakeMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func TestEmailVerificationAndRequireVerifiedEmail(t *testing.T) {
	ctx := context.Background()
	mailer := &fakeMailer{}
	f := newFixture(t, func(c *accounts.Config, o *accounts.Options) {
		c.RequireVerifiedEmail = true
		c.Mail = &accounts.MailConfig{CodeTTL: accounts.Duration(10 * time.Minute), RateLimit: 5, RateWindow: accounts.Duration(15 * time.Minute)}
		o.Mailer = mailer
	})

	reg, err := f.svc.Register(ctx, "ada@example.com", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.svc.Profile(ctx, reg.AccountID)
	if err != nil || p.EmailVerified {
		t.Fatalf("initial Profile = %+v, %v; want EmailVerified=false", p, err)
	}

	// Wrong password still answers ErrInvalidCredentials (never revealing unverified status without password).
	if _, err := f.svc.SignInEmail(ctx, "ada@example.com", "wrong password!!"); !errors.Is(err, accounts.ErrInvalidCredentials) {
		t.Fatalf("SignInEmail(wrong password, unverified) = %v, want ErrInvalidCredentials", err)
	}
	// Right password on unverified account is refused with ErrEmailUnverified.
	if _, err := f.svc.SignInEmail(ctx, "ada@example.com", "correct horse battery"); !errors.Is(err, accounts.ErrEmailUnverified) {
		t.Fatalf("SignInEmail(unverified) = %v, want ErrEmailUnverified", err)
	}

	// Request verification with a locale.
	if err := f.svc.RequestEmailVerification(accounts.WithMailLocale(ctx, "zh-CN"), reg.AccountID); err != nil {
		t.Fatalf("RequestEmailVerification = %v", err)
	}
	msg, ok := mailer.last()
	if !ok || msg.to != "ada@example.com" || msg.template != accounts.MailVerifyEmail || msg.data["locale"] != "zh-CN" || msg.data["ttl"] != "10m" {
		t.Fatalf("sent verification mail = %+v, %v", msg, ok)
	}
	code := msg.data["code"]
	codeID, codeSecret, ok := strings.Cut(code, ".")
	if !ok || codeID == "" || codeSecret == "" {
		t.Fatalf("malformed verification code %q", code)
	}
	// The store keeps only the hash, never the secret.
	stored, err := f.store.Code(ctx, codeID)
	if err != nil {
		t.Fatalf("store.Code = %v", err)
	}
	if strings.Contains(stored.SecretHash, codeSecret) || stored.SecretHash == codeSecret {
		t.Fatal("store holds the verification secret in plaintext")
	}

	// Expired code is refused.
	f.clock.Advance(10 * time.Minute)
	if err := f.svc.VerifyEmail(ctx, code); !errors.Is(err, accounts.ErrInvalidCode) {
		t.Fatalf("VerifyEmail(expired) = %v, want ErrInvalidCode", err)
	}

	// Request a fresh code, verify it once, then replay fails.
	if err := f.svc.RequestEmailVerification(ctx, reg.AccountID); err != nil {
		t.Fatalf("RequestEmailVerification(fresh) = %v", err)
	}
	freshMsg, _ := mailer.last()
	freshCode := freshMsg.data["code"]
	if err := f.svc.VerifyEmail(ctx, freshCode); err != nil {
		t.Fatalf("VerifyEmail = %v", err)
	}
	if err := f.svc.VerifyEmail(ctx, freshCode); !errors.Is(err, accounts.ErrInvalidCode) {
		t.Fatalf("VerifyEmail(replay) = %v, want ErrInvalidCode", err)
	}
	p, err = f.svc.Profile(ctx, reg.AccountID)
	if err != nil || !p.EmailVerified {
		t.Fatalf("Profile after verify = %+v, %v; want EmailVerified=true", p, err)
	}

	// Sign-in now succeeds.
	if _, err := f.svc.SignInEmail(ctx, "ada@example.com", "correct horse battery"); err != nil {
		t.Fatalf("SignInEmail(verified) = %v", err)
	}

	// Requesting verification again on an already-verified account is a no-op and sends no mail.
	before := mailer.count()
	if err := f.svc.RequestEmailVerification(ctx, reg.AccountID); err != nil {
		t.Fatalf("RequestEmailVerification(already verified) = %v", err)
	}
	if mailer.count() != before {
		t.Fatalf("already-verified request sent mail (%d -> %d)", before, mailer.count())
	}

	// Codes never appear in logs or exports.
	exp, err := f.svc.DataExport(ctx, reg.AccountID)
	if err != nil || !exp.Account.EmailVerified {
		t.Fatalf("DataExport = %+v, %v", exp, err)
	}
	for _, secret := range []string{code, codeSecret, freshCode, strings.SplitN(freshCode, ".", 2)[1]} {
		if strings.Contains(f.logs.String(), secret) {
			t.Fatalf("verification code leaked into logs: %q", secret)
		}
	}
}

func TestPasswordResetExpiresWorksOnceAndRevokesAllSessions(t *testing.T) {
	ctx := context.Background()
	mailer := &fakeMailer{}
	f := newFixture(t, func(c *accounts.Config, o *accounts.Options) {
		c.Mail = &accounts.MailConfig{CodeTTL: accounts.Duration(5 * time.Minute), RateLimit: 5, RateWindow: accounts.Duration(15 * time.Minute)}
		o.Mailer = mailer
	})

	phone, err := f.svc.Register(ctx, "ada@example.com", "old password 123")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.LinkIdentity(ctx, phone.AccountID, "gamecenter", "gc-signature-device-1"); err != nil {
		t.Fatal(err)
	}
	laptop, err := f.svc.SignInEmail(ctx, "ada@example.com", "old password 123")
	if err != nil {
		t.Fatal(err)
	}
	console, err := f.svc.SignInIdentity(ctx, "gamecenter", "gc-signature-device-2")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := f.svc.Register(ctx, "bob@example.com", "bob password 123")
	if err != nil {
		t.Fatal(err)
	}

	// Request verification code too so we can check cross-purpose isolation.
	if err := f.svc.RequestEmailVerification(ctx, phone.AccountID); err != nil {
		t.Fatal(err)
	}
	verifyMsg, _ := mailer.last()
	verifyCode := verifyMsg.data["code"]

	if err := f.svc.RequestPasswordReset(ctx, "ADA@example.com"); err != nil {
		t.Fatalf("RequestPasswordReset = %v", err)
	}
	resetMsg, _ := mailer.last()
	if resetMsg.to != "ada@example.com" || resetMsg.template != accounts.MailPasswordReset {
		t.Fatalf("reset mail = %+v", resetMsg)
	}
	resetCode := resetMsg.data["code"]
	resetID, resetSecret, _ := strings.Cut(resetCode, ".")

	// Store keeps only a hash of the reset secret.
	stored, err := f.store.Code(ctx, resetID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored.SecretHash, resetSecret) || stored.SecretHash == resetSecret {
		t.Fatal("store holds the reset secret in plaintext")
	}

	// Cross-purpose refusal: verify code cannot reset password, reset code cannot verify email.
	if err := f.svc.ResetPassword(ctx, verifyCode, "brand new password"); !errors.Is(err, accounts.ErrInvalidCode) {
		t.Fatalf("ResetPassword(verify code) = %v, want ErrInvalidCode", err)
	}
	if err := f.svc.VerifyEmail(ctx, resetCode); !errors.Is(err, accounts.ErrInvalidCode) {
		t.Fatalf("VerifyEmail(reset code) = %v, want ErrInvalidCode", err)
	}

	// Weak password is refused without consuming the code.
	if err := f.svc.ResetPassword(ctx, resetCode, "short"); !errors.Is(err, accounts.ErrWeakPassword) {
		t.Fatalf("ResetPassword(weak) = %v, want ErrWeakPassword", err)
	}

	// Expiry check: advance past TTL and verify refusal.
	f.clock.Advance(5 * time.Minute)
	if err := f.svc.ResetPassword(ctx, resetCode, "brand new password"); !errors.Is(err, accounts.ErrInvalidCode) {
		t.Fatalf("ResetPassword(expired) = %v, want ErrInvalidCode", err)
	}

	// Issue a fresh reset code and consume it.
	if err := f.svc.RequestPasswordReset(ctx, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	freshResetMsg, _ := mailer.last()
	freshResetCode := freshResetMsg.data["code"]
	if err := f.svc.ResetPassword(ctx, freshResetCode, "brand new password"); err != nil {
		t.Fatalf("ResetPassword = %v", err)
	}
	// Single-use: cannot be replayed.
	if err := f.svc.ResetPassword(ctx, freshResetCode, "third password 123"); !errors.Is(err, accounts.ErrInvalidCode) {
		t.Fatalf("ResetPassword(replay) = %v, want ErrInvalidCode", err)
	}

	// Every session of Ada's account is revoked, while Bob's stays valid.
	for name, sess := range map[string]accounts.Secret{"phone": phone.Session, "laptop": laptop.Session, "console": console.Session} {
		if _, err := f.svc.Refresh(ctx, sess); !errors.Is(err, accounts.ErrInvalidCredentials) {
			t.Errorf("Refresh(%s) after reset = %v, want ErrInvalidCredentials", name, err)
		}
	}
	if _, err := f.svc.Refresh(ctx, bob.Session); err != nil {
		t.Fatalf("Refresh(bob) after ada's reset = %v, want nil", err)
	}

	// Old password fails, new password works.
	if _, err := f.svc.SignInEmail(ctx, "ada@example.com", "old password 123"); !errors.Is(err, accounts.ErrInvalidCredentials) {
		t.Fatalf("SignInEmail(old password) = %v, want ErrInvalidCredentials", err)
	}
	if _, err := f.svc.SignInEmail(ctx, "ada@example.com", "brand new password"); err != nil {
		t.Fatalf("SignInEmail(new password) = %v", err)
	}

	// Reset codes and passwords never appear in logs.
	for _, secret := range []string{resetCode, resetSecret, freshResetCode, strings.SplitN(freshResetCode, ".", 2)[1], "brand new password"} {
		if strings.Contains(f.logs.String(), secret) {
			t.Fatalf("reset secret leaked into logs: %q", secret)
		}
	}
}

func TestRequestPasswordResetUnknownTakesAsLongAsKnown(t *testing.T) {
	ctx := context.Background()
	const sendDelay = 25 * time.Millisecond
	mailer := &fakeMailer{delay: sendDelay}
	f := newFixture(t, func(c *accounts.Config, o *accounts.Options) {
		c.Mail = &accounts.MailConfig{RateLimit: 20, RateWindow: accounts.Duration(15 * time.Minute)}
		o.Mailer = mailer
	})

	if _, err := f.svc.Register(ctx, "ada@example.com", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	// One warm-up call initializes the service's measured mailer latency.
	if err := f.svc.RequestPasswordReset(ctx, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	const samples = 4
	var knownTotal, unknownTotal time.Duration
	for range samples {
		start := time.Now()
		if err := f.svc.RequestPasswordReset(ctx, "ada@example.com"); err != nil {
			t.Fatal(err)
		}
		knownTotal += time.Since(start)

		start = time.Now()
		if err := f.svc.RequestPasswordReset(ctx, "nobody@example.com"); err != nil {
			t.Fatal(err)
		}
		unknownTotal += time.Since(start)
	}
	// Unknown address sent no mail, yet took comparable time to known address.
	if mailer.count() != 1+samples {
		t.Fatalf("mailer sent %d messages, want %d (none for unknown addresses)", mailer.count(), 1+samples)
	}
	knownAvg := knownTotal / samples
	unknownAvg := unknownTotal / samples
	if unknownAvg < sendDelay/2 || unknownAvg < knownAvg/2 {
		t.Fatalf("unknown address answered too quickly: unknown=%v, known=%v (mailer delay=%v)", unknownAvg, knownAvg, sendDelay)
	}
}

func TestMailRateLimitingAndSuspensionAndNoMailer(t *testing.T) {
	ctx := context.Background()

	// Without a Mailer, both request methods return ErrMailDisabled.
	noMail := newFixture(t, nil)
	regNoMail, err := noMail.svc.Register(ctx, "ada@example.com", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if err := noMail.svc.RequestEmailVerification(ctx, regNoMail.AccountID); !errors.Is(err, accounts.ErrMailDisabled) {
		t.Fatalf("RequestEmailVerification(no mailer) = %v, want ErrMailDisabled", err)
	}
	if err := noMail.svc.RequestPasswordReset(ctx, "ada@example.com"); !errors.Is(err, accounts.ErrMailDisabled) {
		t.Fatalf("RequestPasswordReset(no mailer) = %v, want ErrMailDisabled", err)
	}
	if err := noMail.svc.RequestPasswordReset(ctx, "unknown@example.com"); !errors.Is(err, accounts.ErrMailDisabled) {
		t.Fatalf("RequestPasswordReset(no mailer, unknown) = %v, want ErrMailDisabled", err)
	}

	// Per-address rate limiting applies identically to known and unknown addresses and recovers after RateWindow.
	mailer := &fakeMailer{}
	f := newFixture(t, func(c *accounts.Config, o *accounts.Options) {
		c.Mail = &accounts.MailConfig{RateLimit: 2, RateWindow: accounts.Duration(10 * time.Minute)}
		o.Mailer = mailer
	})
	reg, err := f.svc.Register(ctx, "ada@example.com", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"ada@example.com", "unknown@example.com"} {
		for i := range 2 {
			if err := f.svc.RequestPasswordReset(ctx, addr); err != nil {
				t.Fatalf("RequestPasswordReset(%s) #%d = %v", addr, i, err)
			}
		}
		if err := f.svc.RequestPasswordReset(ctx, addr); !errors.Is(err, accounts.ErrRateLimited) {
			t.Fatalf("RequestPasswordReset(%s) #3 = %v, want ErrRateLimited", addr, err)
		}
	}
	// Advance past window -> allowed again.
	f.clock.Advance(10*time.Minute + time.Second)
	if err := f.svc.RequestPasswordReset(ctx, "ada@example.com"); err != nil {
		t.Fatalf("RequestPasswordReset after window = %v", err)
	}
	resetMsg, _ := mailer.last()
	resetCode := resetMsg.data["code"]

	// Email verification has its own per-address bucket.
	for i := range 2 {
		if err := f.svc.RequestEmailVerification(ctx, reg.AccountID); err != nil {
			t.Fatalf("RequestEmailVerification #%d = %v", i, err)
		}
	}
	if err := f.svc.RequestEmailVerification(ctx, reg.AccountID); !errors.Is(err, accounts.ErrRateLimited) {
		t.Fatalf("RequestEmailVerification #3 = %v, want ErrRateLimited", err)
	}
	verifyMsg, _ := mailer.last()
	verifyCode := verifyMsg.data["code"]

	// Suspended account: RequestEmailVerification returns ErrSuspended; RequestPasswordReset stays silent (nil, no mail); VerifyEmail and ResetPassword refuse with ErrSuspended without consuming codes.
	if _, err := f.svc.Suspend(ctx, reg.AccountID, time.Time{}, "ban", "op:ada"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RequestEmailVerification(ctx, reg.AccountID); !errors.Is(err, accounts.ErrSuspended) {
		t.Fatalf("RequestEmailVerification(suspended) = %v, want ErrSuspended", err)
	}
	beforeCount := mailer.count()
	if err := f.svc.RequestPasswordReset(ctx, "ada@example.com"); err != nil {
		t.Fatalf("RequestPasswordReset(suspended) = %v, want nil", err)
	}
	if mailer.count() != beforeCount {
		t.Fatal("RequestPasswordReset sent mail for a suspended account")
	}
	if err := f.svc.VerifyEmail(ctx, verifyCode); !errors.Is(err, accounts.ErrSuspended) {
		t.Fatalf("VerifyEmail(suspended) = %v, want ErrSuspended", err)
	}
	if err := f.svc.ResetPassword(ctx, resetCode, "after lift password"); !errors.Is(err, accounts.ErrSuspended) {
		t.Fatalf("ResetPassword(suspended) = %v, want ErrSuspended", err)
	}
	// Lifting suspension lets the unconsumed codes succeed.
	if err := f.svc.Unsuspend(ctx, reg.AccountID, "op:ada"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.VerifyEmail(ctx, verifyCode); err != nil {
		t.Fatalf("VerifyEmail after unsuspend = %v", err)
	}
	if err := f.svc.ResetPassword(ctx, resetCode, "after lift password"); err != nil {
		t.Fatalf("ResetPassword after unsuspend = %v", err)
	}

	// Mailer failure cleans up code; RequestEmailVerification reports it, RequestPasswordReset swallows it to avoid enumeration.
	failMailer := &fakeMailer{err: errors.New("smtp 550 user unknown")}
	g := newFixture(t, func(c *accounts.Config, o *accounts.Options) {
		o.Mailer = failMailer
	})
	greg, err := g.svc.Register(ctx, "fail@example.com", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.svc.RequestEmailVerification(ctx, greg.AccountID); err == nil {
		t.Fatal("RequestEmailVerification with failing mailer succeeded")
	}
	if err := g.svc.RequestPasswordReset(ctx, "fail@example.com"); err != nil {
		t.Fatalf("RequestPasswordReset with failing mailer = %v, want nil (no enumeration)", err)
	}
}

func TestHTTPEmailVerificationAndPasswordReset(t *testing.T) {
	mailer := &fakeMailer{}
	f := newFixture(t, func(c *accounts.Config, o *accounts.Options) {
		c.RequireVerifiedEmail = true
		c.Mail = &accounts.MailConfig{CodeTTL: accounts.Duration(10 * time.Minute), RateLimit: 2, RateWindow: accounts.Duration(15 * time.Minute)}
		o.Mailer = mailer
	})
	h := f.svc.Handler()

	var reg httpCreds
	if code, _ := call(t, h, "POST", "/v1/register", "", `{"email":"ada@example.com","password":"old password 123"}`, &reg); code != http.StatusCreated {
		t.Fatalf("register = %d", code)
	}
	self := accountsToken(t, h, reg.Session)

	// Unverified sign-in gets 403 email_unverified.
	var errResp struct{ Error string }
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"old password 123"}`, &errResp); code != http.StatusForbidden || errResp.Error != "email_unverified" {
		t.Fatalf("unverified signin = %d %+v", code, errResp)
	}

	// GET /v1/me reports emailVerified: false.
	var me struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"emailVerified"`
	}
	if code, _ := call(t, h, "GET", "/v1/me", self, "", &me); code != http.StatusOK || me.Email != "ada@example.com" || me.EmailVerified {
		t.Fatalf("me before verify = %d %+v", code, me)
	}

	// Request & complete verification.
	if code, _ := call(t, h, "POST", "/v1/me/email/verify/request", self, `{"locale":"en"}`, nil); code != http.StatusNoContent {
		t.Fatalf("verify request = %d", code)
	}
	vmsg, _ := mailer.last()
	if code, _ := call(t, h, "POST", "/v1/me/email/verify", "", `{"code":"`+vmsg.data["code"]+`"}`, nil); code != http.StatusNoContent {
		t.Fatalf("verify = %d", code)
	}
	if code, _ := call(t, h, "GET", "/v1/me", self, "", &me); code != http.StatusOK || !me.EmailVerified {
		t.Fatalf("me after verify = %d %+v", code, me)
	}

	// Now sign-in succeeds, opening a second session.
	var second httpCreds
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"old password 123"}`, &second); code != http.StatusOK {
		t.Fatalf("verified signin = %d", code)
	}

	// Password reset request returns 204 for both unknown and known addresses.
	if code, _ := call(t, h, "POST", "/v1/password/reset/request", "", `{"email":"nobody@example.com"}`, nil); code != http.StatusNoContent {
		t.Fatalf("reset request unknown = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/password/reset/request", "", `{"email":"ada@example.com","locale":"zh"}`, nil); code != http.StatusNoContent {
		t.Fatalf("reset request known = %d", code)
	}
	rmsg, _ := mailer.last()
	if code, _ := call(t, h, "POST", "/v1/password/reset", "", `{"code":"`+rmsg.data["code"]+`","newPassword":"new password 456"}`, nil); code != http.StatusNoContent {
		t.Fatalf("reset password = %d", code)
	}

	// Both sessions are revoked.
	for name, sess := range map[string]string{"reg": reg.Session, "second": second.Session} {
		if code, _ := call(t, h, "POST", "/v1/refresh", "", `{"session":"`+sess+`"}`, nil); code != http.StatusUnauthorized {
			t.Fatalf("refresh %s after reset = %d, want 401", name, code)
		}
	}
	// Sign-in with new password works.
	if code, _ := call(t, h, "POST", "/v1/signin/email", "", `{"email":"ada@example.com","password":"new password 456"}`, nil); code != http.StatusOK {
		t.Fatalf("signin after reset = %d", code)
	}
}

func TestMailRateLimiterEvictsOldestWithoutWipingActiveBuckets(t *testing.T) {
	ctx := context.Background()
	mailer := &fakeMailer{}
	f := newFixture(t, func(c *accounts.Config, o *accounts.Options) {
		c.Mail = &accounts.MailConfig{RateLimit: 2, RateWindow: accounts.Duration(15 * time.Minute)}
		o.Mailer = mailer
	})
	if _, err := f.svc.Register(ctx, "victim@example.com", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	// Populate older flood keys first.
	for i := range 5000 {
		if err := f.svc.RequestPasswordReset(ctx, "old"+strconv.Itoa(i)+"@example.com"); err != nil {
			t.Fatalf("old flood #%d = %v", i, err)
		}
	}
	// Exhaust victim's bucket at a newer timestamp.
	f.clock.Advance(time.Second)
	for i := range 2 {
		if err := f.svc.RequestPasswordReset(ctx, "victim@example.com"); err != nil {
			t.Fatalf("victim #%d = %v", i, err)
		}
	}
	if err := f.svc.RequestPasswordReset(ctx, "victim@example.com"); !errors.Is(err, accounts.ErrRateLimited) {
		t.Fatalf("victim #3 = %v, want ErrRateLimited", err)
	}
	// Push past the 10,000-key capacity with newer random addresses; only oldest entries should be evicted.
	f.clock.Advance(time.Second)
	for i := range 5010 {
		if err := f.svc.RequestPasswordReset(ctx, "new"+strconv.Itoa(i)+"@example.com"); err != nil {
			t.Fatalf("new flood #%d = %v", i, err)
		}
	}
	if err := f.svc.RequestPasswordReset(ctx, "victim@example.com"); !errors.Is(err, accounts.ErrRateLimited) {
		t.Fatalf("victim after capacity flood = %v, want ErrRateLimited", err)
	}
}
