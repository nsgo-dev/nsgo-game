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

// RunPublicProfiles runs the PublicProfileStore contract tests as subtests of t, each on a new empty store from open.
func RunPublicProfiles(t *testing.T, open func(t *testing.T) accounts.PublicProfileStore) {
	tests := []struct {
		name string
		f    func(t *testing.T, s accounts.PublicProfileStore)
	}{
		{"SetReadAndRename", testPublicProfilesSetReadAndRename},
		{"Cooldown", testPublicProfilesCooldown},
		{"ConcurrentClaims", testConcurrentPublicProfileClaims},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.f(t, open(t)) })
	}
}

func testPublicProfiles(t *testing.T, s accounts.Store) {
	ps, ok := s.(accounts.PublicProfileStore)
	if !ok {
		return
	}
	testPublicProfilesSetReadAndRename(t, ps)
}

func testPublicProfilesCooldownStore(t *testing.T, s accounts.Store) {
	ps, ok := s.(accounts.PublicProfileStore)
	if !ok {
		return
	}
	testPublicProfilesCooldown(t, ps)
}

func testConcurrentPublicProfileClaimsStore(t *testing.T, s accounts.Store) {
	ps, ok := s.(accounts.PublicProfileStore)
	if !ok {
		return
	}
	testConcurrentPublicProfileClaims(t, ps)
}

func testPublicProfilesSetReadAndRename(t *testing.T, ps accounts.PublicProfileStore) {
	ctx := context.Background()
	now := at
	dir := accounts.NewPublicDirectoryWithStore(ps)
	dir.Now = func() time.Time { return now }

	// Empty lookup returns empty slice, and canceled context is refused even on empty inputs.
	if empty, err := ps.PublicProfiles(ctx, nil, nil); err != nil || len(empty) != 0 {
		t.Fatalf("PublicProfiles(nil, nil) = %+v, %v; want empty", empty, err)
	}
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ps.PublicProfiles(canceledCtx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("PublicProfiles(canceled) = %v, want context.Canceled", err)
	}
	if err := ps.DeletePublicProfile(canceledCtx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("DeletePublicProfile(canceled) = %v, want context.Canceled", err)
	}

	// Direct SetPublicProfile rejects empty/whitespace username and empty AccountID.
	_, err := ps.SetPublicProfile(ctx, accounts.PublicProfile{AccountID: "", Username: "valid"}, 0)
	wantErr(t, "SetPublicProfile(empty accountID)", err, accounts.ErrNotFound)
	_, err = ps.SetPublicProfile(ctx, accounts.PublicProfile{AccountID: "acct-empty", Username: ""}, 0)
	wantErr(t, "SetPublicProfile(empty username)", err, accounts.ErrInvalidUsername)
	_, err = ps.SetPublicProfile(ctx, accounts.PublicProfile{AccountID: "acct-empty", Username: "   "}, 0)
	wantErr(t, "SetPublicProfile(blank username)", err, accounts.ErrInvalidUsername)

	inputMeta := map[string]any{
		"title":    "pioneer",
		"verified": true,
		"nested":   map[string]any{"badge": "gold"},
		"empty":    map[string]any{},
		"tags":     []any{"a", "b"},
	}
	p, err := dir.Set(ctx, "acct-b", accounts.ProfileUpdate{
		Username:    "Ａda_01",
		DisplayName: "Ada Lovelace",
		AvatarURL:   "https://example.com/ada.png",
		Lang:        "en",
		TimeZone:    "UTC",
		Metadata:    inputMeta,
	})
	if err != nil {
		t.Fatalf("Set(acct-b) = %v", err)
	}
	// Mutating the caller's input metadata after Set must not affect stored state.
	inputMeta["title"] = "mutated-input"
	inputMeta["nested"].(map[string]any)["badge"] = "iron"
	inputMeta["tags"].([]any)[0] = "z"
	if p.AccountID != "acct-b" || p.Username != "ada_01" || p.DisplayName != "Ada Lovelace" ||
		p.AvatarURL != "https://example.com/ada.png" || p.Lang != "en" || p.TimeZone != "UTC" || !p.Updated.Equal(now) {
		t.Fatalf("Set returned %+v", p)
	}
	// Mutating the returned metadata must not affect stored state.
	p.Metadata["title"] = "tampered"
	p.Metadata["nested"].(map[string]any)["badge"] = "bronze"
	p.Metadata["tags"].([]any)[1] = "y"

	// Case-insensitive / NFKC conflict is refused.
	_, err = dir.Set(ctx, "acct-a", accounts.ProfileUpdate{Username: "ADA_01", DisplayName: "Impostor"})
	wantErr(t, "Set(taken username)", err, accounts.ErrTaken)

	// Set a second account without metadata.
	if _, err := dir.Set(ctx, "acct-a", accounts.ProfileUpdate{Username: "grace", DisplayName: "Grace"}); err != nil {
		t.Fatalf("Set(acct-a) = %v", err)
	}

	// Batch lookup deduplicates overlapping ID + username and sorts by AccountID.
	got, err := dir.Users(ctx, []string{"acct-b", "missing", "acct-b"}, []string{"GRACE", "ＡDA_01", "nobody"})
	if err != nil {
		t.Fatalf("Users = %v", err)
	}
	if len(got) != 2 || got[0].AccountID != "acct-a" || got[1].AccountID != "acct-b" {
		t.Fatalf("Users = %+v, want [acct-a acct-b]", got)
	}
	if got[0].Metadata != nil {
		t.Fatalf("acct-a Metadata = %+v, want nil", got[0].Metadata)
	}
	if got[1].Metadata["title"] != "pioneer" || got[1].Metadata["verified"] != true {
		t.Fatalf("acct-b Metadata = %+v", got[1].Metadata)
	}
	nested, ok := got[1].Metadata["nested"].(map[string]any)
	if !ok || nested["badge"] != "gold" {
		t.Fatalf("acct-b nested Metadata = %+v", got[1].Metadata)
	}
	emptyMap, ok := got[1].Metadata["empty"].(map[string]any)
	if !ok || emptyMap == nil || len(emptyMap) != 0 {
		t.Fatalf("acct-b empty nested Metadata = %#v, want non-nil empty map", got[1].Metadata["empty"])
	}
	tags, ok := got[1].Metadata["tags"].([]any)
	if !ok || len(tags) != 2 || tags[0] != "a" || tags[1] != "b" {
		t.Fatalf("acct-b tags Metadata = %#v, want [a b]", got[1].Metadata["tags"])
	}

	// Renaming releases the old username atomically so another account can claim it.
	now = now.Add(time.Minute)
	if _, err := dir.Set(ctx, "acct-b", accounts.ProfileUpdate{Username: "lovelace", DisplayName: "Ada L."}); err != nil {
		t.Fatalf("rename acct-b = %v", err)
	}
	if stale, err := dir.Users(ctx, nil, []string{"ada_01"}); err != nil || len(stale) != 0 {
		t.Fatalf("old username after rename = %+v, %v; want empty", stale, err)
	}
	if _, err := dir.Set(ctx, "acct-c", accounts.ProfileUpdate{Username: "ada_01"}); err != nil {
		t.Fatalf("claim released username = %v", err)
	}

	// Delete removes profile and frees its username; deleting an absent profile is idempotent.
	if err := dir.Delete(ctx, "acct-c"); err != nil {
		t.Fatalf("Delete(acct-c) = %v", err)
	}
	if err := dir.Delete(ctx, "acct-c"); err != nil {
		t.Fatalf("Delete(acct-c again) = %v, want nil", err)
	}
	if gone, err := dir.Users(ctx, []string{"acct-c"}, []string{"ada_01"}); err != nil || len(gone) != 0 {
		t.Fatalf("after Delete = %+v, %v; want empty", gone, err)
	}
	if _, err := dir.Set(ctx, "acct-d", accounts.ProfileUpdate{Username: "ada_01"}); err != nil {
		t.Fatalf("reclaim after Delete = %v", err)
	}

	// Large chunked batch lookup (> 999 SQLite bind variable limit) deduplicates and returns results sorted by AccountID.
	const totalIDs = 1100
	bigIDs := make([]string, 0, totalIDs)
	bigNames := make([]string, 0, 300)
	for i := range totalIDs {
		bigIDs = append(bigIDs, fmt.Sprintf("missing-%04d", i))
	}
	bigIDs[0] = "acct-d"
	bigIDs[500] = "acct-a"
	bigIDs[1099] = "acct-d"
	for i := range 300 {
		bigNames = append(bigNames, fmt.Sprintf("unknown_%04d", i))
	}
	bigNames[299] = "LOVELACE"
	bigGot, err := dir.Users(ctx, bigIDs, bigNames)
	if err != nil {
		t.Fatalf("chunked Users = %v", err)
	}
	if len(bigGot) != 3 || bigGot[0].AccountID != "acct-a" || bigGot[1].AccountID != "acct-b" || bigGot[2].AccountID != "acct-d" {
		t.Fatalf("chunked Users = %+v, want [acct-a acct-b acct-d]", bigGot)
	}
}

func testPublicProfilesCooldown(t *testing.T, ps accounts.PublicProfileStore) {
	ctx := context.Background()
	now := at
	dir := accounts.NewPublicDirectoryWithStore(ps)
	dir.Now = func() time.Time { return now }
	dir.UsernameCooldown = time.Hour

	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "alpha", DisplayName: "Alpha"}); err != nil {
		t.Fatalf("initial Set = %v", err)
	}
	if _, err := dir.Set(ctx, "a2", accounts.ProfileUpdate{Username: "taken_name"}); err != nil {
		t.Fatalf("Set(a2) = %v", err)
	}

	// Updating profile fields with the same username is allowed during cooldown and must not reset the rename cooldown.
	now = now.Add(40 * time.Minute)
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "ALPHA", DisplayName: "Alpha Prime", AvatarURL: "https://example.com/a.png"}); err != nil {
		t.Fatalf("same-username update during cooldown = %v", err)
	}

	// Rename before cooldown expires returns ErrUsernameCooldown (even if target is taken).
	now = now.Add(10 * time.Minute) // 50m since initial username claim
	_, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "beta"})
	wantErr(t, "rename within cooldown", err, accounts.ErrUsernameCooldown)
	_, err = dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "taken_name"})
	wantErr(t, "rename to taken within cooldown", err, accounts.ErrUsernameCooldown)

	// Rename at exactly UsernameCooldown (60m since initial claim, 20m since display-name edit) succeeds.
	now = now.Add(10 * time.Minute) // 60m since initial username claim
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "beta", DisplayName: "Beta"}); err != nil {
		t.Fatalf("rename at cooldown boundary = %v", err)
	}

	// Immediately renaming again hits cooldown.
	now = now.Add(time.Minute)
	_, err = dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "gamma"})
	wantErr(t, "second rename within new cooldown", err, accounts.ErrUsernameCooldown)

	// Direct store case-only username change does not trip cooldown or reset username_changed_at.
	t0 := at.Add(5 * time.Hour)
	if _, err := ps.SetPublicProfile(ctx, accounts.PublicProfile{AccountID: "case-acct", Username: "Alice", Updated: t0}, time.Hour); err != nil {
		t.Fatalf("SetPublicProfile(Alice) = %v", err)
	}
	if _, err := ps.SetPublicProfile(ctx, accounts.PublicProfile{AccountID: "case-acct", Username: "ALICE", DisplayName: "Alice", Updated: t0.Add(40 * time.Minute)}, time.Hour); err != nil {
		t.Fatalf("case-only SetPublicProfile(ALICE) = %v", err)
	}
	if _, err := ps.SetPublicProfile(ctx, accounts.PublicProfile{AccountID: "case-acct", Username: "bob", Updated: t0.Add(50 * time.Minute)}, time.Hour); !errors.Is(err, accounts.ErrUsernameCooldown) {
		t.Fatalf("rename after case-only edit within cooldown = %v, want ErrUsernameCooldown", err)
	}
	if _, err := ps.SetPublicProfile(ctx, accounts.PublicProfile{AccountID: "case-acct", Username: "bob", Updated: t0.Add(time.Hour)}, time.Hour); err != nil {
		t.Fatalf("rename at cooldown boundary after case-only edit = %v", err)
	}
}

func testDeleteAccountFreesUsername(t *testing.T, s accounts.Store) {
	ps, ok := s.(accounts.PublicProfileStore)
	if !ok {
		return
	}
	ctx := context.Background()
	dir := accounts.NewPublicDirectoryWithStore(ps)
	dir.Now = func() time.Time { return at }

	mustCreate(t, s, account("gone", "gone@example.com"), "hash")
	mustCreate(t, s, account("next", "next@example.com"), "hash")
	mustCreate(t, s, account("noprofile", ""), "")

	if _, err := dir.Set(ctx, "gone", accounts.ProfileUpdate{Username: "Hero_One", DisplayName: "Hero"}); err != nil {
		t.Fatalf("Set(gone) = %v", err)
	}
	_, err := dir.Set(ctx, "next", accounts.ProfileUpdate{Username: "hero_one"})
	wantErr(t, "Set(next) before delete", err, accounts.ErrTaken)

	if err := s.DeleteAccount(ctx, "gone"); err != nil {
		t.Fatalf("DeleteAccount(gone) = %v", err)
	}
	if got, err := dir.Users(ctx, []string{"gone"}, []string{"hero_one"}); err != nil || len(got) != 0 {
		t.Fatalf("Users after DeleteAccount = %+v, %v; want empty", got, err)
	}
	if _, err := dir.Set(ctx, "next", accounts.ProfileUpdate{Username: "hero_one", DisplayName: "New Hero"}); err != nil {
		t.Fatalf("Set(next) after DeleteAccount = %v", err)
	}
	got, err := dir.Users(ctx, nil, []string{"HERO_ONE"})
	if err != nil || len(got) != 1 || got[0].AccountID != "next" || got[0].DisplayName != "New Hero" {
		t.Fatalf("Users(HERO_ONE) = %+v, %v", got, err)
	}

	// Deleting an account without a public profile succeeds.
	if err := s.DeleteAccount(ctx, "noprofile"); err != nil {
		t.Fatalf("DeleteAccount(noprofile) = %v", err)
	}

	// Deleting a missing account returns ErrNotFound and leaves standalone profiles untouched.
	if _, err := dir.Set(ctx, "standalone", accounts.ProfileUpdate{Username: "solo_name"}); err != nil {
		t.Fatalf("Set(standalone) = %v", err)
	}
	wantErr(t, "DeleteAccount(standalone)", s.DeleteAccount(ctx, "standalone"), accounts.ErrNotFound)
	if got, err := dir.Users(ctx, []string{"standalone"}, nil); err != nil || len(got) != 1 {
		t.Fatalf("standalone profile after failed DeleteAccount = %+v, %v", got, err)
	}
}

func testConcurrentPublicProfileClaims(t *testing.T, ps accounts.PublicProfileStore) {
	ctx := context.Background()
	dir := accounts.NewPublicDirectoryWithStore(ps)
	dir.Now = func() time.Time { return at }

	const racers = 16
	start := make(chan struct{})
	errs := make([]error, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Go(func() {
			<-start
			name := "Shared_Name"
			if i%2 == 1 {
				name = "ｓhared_name"
			}
			_, errs[i] = dir.Set(ctx, fmt.Sprintf("racer-%02d", i), accounts.ProfileUpdate{Username: name})
		})
	}
	close(start)
	wg.Wait()

	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, accounts.ErrTaken):
			t.Fatalf("concurrent claim = %v, want nil or ErrTaken", err)
		}
	}
	if won != 1 {
		t.Fatalf("%d accounts claimed one username, want 1", won)
	}

	// Same account racing with itself on initial insert under cooldown: exactly one succeeds, the rest get ErrUsernameCooldown.
	dirCD := accounts.NewPublicDirectoryWithStore(ps)
	dirCD.Now = func() time.Time { return at }
	dirCD.UsernameCooldown = time.Hour
	const sameRacers = 8
	start2 := make(chan struct{})
	sameErrs := make([]error, sameRacers)
	for i := range sameRacers {
		wg.Go(func() {
			<-start2
			_, sameErrs[i] = dirCD.Set(ctx, "self-racer", accounts.ProfileUpdate{Username: fmt.Sprintf("self_%02d", i)})
		})
	}
	close(start2)
	wg.Wait()

	sameWon := 0
	for _, err := range sameErrs {
		switch {
		case err == nil:
			sameWon++
		case !errors.Is(err, accounts.ErrUsernameCooldown):
			t.Fatalf("same-account concurrent claim = %v, want nil or ErrUsernameCooldown", err)
		}
	}
	if sameWon != 1 {
		t.Fatalf("same-account concurrent claims won = %d, want 1", sameWon)
	}
}
