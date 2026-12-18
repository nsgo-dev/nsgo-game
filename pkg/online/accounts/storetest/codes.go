package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
)

func testEmailVerificationCodes(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", "ada@example.com"), "hash")
	mustCreate(t, s, account("guest", ""), "")

	// Cannot create a code for an unknown account or mismatched email.
	wantErr(t, "CreateCode(missing account)", s.CreateCode(ctx, accounts.Code{
		ID: "c-miss", AccountID: "missing", Kind: accounts.CodeVerifyEmail, Email: "ada@example.com", SecretHash: "h1", Created: at, Expires: at.Add(time.Hour),
	}), accounts.ErrNotFound)
	wantErr(t, "CreateCode(guest)", s.CreateCode(ctx, accounts.Code{
		ID: "c-guest", AccountID: "guest", Kind: accounts.CodeVerifyEmail, Email: "ada@example.com", SecretHash: "h1", Created: at, Expires: at.Add(time.Hour),
	}), accounts.ErrNotFound)
	wantErr(t, "CreateCode(wrong email)", s.CreateCode(ctx, accounts.Code{
		ID: "c-wrong", AccountID: "a1", Kind: accounts.CodeVerifyEmail, Email: "other@example.com", SecretHash: "h1", Created: at, Expires: at.Add(time.Hour),
	}), accounts.ErrNotFound)

	c1 := accounts.Code{
		ID:         "v1",
		AccountID:  "a1",
		Kind:       accounts.CodeVerifyEmail,
		Email:      "ada@example.com",
		SecretHash: "hash-v1",
		Created:    at,
		Expires:    at.Add(15 * time.Minute),
	}
	if err := s.CreateCode(ctx, c1); err != nil {
		t.Fatalf("CreateCode = %v", err)
	}
	wantErr(t, "CreateCode(duplicate id)", s.CreateCode(ctx, c1), accounts.ErrTaken)

	got, err := s.Code(ctx, "v1")
	if err != nil || got.ID != c1.ID || got.AccountID != c1.AccountID || got.Kind != c1.Kind || got.Email != c1.Email || got.SecretHash != c1.SecretHash || !got.Created.Equal(c1.Created) || !got.Expires.Equal(c1.Expires) {
		t.Fatalf("Code(v1) = %+v, %v", got, err)
	}
	_, err = s.Code(ctx, "missing")
	wantErr(t, "Code(missing)", err, accounts.ErrNotFound)

	// Also add a second verify code and a reset code for the same account.
	c2 := accounts.Code{
		ID: "v2", AccountID: "a1", Kind: accounts.CodeVerifyEmail, Email: "ada@example.com",
		SecretHash: "hash-v2", Created: at, Expires: at.Add(15 * time.Minute),
	}
	r1 := accounts.Code{
		ID: "r1", AccountID: "a1", Kind: accounts.CodePasswordReset, Email: "ada@example.com",
		SecretHash: "hash-r1", Created: at, Expires: at.Add(15 * time.Minute),
	}
	for _, c := range []accounts.Code{c2, r1} {
		if err := s.CreateCode(ctx, c); err != nil {
			t.Fatal(err)
		}
	}

	// Wrong secret, wrong kind, unknown id and expired time are refused without consuming the code.
	_, err = s.VerifyEmailCode(ctx, "missing", "hash-v1", at.Add(time.Minute))
	wantErr(t, "VerifyEmailCode(missing)", err, accounts.ErrInvalidCode)
	_, err = s.VerifyEmailCode(ctx, "v1", "wrong-hash", at.Add(time.Minute))
	wantErr(t, "VerifyEmailCode(wrong secret)", err, accounts.ErrInvalidCode)
	_, err = s.VerifyEmailCode(ctx, "r1", "hash-r1", at.Add(time.Minute))
	wantErr(t, "VerifyEmailCode(reset kind)", err, accounts.ErrInvalidCode)
	_, err = s.VerifyEmailCode(ctx, "v1", "hash-v1", c1.Expires)
	wantErr(t, "VerifyEmailCode(at expiry)", err, accounts.ErrInvalidCode)
	_, err = s.VerifyEmailCode(ctx, "v1", "hash-v1", c1.Expires.Add(time.Millisecond))
	wantErr(t, "VerifyEmailCode(past expiry)", err, accounts.ErrInvalidCode)

	// Suspended account refuses without consuming the code.
	if err := s.SetSuspension(ctx, "a1", &accounts.Suspension{Since: at, Reason: "hold", Actor: "op:ada"}); err != nil {
		t.Fatal(err)
	}
	susID, err := s.VerifyEmailCode(ctx, "v1", "hash-v1", at.Add(time.Minute))
	if !errors.Is(err, accounts.ErrSuspended) || susID != "a1" {
		t.Fatalf("VerifyEmailCode(suspended) = %q, %v; want a1, ErrSuspended", susID, err)
	}
	if err := s.SetSuspension(ctx, "a1", nil); err != nil {
		t.Fatal(err)
	}

	// Valid consumption marks email verified and removes all verify codes while leaving reset codes intact.
	aid, err := s.VerifyEmailCode(ctx, "v1", "hash-v1", at.Add(time.Minute))
	if err != nil || aid != "a1" {
		t.Fatalf("VerifyEmailCode = %q, %v; want a1, nil", aid, err)
	}
	a, err := s.Account(ctx, "a1")
	if err != nil || !a.EmailVerified {
		t.Fatalf("Account after verify = %+v, %v; want EmailVerified=true", a, err)
	}
	// Single-use: neither v1 nor v2 may work again.
	_, err = s.VerifyEmailCode(ctx, "v1", "hash-v1", at.Add(time.Minute))
	wantErr(t, "VerifyEmailCode(replay)", err, accounts.ErrInvalidCode)
	_, err = s.VerifyEmailCode(ctx, "v2", "hash-v2", at.Add(time.Minute))
	wantErr(t, "VerifyEmailCode(sibling verify code)", err, accounts.ErrInvalidCode)
	// Reset code r1 is untouched.
	if _, err := s.Code(ctx, "r1"); err != nil {
		t.Fatalf("reset code after email verify = %v, want kept", err)
	}

	// DeleteCode deletes a code and reports ErrNotFound on repeat.
	if err := s.DeleteCode(ctx, "r1"); err != nil {
		t.Fatalf("DeleteCode = %v", err)
	}
	wantErr(t, "DeleteCode(again)", s.DeleteCode(ctx, "r1"), accounts.ErrNotFound)

	// Creating a new code cleans up expired codes for the account, and DeleteAccount removes codes.
	expired := accounts.Code{
		ID: "exp", AccountID: "a1", Kind: accounts.CodePasswordReset, Email: "ada@example.com",
		SecretHash: "h-exp", Created: at, Expires: at.Add(time.Minute),
	}
	if err := s.CreateCode(ctx, expired); err != nil {
		t.Fatal(err)
	}
	fresh := accounts.Code{
		ID: "fresh", AccountID: "a1", Kind: accounts.CodePasswordReset, Email: "ada@example.com",
		SecretHash: "h-fresh", Created: at.Add(2 * time.Minute), Expires: at.Add(17 * time.Minute),
	}
	if err := s.CreateCode(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	_, err = s.Code(ctx, "exp")
	wantErr(t, "expired code cleaned up", err, accounts.ErrNotFound)
	if err := s.DeleteAccount(ctx, "a1"); err != nil {
		t.Fatal(err)
	}
	_, err = s.Code(ctx, "fresh")
	wantErr(t, "code after DeleteAccount", err, accounts.ErrNotFound)
}

func testPasswordResetCodes(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", "ada@example.com"), "old-hash")
	mustCreate(t, s, account("a2", "bob@example.com"), "bob-hash")
	for _, sess := range []accounts.Session{
		{ID: "phone", AccountID: "a1", SecretHash: "x", Created: at},
		{ID: "laptop", AccountID: "a1", SecretHash: "x", Created: at},
		{ID: "bob", AccountID: "a2", SecretHash: "x", Created: at},
	} {
		if err := s.CreateSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	v1 := accounts.Code{
		ID: "v1", AccountID: "a1", Kind: accounts.CodeVerifyEmail, Email: "ada@example.com",
		SecretHash: "hash-v1", Created: at, Expires: at.Add(15 * time.Minute),
	}
	r1 := accounts.Code{
		ID: "r1", AccountID: "a1", Kind: accounts.CodePasswordReset, Email: "ada@example.com",
		SecretHash: "hash-r1", Created: at, Expires: at.Add(15 * time.Minute),
	}
	r2 := accounts.Code{
		ID: "r2", AccountID: "a1", Kind: accounts.CodePasswordReset, Email: "ada@example.com",
		SecretHash: "hash-r2", Created: at, Expires: at.Add(15 * time.Minute),
	}
	for _, c := range []accounts.Code{v1, r1, r2} {
		if err := s.CreateCode(ctx, c); err != nil {
			t.Fatal(err)
		}
	}

	// Wrong kind, wrong hash, unknown id and expired time are refused.
	_, err := s.ResetPasswordCode(ctx, "v1", "hash-v1", "new-hash", at.Add(time.Minute))
	wantErr(t, "ResetPasswordCode(verify kind)", err, accounts.ErrInvalidCode)
	_, err = s.ResetPasswordCode(ctx, "r1", "wrong-hash", "new-hash", at.Add(time.Minute))
	wantErr(t, "ResetPasswordCode(wrong hash)", err, accounts.ErrInvalidCode)
	_, err = s.ResetPasswordCode(ctx, "missing", "hash-r1", "new-hash", at.Add(time.Minute))
	wantErr(t, "ResetPasswordCode(missing)", err, accounts.ErrInvalidCode)
	_, err = s.ResetPasswordCode(ctx, "r1", "hash-r1", "new-hash", r1.Expires)
	wantErr(t, "ResetPasswordCode(expired)", err, accounts.ErrInvalidCode)

	// Suspended account refuses without consuming the code or touching sessions.
	if err := s.SetSuspension(ctx, "a1", &accounts.Suspension{Since: at, Reason: "hold", Actor: "op:ada"}); err != nil {
		t.Fatal(err)
	}
	susID, err := s.ResetPasswordCode(ctx, "r1", "hash-r1", "new-hash", at.Add(time.Minute))
	if !errors.Is(err, accounts.ErrSuspended) || susID != "a1" {
		t.Fatalf("ResetPasswordCode(suspended) = %q, %v; want a1, ErrSuspended", susID, err)
	}
	if err := s.SetSuspension(ctx, "a1", nil); err != nil {
		t.Fatal(err)
	}

	// Valid reset replaces password hash, revokes every session of a1, deletes all reset codes of a1, leaves a2 and v1 untouched.
	aid, err := s.ResetPasswordCode(ctx, "r1", "hash-r1", "new-hash", at.Add(time.Minute))
	if err != nil || aid != "a1" {
		t.Fatalf("ResetPasswordCode = %q, %v; want a1, nil", aid, err)
	}
	if _, hash, err := s.AccountByEmail(ctx, "ada@example.com"); err != nil || hash != "new-hash" {
		t.Fatalf("password hash after reset = %q, %v; want new-hash", hash, err)
	}
	for _, sid := range []string{"phone", "laptop"} {
		_, err := s.Session(ctx, sid)
		wantErr(t, "session "+sid+" after reset", err, accounts.ErrNotFound)
	}
	if _, err := s.Session(ctx, "bob"); err != nil {
		t.Fatalf("another account's session = %v, want untouched", err)
	}
	_, err = s.ResetPasswordCode(ctx, "r1", "hash-r1", "another-hash", at.Add(time.Minute))
	wantErr(t, "ResetPasswordCode(replay)", err, accounts.ErrInvalidCode)
	_, err = s.ResetPasswordCode(ctx, "r2", "hash-r2", "another-hash", at.Add(time.Minute))
	wantErr(t, "ResetPasswordCode(sibling reset code)", err, accounts.ErrInvalidCode)
	if _, err := s.Code(ctx, "v1"); err != nil {
		t.Fatalf("verify code after password reset = %v, want kept", err)
	}
}

func testConcurrentCodeConsumption(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	const rounds = 20
	for round := range rounds {
		id := fmt.Sprintf("cv%d", round)
		mustCreate(t, s, account(id, id+"@example.com"), "old")
		vc := accounts.Code{
			ID: "v-" + id, AccountID: id, Kind: accounts.CodeVerifyEmail, Email: id + "@example.com",
			SecretHash: "h-" + id, Created: at, Expires: at.Add(time.Hour),
		}
		if err := s.CreateCode(ctx, vc); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Go(func() {
				<-start
				_, errs[i] = s.VerifyEmailCode(ctx, vc.ID, vc.SecretHash, at.Add(time.Minute))
			})
		}
		close(start)
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case !errors.Is(err, accounts.ErrInvalidCode):
				t.Fatalf("round %d: VerifyEmailCode = %v, want nil or ErrInvalidCode", round, err)
			}
		}
		if ok != 1 {
			t.Fatalf("round %d: %d concurrent VerifyEmailCode calls succeeded (%v), want 1", round, ok, errs)
		}

		rc := accounts.Code{
			ID: "r-" + id, AccountID: id, Kind: accounts.CodePasswordReset, Email: id + "@example.com",
			SecretHash: "hr-" + id, Created: at, Expires: at.Add(time.Hour),
		}
		if err := s.CreateCode(ctx, rc); err != nil {
			t.Fatal(err)
		}
		start = make(chan struct{})
		errs = make([]error, 2)
		for i := range 2 {
			wg.Go(func() {
				<-start
				_, errs[i] = s.ResetPasswordCode(ctx, rc.ID, rc.SecretHash, fmt.Sprintf("new-%d", i), at.Add(time.Minute))
			})
		}
		close(start)
		wg.Wait()
		ok = 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case !errors.Is(err, accounts.ErrInvalidCode):
				t.Fatalf("round %d: ResetPasswordCode = %v, want nil or ErrInvalidCode", round, err)
			}
		}
		if ok != 1 {
			t.Fatalf("round %d: %d concurrent ResetPasswordCode calls succeeded (%v), want 1", round, ok, errs)
		}
	}
}

func testConcurrentSignInAndPasswordReset(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	const rounds = 20
	for round := range rounds {
		id := fmt.Sprintf("pr%d", round)
		mustCreate(t, s, account(id, id+"@example.com"), "old")
		rc := accounts.Code{
			ID: "rc-" + id, AccountID: id, Kind: accounts.CodePasswordReset, Email: id + "@example.com",
			SecretHash: "hr-" + id, Created: at, Expires: at.Add(time.Hour),
		}
		if err := s.CreateCode(ctx, rc); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var createErr, resetErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			createErr = s.CreateSession(ctx, accounts.Session{ID: id + "-racer", AccountID: id, SecretHash: "x", Created: at, PasswordHash: "old"})
		})
		wg.Go(func() {
			<-start
			_, resetErr = s.ResetPasswordCode(ctx, rc.ID, rc.SecretHash, "new", at.Add(time.Minute))
		})
		close(start)
		wg.Wait()
		if resetErr != nil {
			t.Fatalf("round %d: ResetPasswordCode = %v", round, resetErr)
		}
		if createErr != nil && !errors.Is(createErr, accounts.ErrInvalidCredentials) {
			t.Fatalf("round %d: CreateSession = %v, want nil or ErrInvalidCredentials", round, createErr)
		}
		_, err := s.Session(ctx, id+"-racer")
		wantErr(t, fmt.Sprintf("round %d: session opened with old password after reset", round), err, accounts.ErrNotFound)
	}
}
