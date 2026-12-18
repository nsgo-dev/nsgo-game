// Package storetest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storetest checks an accounts.Store implementation against the Store contract. A store's tests call Run with a function that opens an empty store.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
)

// Run runs the contract's tests as subtests of t, each on a new empty store from open.
func Run(t *testing.T, open func(t *testing.T) accounts.Store) {
	tests := []struct {
		name string
		f    func(t *testing.T, s accounts.Store)
	}{
		{"CreateAndRead", testCreateAndRead},
		{"CreateIsAtomic", testCreateIsAtomic},
		{"SetEmail", testSetEmail},
		{"SetPasswordHash", testSetPasswordHash},
		{"ChangePasswordHash", testChangePasswordHash},
		{"LinkIdentity", testLinkIdentity},
		{"UnlinkIdentity", testUnlinkIdentity},
		{"UnlinkKeepsLastCredential", testUnlinkKeepsLastCredential},
		{"Sessions", testSessions},
		{"DeleteAccount", testDeleteAccount},
		{"ConcurrentClaims", testConcurrentClaims},
		{"ConcurrentUnlinks", testConcurrentUnlinks},
		{"ConcurrentSignInAndPasswordChange", testConcurrentSignInAndPasswordChange},
		{"SearchAccounts", testSearchAccounts},
		{"SearchPagesAreStableAcrossInserts", testSearchPagesAreStable},
		{"Suspension", testSuspension},
		{"ConcurrentSuspendAndSignIn", testConcurrentSuspendAndSignIn},
		{"RemoveIdentity", testRemoveIdentity},
		{"ListAndDeleteSessions", testListAndDeleteSessions},
		{"EmailVerificationCodes", testEmailVerificationCodes},
		{"PasswordResetCodes", testPasswordResetCodes},
		{"ConcurrentCodeConsumption", testConcurrentCodeConsumption},
		{"ConcurrentSignInAndPasswordReset", testConcurrentSignInAndPasswordReset},
		{"PublicProfiles", testPublicProfiles},
		{"PublicProfilesCooldown", testPublicProfilesCooldownStore},
		{"DeleteAccountFreesUsername", testDeleteAccountFreesUsername},
		{"ConcurrentPublicProfileClaims", testConcurrentPublicProfileClaimsStore},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.f(t, open(t)) })
	}
}

func testDeleteAccount(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("gone", "gone@example.com"), "hash", accounts.Identity{Provider: "steam", Subject: "gone"})
	if err := s.CreateSession(ctx, accounts.Session{ID: "gone-session", AccountID: "gone", SecretHash: "secret", Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAccount(ctx, "gone"); err != nil {
		t.Fatal(err)
	}
	wantErr(t, "account", func() error { _, err := s.Account(ctx, "gone"); return err }(), accounts.ErrNotFound)
	wantErr(t, "email", func() error { _, _, err := s.AccountByEmail(ctx, "gone@example.com"); return err }(), accounts.ErrNotFound)
	wantErr(t, "identity", func() error {
		_, err := s.AccountByIdentity(ctx, accounts.Identity{Provider: "steam", Subject: "gone"})
		return err
	}(), accounts.ErrNotFound)
	wantErr(t, "session", func() error { _, err := s.Session(ctx, "gone-session"); return err }(), accounts.ErrNotFound)
	wantErr(t, "delete again", s.DeleteAccount(ctx, "gone"), accounts.ErrNotFound)
}

// at is a fixed time to the millisecond, as the service passes them.
var at = time.Date(2026, 11, 23, 10, 30, 0, 123_000_000, time.UTC)

func account(id, email string) accounts.Account {
	return accounts.Account{ID: id, Email: email, Created: at}
}

func mustCreate(t *testing.T, s accounts.Store, a accounts.Account, hash string, ids ...accounts.Identity) {
	t.Helper()
	if err := s.CreateAccount(context.Background(), a, hash, ids...); err != nil {
		t.Fatalf("CreateAccount(%s) = %v", a.ID, err)
	}
}

func wantErr(t *testing.T, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func testCreateAndRead(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", ""), "")
	mustCreate(t, s, account("a2", "ada@example.com"), "hash-2")
	got, err := s.Account(ctx, "a1")
	if err != nil || got != account("a1", "") {
		t.Fatalf("Account(a1) = %+v, %v", got, err)
	}
	if !got.Created.Equal(at) {
		t.Fatalf("Created = %v, want %v", got.Created, at)
	}
	got, hash, err := s.AccountByEmail(ctx, "ada@example.com")
	if err != nil || got.ID != "a2" || hash != "hash-2" {
		t.Fatalf("AccountByEmail = %+v, %q, %v", got, hash, err)
	}
	_, err = s.Account(ctx, "missing")
	wantErr(t, "Account(missing)", err, accounts.ErrNotFound)
	_, _, err = s.AccountByEmail(ctx, "nobody@example.com")
	wantErr(t, "AccountByEmail(unknown)", err, accounts.ErrNotFound)
	_, _, err = s.AccountByEmail(ctx, "")
	wantErr(t, "AccountByEmail(empty)", err, accounts.ErrNotFound)
	wantErr(t, "CreateAccount(duplicate id)", s.CreateAccount(ctx, account("a1", ""), ""), accounts.ErrTaken)
	wantErr(t, "CreateAccount(duplicate email)", s.CreateAccount(ctx, account("a3", "ada@example.com"), "h"), accounts.ErrTaken)
	if ids, err := s.Identities(ctx, "missing"); err != nil || len(ids) != 0 {
		t.Fatalf("Identities(missing) = %v, %v", ids, err)
	}
}

func testCreateIsAtomic(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	steam := accounts.Identity{Provider: "steam", Subject: "765"}
	mustCreate(t, s, account("a1", ""), "", steam)
	gc := accounts.Identity{Provider: "gamecenter", Subject: "G:1"}
	wantErr(t, "CreateAccount(taken identity)", s.CreateAccount(ctx, account("a2", "lin@example.com"), "h", gc, steam), accounts.ErrTaken)
	_, err := s.Account(ctx, "a2")
	wantErr(t, "Account after a refused create", err, accounts.ErrNotFound)
	_, err = s.AccountByIdentity(ctx, gc)
	wantErr(t, "identity of a refused create", err, accounts.ErrNotFound)
	_, _, err = s.AccountByEmail(ctx, "lin@example.com")
	wantErr(t, "email of a refused create", err, accounts.ErrNotFound)
	got, err := s.AccountByIdentity(ctx, steam)
	if err != nil || got.ID != "a1" {
		t.Fatalf("AccountByIdentity(steam) = %+v, %v", got, err)
	}
}

func testSetEmail(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("guest", ""), "")
	mustCreate(t, s, account("other", ""), "")
	if err := s.SetEmail(ctx, "guest", "ada@example.com", "hash"); err != nil {
		t.Fatalf("SetEmail = %v", err)
	}
	got, hash, err := s.AccountByEmail(ctx, "ada@example.com")
	if err != nil || got.ID != "guest" || hash != "hash" || !got.Created.Equal(at) {
		t.Fatalf("AccountByEmail after SetEmail = %+v, %q, %v", got, hash, err)
	}
	wantErr(t, "SetEmail(again)", s.SetEmail(ctx, "guest", "ada2@example.com", "hash"), accounts.ErrAlreadyLinked)
	wantErr(t, "SetEmail(taken)", s.SetEmail(ctx, "other", "ada@example.com", "hash"), accounts.ErrTaken)
	wantErr(t, "SetEmail(missing)", s.SetEmail(ctx, "missing", "x@example.com", "hash"), accounts.ErrNotFound)
	wantErr(t, "SetEmail(empty)", s.SetEmail(ctx, "other", "", "hash"), accounts.ErrInvalidEmail)
	if a, _ := s.Account(ctx, "other"); a.Email != "" {
		t.Fatalf("a refused SetEmail changed the account: %+v", a)
	}
}

func testSetPasswordHash(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", "ada@example.com"), "old")
	mustCreate(t, s, account("guest", ""), "")
	if err := s.CreateSession(ctx, accounts.Session{ID: "s1", AccountID: "a1", SecretHash: "x", Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPasswordHash(ctx, "a1", "old", "new"); err != nil {
		t.Fatalf("SetPasswordHash = %v", err)
	}
	if _, hash, _ := s.AccountByEmail(ctx, "ada@example.com"); hash != "new" {
		t.Fatalf("hash = %q, want new", hash)
	}
	if _, err := s.Session(ctx, "s1"); err != nil {
		t.Fatalf("session after SetPasswordHash = %v, want kept", err)
	}
	// A hash that changed since it was read is not replaced, so a rehash cannot undo a password change.
	wantErr(t, "SetPasswordHash(stale old hash)", s.SetPasswordHash(ctx, "a1", "old", "rehashed"), accounts.ErrNotFound)
	if _, hash, _ := s.AccountByEmail(ctx, "ada@example.com"); hash != "new" {
		t.Fatalf("hash after a stale SetPasswordHash = %q, want new", hash)
	}
	wantErr(t, "SetPasswordHash(guest)", s.SetPasswordHash(ctx, "guest", "", "h"), accounts.ErrNotFound)
	wantErr(t, "SetPasswordHash(missing)", s.SetPasswordHash(ctx, "missing", "", "h"), accounts.ErrNotFound)
}

func testChangePasswordHash(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", "ada@example.com"), "old")
	mustCreate(t, s, account("a2", "bob@example.com"), "bob")
	mustCreate(t, s, account("guest", ""), "")
	for _, sess := range []accounts.Session{
		{ID: "phone", AccountID: "a1"}, {ID: "laptop", AccountID: "a1"}, {ID: "console", AccountID: "a1"}, {ID: "bob", AccountID: "a2"},
	} {
		sess.SecretHash, sess.Created = "x", at
		if err := s.CreateSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ChangePasswordHash(ctx, "a1", "new", "phone"); err != nil {
		t.Fatalf("ChangePasswordHash = %v", err)
	}
	if _, hash, _ := s.AccountByEmail(ctx, "ada@example.com"); hash != "new" {
		t.Fatalf("hash = %q, want new", hash)
	}
	if _, err := s.Session(ctx, "phone"); err != nil {
		t.Fatalf("kept session = %v", err)
	}
	for _, id := range []string{"laptop", "console"} {
		_, err := s.Session(ctx, id)
		wantErr(t, "other session "+id+" after ChangePasswordHash", err, accounts.ErrNotFound)
	}
	if _, err := s.Session(ctx, "bob"); err != nil {
		t.Fatalf("another account's session = %v, want untouched", err)
	}
	// Keeping another account's session keeps none of this one's, and leaves the other account's alone.
	if err := s.ChangePasswordHash(ctx, "a1", "newer", "bob"); err != nil {
		t.Fatalf("ChangePasswordHash(keep another account's) = %v", err)
	}
	_, err := s.Session(ctx, "phone")
	wantErr(t, "session after ChangePasswordHash keeping none of the account's", err, accounts.ErrNotFound)
	if _, err := s.Session(ctx, "bob"); err != nil {
		t.Fatalf("another account's session = %v, want untouched", err)
	}
	wantErr(t, "ChangePasswordHash(guest)", s.ChangePasswordHash(ctx, "guest", "h", ""), accounts.ErrNotFound)
	wantErr(t, "ChangePasswordHash(missing)", s.ChangePasswordHash(ctx, "missing", "h", ""), accounts.ErrNotFound)

	// A session opened with a password hash is stored only while that is still the account's.
	wantErr(t, "CreateSession(stale password hash)", s.CreateSession(ctx, accounts.Session{ID: "late", AccountID: "a1", SecretHash: "x", Created: at, PasswordHash: "new"}), accounts.ErrInvalidCredentials)
	_, err = s.Session(ctx, "late")
	wantErr(t, "session refused for a stale password hash", err, accounts.ErrNotFound)
	if err := s.CreateSession(ctx, accounts.Session{ID: "fresh", AccountID: "a1", SecretHash: "x", Created: at, PasswordHash: "newer"}); err != nil {
		t.Fatalf("CreateSession(current password hash) = %v", err)
	}
	if got, err := s.Session(ctx, "fresh"); err != nil || got.PasswordHash != "" {
		t.Fatalf("Session = %+v, %v; want stored without its password hash", got, err)
	}
}

func testLinkIdentity(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", ""), "")
	mustCreate(t, s, account("a2", ""), "")
	steam := accounts.Identity{Provider: "steam", Subject: "765"}
	gc := accounts.Identity{Provider: "gamecenter", Subject: "G:1"}
	for _, id := range []accounts.Identity{steam, gc} {
		if err := s.LinkIdentity(ctx, "a1", id, at); err != nil {
			t.Fatalf("LinkIdentity(%v) = %v", id, err)
		}
	}
	if err := s.LinkIdentity(ctx, "a1", steam, at); err != nil {
		t.Fatalf("LinkIdentity(again) = %v, want nil", err)
	}
	wantErr(t, "LinkIdentity(other account)", s.LinkIdentity(ctx, "a2", steam, at), accounts.ErrTaken)
	wantErr(t, "LinkIdentity(second steam)", s.LinkIdentity(ctx, "a1", accounts.Identity{Provider: "steam", Subject: "999"}, at), accounts.ErrAlreadyLinked)
	wantErr(t, "LinkIdentity(missing)", s.LinkIdentity(ctx, "missing", accounts.Identity{Provider: "x", Subject: "y"}, at), accounts.ErrNotFound)
	got, err := s.AccountByIdentity(ctx, steam)
	if err != nil || got.ID != "a1" {
		t.Fatalf("AccountByIdentity = %+v, %v", got, err)
	}
	_, err = s.AccountByIdentity(ctx, accounts.Identity{Provider: "steam", Subject: "999"})
	wantErr(t, "AccountByIdentity(unknown)", err, accounts.ErrNotFound)
	ids, err := s.Identities(ctx, "a1")
	if err != nil || !slices.Equal(ids, []accounts.Identity{gc, steam}) {
		t.Fatalf("Identities = %v, %v; want gamecenter then steam", ids, err)
	}
	if ids, _ := s.Identities(ctx, "a2"); len(ids) != 0 {
		t.Fatalf("Identities(a2) = %v, want none", ids)
	}
}

func testUnlinkIdentity(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	// The email address keeps a way to sign in once the identity is gone.
	mustCreate(t, s, account("a1", "ada@example.com"), "hash")
	mustCreate(t, s, account("a2", ""), "")
	identity := accounts.Identity{Provider: "steam", Subject: "765"}
	if err := s.LinkIdentity(ctx, "a1", identity, at); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlinkIdentity(ctx, "a1", "steam"); err != nil {
		t.Fatalf("UnlinkIdentity = %v", err)
	}
	_, err := s.AccountByIdentity(ctx, identity)
	wantErr(t, "identity after unlink", err, accounts.ErrNotFound)
	wantErr(t, "UnlinkIdentity(again)", s.UnlinkIdentity(ctx, "a1", "steam"), accounts.ErrNotFound)
	wantErr(t, "UnlinkIdentity(missing account)", s.UnlinkIdentity(ctx, "missing", "steam"), accounts.ErrNotFound)
}

func testUnlinkKeepsLastCredential(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	steam := accounts.Identity{Provider: "steam", Subject: "765"}
	gc := accounts.Identity{Provider: "gamecenter", Subject: "G:1"}
	mustCreate(t, s, account("one", ""), "", steam)
	wantErr(t, "UnlinkIdentity(only identity)", s.UnlinkIdentity(ctx, "one", "steam"), accounts.ErrLastCredential)
	if a, err := s.AccountByIdentity(ctx, steam); err != nil || a.ID != "one" {
		t.Fatalf("identity after a refused unlink = %+v, %v", a, err)
	}
	wantErr(t, "UnlinkIdentity(other provider)", s.UnlinkIdentity(ctx, "one", "gamecenter"), accounts.ErrNotFound)

	mustCreate(t, s, account("two", ""), "", gc, accounts.Identity{Provider: "steam", Subject: "766"})
	if err := s.UnlinkIdentity(ctx, "two", "steam"); err != nil {
		t.Fatalf("UnlinkIdentity(one of two) = %v", err)
	}
	wantErr(t, "UnlinkIdentity(the remaining one)", s.UnlinkIdentity(ctx, "two", "gamecenter"), accounts.ErrLastCredential)

	// An email address is a credential: an account with one can drop its only identity.
	mustCreate(t, s, account("mail", "ada@example.com"), "hash", accounts.Identity{Provider: "steam", Subject: "767"})
	if err := s.UnlinkIdentity(ctx, "mail", "steam"); err != nil {
		t.Fatalf("UnlinkIdentity(only identity of an email account) = %v", err)
	}
}

// testConcurrentUnlinks unlinks both identities of an account without an email address at once, many times: exactly one may succeed, or the account is left with no way to sign in.
func testConcurrentUnlinks(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	const rounds = 20
	providers := []string{"gamecenter", "steam"}
	for round := range rounds {
		id := fmt.Sprintf("u%d", round)
		mustCreate(t, s, account(id, ""), "",
			accounts.Identity{Provider: "gamecenter", Subject: "G:" + id}, accounts.Identity{Provider: "steam", Subject: "S:" + id})
		start := make(chan struct{})
		errs := make([]error, len(providers))
		var wg sync.WaitGroup
		for i, p := range providers {
			wg.Go(func() {
				<-start
				errs[i] = s.UnlinkIdentity(ctx, id, p)
			})
		}
		close(start)
		wg.Wait()
		ok := 0
		for i, err := range errs {
			switch {
			case err == nil:
				ok++
			case !errors.Is(err, accounts.ErrLastCredential):
				t.Fatalf("round %d: UnlinkIdentity(%s) = %v, want nil or ErrLastCredential", round, providers[i], err)
			}
		}
		left, err := s.Identities(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if ok != 1 || len(left) != 1 {
			t.Fatalf("round %d: %d concurrent unlinks succeeded and %d identities are left (%v), want 1 and 1", round, ok, len(left), errs)
		}
	}
}

// testConcurrentSignInAndPasswordChange opens a session with the old password hash while the password changes, many times: the session must either be refused or be deleted by the change, never survive it.
func testConcurrentSignInAndPasswordChange(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	const rounds = 20
	for round := range rounds {
		id := fmt.Sprintf("p%d", round)
		mustCreate(t, s, account(id, id+"@example.com"), "old")
		if err := s.CreateSession(ctx, accounts.Session{ID: id + "-keep", AccountID: id, SecretHash: "x", Created: at}); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var createErr, changeErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			createErr = s.CreateSession(ctx, accounts.Session{ID: id + "-racer", AccountID: id, SecretHash: "x", Created: at, PasswordHash: "old"})
		})
		wg.Go(func() {
			<-start
			changeErr = s.ChangePasswordHash(ctx, id, "new", id+"-keep")
		})
		close(start)
		wg.Wait()
		if changeErr != nil {
			t.Fatalf("round %d: ChangePasswordHash = %v", round, changeErr)
		}
		if createErr != nil && !errors.Is(createErr, accounts.ErrInvalidCredentials) {
			t.Fatalf("round %d: CreateSession = %v, want nil or ErrInvalidCredentials", round, createErr)
		}
		_, err := s.Session(ctx, id+"-racer")
		wantErr(t, fmt.Sprintf("round %d: session opened with the old password after the change", round), err, accounts.ErrNotFound)
		if _, err := s.Session(ctx, id+"-keep"); err != nil {
			t.Fatalf("round %d: kept session = %v", round, err)
		}
	}
}

func testSessions(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", ""), "")
	sess := accounts.Session{ID: "s1", AccountID: "a1", SecretHash: "abc", Created: at}
	if err := s.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession = %v", err)
	}
	got, err := s.Session(ctx, "s1")
	if err != nil || got.ID != sess.ID || got.AccountID != sess.AccountID || got.SecretHash != sess.SecretHash || !got.Created.Equal(at) {
		t.Fatalf("Session = %+v, %v", got, err)
	}
	wantErr(t, "CreateSession(duplicate)", s.CreateSession(ctx, sess), accounts.ErrTaken)
	wantErr(t, "CreateSession(missing account)", s.CreateSession(ctx, accounts.Session{ID: "s2", AccountID: "missing", SecretHash: "x", Created: at}), accounts.ErrNotFound)
	if err := s.DeleteSession(ctx, "s1"); err != nil {
		t.Fatalf("DeleteSession = %v", err)
	}
	_, err = s.Session(ctx, "s1")
	wantErr(t, "Session after delete", err, accounts.ErrNotFound)
	wantErr(t, "DeleteSession(again)", s.DeleteSession(ctx, "s1"), accounts.ErrNotFound)
}

func testConcurrentClaims(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	const n = 8
	for i := range n {
		mustCreate(t, s, account(fmt.Sprintf("a%d", i), ""), "")
	}
	steam := accounts.Identity{Provider: "steam", Subject: "765"}
	var wg sync.WaitGroup
	linkErrs := make([]error, n)
	emailErrs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			id := fmt.Sprintf("a%d", i)
			linkErrs[i] = s.LinkIdentity(ctx, id, steam, at)
			emailErrs[i] = s.SetEmail(ctx, id, "ada@example.com", "hash")
		})
	}
	wg.Wait()
	for what, errs := range map[string][]error{"LinkIdentity": linkErrs, "SetEmail": emailErrs} {
		won := 0
		for _, err := range errs {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, accounts.ErrTaken):
				t.Fatalf("%s race: %v, want nil or ErrTaken", what, err)
			}
		}
		if won != 1 {
			t.Fatalf("%s race: %d accounts won the claim, want 1", what, won)
		}
	}
}
