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

// ids returns the IDs of a page's accounts.
func ids(p accounts.AccountPage) []string {
	out := make([]string, 0, len(p.Accounts))
	for _, a := range p.Accounts {
		out = append(out, a.ID)
	}
	return out
}

func search(t *testing.T, s accounts.Store, q accounts.AccountQuery, cursor string, limit int) accounts.AccountPage {
	t.Helper()
	p, err := s.SearchAccounts(context.Background(), q, cursor, limit)
	if err != nil {
		t.Fatalf("SearchAccounts(%+v, %q, %d) = %v", q, cursor, limit, err)
	}
	return p
}

func testSearchAccounts(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	early := accounts.Account{ID: "b2", Email: "bob@example.com", Created: at.Add(-time.Hour)}
	mustCreate(t, s, account("a1", "ada@example.com"), "h", accounts.Identity{Provider: "steam", Subject: "765"})
	mustCreate(t, s, early, "h")
	mustCreate(t, s, account("a2", ""), "", accounts.Identity{Provider: "gamecenter", Subject: "G:1"}, accounts.Identity{Provider: "steam", Subject: "999"})
	mustCreate(t, s, account("c3", "ada%x@example.org"), "h")
	if err := s.SetSuspension(ctx, "c3", &accounts.Suspension{Since: at, Reason: "spam", Actor: "op:ada"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		q    accounts.AccountQuery
		want []string
	}{
		{"all", accounts.AccountQuery{}, []string{"a1", "a2", "b2", "c3"}},
		{"id prefix", accounts.AccountQuery{IDPrefix: "a"}, []string{"a1", "a2"}},
		{"email prefix", accounts.AccountQuery{EmailPrefix: "ada"}, []string{"a1", "c3"}},
		{"email prefix is literal", accounts.AccountQuery{EmailPrefix: "ada%"}, []string{"c3"}},
		{"underscore is literal", accounts.AccountQuery{IDPrefix: "a_"}, nil},
		{"provider", accounts.AccountQuery{Provider: "steam"}, []string{"a1", "a2"}},
		{"provider and subject", accounts.AccountQuery{Provider: "steam", Subject: "999"}, []string{"a2"}},
		{"subject of another provider", accounts.AccountQuery{Provider: "gamecenter", Subject: "999"}, nil},
		{"subject alone", accounts.AccountQuery{Subject: "G:1"}, []string{"a2"}},
		{"created from", accounts.AccountQuery{CreatedFrom: at}, []string{"a1", "a2", "c3"}},
		{"created before", accounts.AccountQuery{CreatedBefore: at}, []string{"b2"}},
		{"created range", accounts.AccountQuery{CreatedFrom: at.Add(-time.Hour), CreatedBefore: at.Add(-time.Hour + time.Millisecond)}, []string{"b2"}},
		{"everything", accounts.AccountQuery{IDPrefix: "a", EmailPrefix: "ada@", Provider: "steam", Subject: "765", CreatedFrom: at, CreatedBefore: at.Add(time.Second)}, []string{"a1"}},
	} {
		p := search(t, s, tc.q, "", 10)
		if got := ids(p); !slices.Equal(got, tc.want) && !(len(got) == 0 && len(tc.want) == 0) {
			t.Errorf("%s: SearchAccounts = %v, want %v", tc.name, got, tc.want)
		}
		if p.Next != "" {
			t.Errorf("%s: Next = %q on the only page", tc.name, p.Next)
		}
	}
	p := search(t, s, accounts.AccountQuery{IDPrefix: "c"}, "", 10)
	if len(p.Accounts) != 1 {
		t.Fatalf("c3: %+v", p)
	}
	got := p.Accounts[0]
	if got.Email != "ada%x@example.org" || !got.Created.Equal(at) || got.Suspension == nil || got.Suspension.Reason != "spam" || got.Suspension.Actor != "op:ada" {
		t.Errorf("searched account = %+v, suspension %+v", got, got.Suspension)
	}
	for _, limit := range []int{0, accounts.MaxSearchLimit + 1} {
		if _, err := s.SearchAccounts(ctx, accounts.AccountQuery{}, "", limit); !errors.Is(err, accounts.ErrInvalidSearchLimit) {
			t.Errorf("SearchAccounts with limit %d = %v, want ErrInvalidSearchLimit", limit, err)
		}
	}
	if _, err := s.SearchAccounts(ctx, accounts.AccountQuery{}, "", accounts.MaxSearchLimit); err != nil {
		t.Errorf("SearchAccounts with limit MaxSearchLimit = %v", err)
	}
}

func testSearchPagesAreStable(t *testing.T, s accounts.Store) {
	for i := range 6 {
		mustCreate(t, s, account(fmt.Sprintf("m%d", i*2), ""), "")
	}
	first := search(t, s, accounts.AccountQuery{}, "", 2)
	if got := ids(first); !slices.Equal(got, []string{"m0", "m10"}) || first.Next == "" {
		t.Fatalf("first page = %v, next %q", got, first.Next)
	}
	// Accounts created while paging: before the cursor, between the pages and at the end.
	for _, id := range []string{"a0", "m1", "m3", "z9"} {
		mustCreate(t, s, account(id, ""), "")
	}
	var seen []string
	seen = append(seen, ids(first)...)
	cursor := first.Next
	for pages := 0; cursor != ""; pages++ {
		if pages > 10 {
			t.Fatal("paging does not end")
		}
		p := search(t, s, accounts.AccountQuery{}, cursor, 2)
		seen = append(seen, ids(p)...)
		cursor = p.Next
	}
	for _, id := range []string{"m0", "m10", "m2", "m4", "m6", "m8"} {
		if n := countOf(seen, id); n != 1 {
			t.Errorf("account %s seen %d times while paging: %v", id, n, seen)
		}
	}
	if countOf(seen, "a0") != 0 {
		t.Errorf("an account created before the cursor appeared: %v", seen)
	}
	if !slices.IsSorted(seen) {
		t.Errorf("pages out of order: %v", seen)
	}
	if countOf(seen, "z9") != 1 {
		t.Errorf("an account created after the cursor is missing: %v", seen)
	}
}

func countOf(s []string, v string) int {
	n := 0
	for _, x := range s {
		if x == v {
			n++
		}
	}
	return n
}

func testSuspension(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", "ada@example.com"), "hash", accounts.Identity{Provider: "steam", Subject: "765"})
	until := at.Add(24 * time.Hour)
	sp := &accounts.Suspension{Since: at, Until: until, Reason: "cheating", Actor: "op:ada"}
	if err := s.SetSuspension(ctx, "a1", sp); err != nil {
		t.Fatal(err)
	}
	sp.Reason = "changed after the call"
	check := func(what string, a accounts.Account, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		got := a.Suspension
		if got == nil || !got.Since.Equal(at) || !got.Until.Equal(until) || got.Reason != "cheating" || got.Actor != "op:ada" {
			t.Fatalf("%s: suspension = %+v", what, got)
		}
	}
	a, err := s.Account(ctx, "a1")
	check("Account", a, err)
	a.Suspension.Reason = "changed by a caller"
	a, err = s.Account(ctx, "a1")
	check("Account after a caller changed its copy", a, err)
	a, _, err = s.AccountByEmail(ctx, "ada@example.com")
	check("AccountByEmail", a, err)
	a, err = s.AccountByIdentity(ctx, accounts.Identity{Provider: "steam", Subject: "765"})
	check("AccountByIdentity", a, err)

	session := func(id string, created time.Time) error {
		return s.CreateSession(ctx, accounts.Session{ID: id, AccountID: "a1", SecretHash: "x", Created: created})
	}
	wantErr(t, "CreateSession while suspended", session("s1", at.Add(time.Hour)), accounts.ErrSuspended)
	if err := session("s2", until); err != nil {
		t.Fatalf("CreateSession once the suspension ended = %v", err)
	}

	// No end: in force at any time.
	if err := s.SetSuspension(ctx, "a1", &accounts.Suspension{Since: at, Actor: "op:ada"}); err != nil {
		t.Fatal(err)
	}
	a, err = s.Account(ctx, "a1")
	if err != nil || a.Suspension == nil || !a.Suspension.Until.IsZero() || a.Suspension.Reason != "" {
		t.Fatalf("suspension without an end = %+v, %v", a.Suspension, err)
	}
	wantErr(t, "CreateSession while suspended without an end", session("s3", at.Add(1000*time.Hour)), accounts.ErrSuspended)
	if _, err := s.Session(ctx, "s2"); err != nil {
		t.Fatalf("a suspension removed a session: %v", err)
	}

	if err := s.SetSuspension(ctx, "a1", nil); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Account(ctx, "a1"); err != nil || a.Suspension != nil {
		t.Fatalf("after lifting: %+v, %v", a.Suspension, err)
	}
	if err := session("s4", at); err != nil {
		t.Fatalf("CreateSession after lifting = %v", err)
	}
	wantErr(t, "SetSuspension(missing)", s.SetSuspension(ctx, "missing", &accounts.Suspension{Since: at}), accounts.ErrNotFound)
	wantErr(t, "lift SetSuspension(missing)", s.SetSuspension(ctx, "missing", nil), accounts.ErrNotFound)
}

func testConcurrentSuspendAndSignIn(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", ""), "")
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n+1)
	for i := range n {
		wg.Go(func() {
			err := s.CreateSession(ctx, accounts.Session{ID: fmt.Sprintf("s%d", i), AccountID: "a1", SecretHash: "x", Created: at})
			if err != nil && !errors.Is(err, accounts.ErrSuspended) {
				errs <- fmt.Errorf("CreateSession = %w", err)
			}
		})
	}
	wg.Go(func() {
		if err := s.SetSuspension(ctx, "a1", &accounts.Suspension{Since: at, Actor: "op:ada"}); err != nil {
			errs <- fmt.Errorf("SetSuspension = %w", err)
		}
	})
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	wantErr(t, "CreateSession after the suspension", s.CreateSession(ctx, accounts.Session{ID: "late", AccountID: "a1", SecretHash: "x", Created: at}), accounts.ErrSuspended)
}

func testRemoveIdentity(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	steam := accounts.Identity{Provider: "steam", Subject: "765"}
	mustCreate(t, s, account("a1", ""), "", steam)
	wantErr(t, "UnlinkIdentity(last)", s.UnlinkIdentity(ctx, "a1", "steam"), accounts.ErrLastCredential)
	if err := s.RemoveIdentity(ctx, "a1", "steam"); err != nil {
		t.Fatalf("RemoveIdentity(last) = %v", err)
	}
	_, err := s.AccountByIdentity(ctx, steam)
	wantErr(t, "AccountByIdentity after RemoveIdentity", err, accounts.ErrNotFound)
	if _, err := s.Account(ctx, "a1"); err != nil {
		t.Fatalf("RemoveIdentity removed the account: %v", err)
	}
	wantErr(t, "RemoveIdentity(again)", s.RemoveIdentity(ctx, "a1", "steam"), accounts.ErrNotFound)
	wantErr(t, "RemoveIdentity(missing account)", s.RemoveIdentity(ctx, "missing", "steam"), accounts.ErrNotFound)
}

func testListAndDeleteSessions(t *testing.T, s accounts.Store) {
	ctx := context.Background()
	mustCreate(t, s, account("a1", ""), "")
	mustCreate(t, s, account("a2", ""), "")
	for _, sess := range []accounts.Session{
		{ID: "s3", AccountID: "a1", SecretHash: "h3", Created: at.Add(time.Second)},
		{ID: "s2", AccountID: "a1", SecretHash: "h2", Created: at},
		{ID: "s1", AccountID: "a1", SecretHash: "h1", Created: at},
		{ID: "other", AccountID: "a2", SecretHash: "h", Created: at},
	} {
		if err := s.CreateSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Sessions(ctx, "a1")
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, sess := range got {
		order = append(order, sess.ID)
		if sess.AccountID != "a1" || sess.SecretHash != "h"+sess.ID[1:] {
			t.Errorf("session %+v", sess)
		}
	}
	if !slices.Equal(order, []string{"s1", "s2", "s3"}) || !got[2].Created.Equal(at.Add(time.Second)) {
		t.Fatalf("Sessions(a1) = %v", got)
	}
	if none, err := s.Sessions(ctx, "missing"); err != nil || len(none) != 0 {
		t.Fatalf("Sessions(missing) = %v, %v", none, err)
	}
	n, err := s.DeleteSessions(ctx, "a1")
	if err != nil || n != 3 {
		t.Fatalf("DeleteSessions(a1) = %d, %v", n, err)
	}
	if left, err := s.Sessions(ctx, "a1"); err != nil || len(left) != 0 {
		t.Fatalf("Sessions after DeleteSessions = %v, %v", left, err)
	}
	if _, err := s.Session(ctx, "other"); err != nil {
		t.Fatalf("DeleteSessions removed another account's session: %v", err)
	}
	if n, err := s.DeleteSessions(ctx, "a1"); err != nil || n != 0 {
		t.Fatalf("DeleteSessions(none left) = %d, %v", n, err)
	}
	_, err = s.DeleteSessions(ctx, "missing")
	wantErr(t, "DeleteSessions(missing)", err, accounts.ErrNotFound)
}
