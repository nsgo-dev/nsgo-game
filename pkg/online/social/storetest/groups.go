package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

// RunGroups runs the social.GroupStore contract test suite against stores returned by open. Each subtest calls open to get a fresh, empty GroupStore.
func RunGroups(t *testing.T, open func(t *testing.T) social.GroupStore) {
	t.Helper()
	t.Run("CreateGetAndNames", func(t *testing.T) { testGroupCreateAndNames(t, open(t)) })
	t.Run("RoleRules", func(t *testing.T) { testGroupRoleRules(t, open(t)) })
	t.Run("ClosedGroupsAndLimits", func(t *testing.T) { testGroupClosedAndLimits(t, open(t)) })
	t.Run("Bans", func(t *testing.T) { testGroupBans(t, open(t)) })
	t.Run("UpdateAndDelete", func(t *testing.T) { testGroupUpdateAndDelete(t, open(t)) })
	t.Run("SearchPaging", func(t *testing.T) { testGroupSearchPaging(t, open(t)) })
	t.Run("MembersPagingAndGroupsOf", func(t *testing.T) { testGroupMembersPaging(t, open(t)) })
	t.Run("ConcurrentOwnerLeaves", func(t *testing.T) { testGroupConcurrentOwnerLeaves(t, open(t)) })
	t.Run("ConcurrentJoins", func(t *testing.T) { testGroupConcurrentJoins(t, open(t)) })
}

var groupT0 = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

func mustCreate(t *testing.T, s social.GroupStore, id, name, owner string, open bool, max int) social.Group {
	t.Helper()
	g, err := s.CreateGroup(context.Background(), social.Group{ID: id, Name: name, Open: open, MaxMembers: max, Created: groupT0}, owner, 0)
	if err != nil {
		t.Fatalf("CreateGroup(%s) = %v", id, err)
	}
	return g
}

func change(t *testing.T, s social.GroupStore, id string, op social.MemberOp, actor, target string) (social.Role, error) {
	t.Helper()
	_, after, err := s.ChangeMember(context.Background(), social.MemberChange{Group: id, Op: op, Actor: actor, Target: target}, 0, groupT0)
	return after, err
}

func mustChange(t *testing.T, s social.GroupStore, id string, op social.MemberOp, actor, target string, want social.Role) {
	t.Helper()
	got, err := change(t, s, id, op, actor, target)
	if err != nil || got != want {
		t.Fatalf("%s %s by %q on %s = (%q, %v), want %q", op, target, actor, id, got, err, want)
	}
}

func wantChangeErr(t *testing.T, s social.GroupStore, id string, op social.MemberOp, actor, target string, want error) {
	t.Helper()
	if _, err := change(t, s, id, op, actor, target); !errors.Is(err, want) {
		t.Fatalf("%s %s by %q on %s = %v, want %v", op, target, actor, id, err, want)
	}
}

func roleOf(t *testing.T, s social.GroupStore, id, account string) social.Role {
	t.Helper()
	m, ok, err := s.Member(context.Background(), id, account)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		return ""
	}
	return m.Role
}

func countOf(t *testing.T, s social.GroupStore, id string) int {
	t.Helper()
	g, err := s.Group(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return g.Members
}

func testGroupCreateAndNames(t *testing.T, s social.GroupStore) {
	ctx := context.Background()
	in := social.Group{ID: "g1", Name: "Raiders", Description: "line one\nline two", AvatarURL: "https://example.com/a.png", Lang: "en", Open: true, MaxMembers: 10, Metadata: json.RawMessage(`{"tier":2}`), Created: groupT0.Add(123456789)}
	g, err := s.CreateGroup(ctx, in, "ana", 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Group(ctx, "g1")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []social.Group{g, got} {
		if x.ID != "g1" || x.Name != "Raiders" || x.Description != in.Description || x.AvatarURL != in.AvatarURL || x.Lang != "en" || !x.Open || x.MaxMembers != 10 || x.Members != 1 || string(x.Metadata) != `{"tier":2}` || !x.Created.Equal(groupT0.Add(123*time.Millisecond)) || x.Created.Location() != time.UTC {
			t.Fatalf("group = %+v", x)
		}
	}
	if r := roleOf(t, s, "g1", "ana"); r != social.Owner {
		t.Fatalf("creator role = %q", r)
	}
	for _, name := range []string{"RAIDERS", "raiders", "  Raiders "} {
		if _, err := s.CreateGroup(ctx, social.Group{ID: "g2", Name: name, MaxMembers: 5, Created: groupT0}, "ben", 0); !errors.Is(err, social.ErrGroupNameTaken) {
			t.Fatalf("CreateGroup(%q) = %v, want ErrGroupNameTaken", name, err)
		}
	}
	if _, err := s.Group(ctx, "missing"); !errors.Is(err, social.ErrGroupNotFound) {
		t.Fatalf("Group(missing) = %v", err)
	}
	if _, err := change(t, s, "missing", social.OpJoin, "ben", "ben"); !errors.Is(err, social.ErrGroupNotFound) {
		t.Fatalf("join missing = %v", err)
	}
	if _, err := s.Members(ctx, "missing", "", "", 10); !errors.Is(err, social.ErrGroupNotFound) {
		t.Fatalf("Members(missing) = %v", err)
	}
	plain := mustCreate(t, s, "g3", "Plain", "ana", true, 5)
	if plain.Metadata != nil {
		t.Fatalf("metadata of a group without any = %q", plain.Metadata)
	}
}

func testGroupRoleRules(t *testing.T, s social.GroupStore) {
	mustCreate(t, s, "g", "Guild", "own", true, 0)
	for _, a := range []string{"adm", "adm2", "mem", "mem2"} {
		mustChange(t, s, "g", social.OpJoin, a, a, social.Member)
	}
	mustChange(t, s, "g", social.OpJoin, "mem", "mem", social.Member) // joining again keeps the role
	wantChangeErr(t, s, "g", social.OpJoin, "mem", "other", social.ErrGroupPermission)
	wantChangeErr(t, s, "g", social.OpPromote, "mem", "mem2", social.ErrGroupPermission)
	mustChange(t, s, "g", social.OpPromote, "own", "adm", social.Admin)
	mustChange(t, s, "g", social.OpPromote, "adm", "adm2", social.Admin)

	// A member cannot kick; an admin cannot kick or demote another admin or an owner.
	wantChangeErr(t, s, "g", social.OpKick, "mem", "mem2", social.ErrGroupPermission)
	wantChangeErr(t, s, "g", social.OpKick, "adm", "adm2", social.ErrGroupPermission)
	wantChangeErr(t, s, "g", social.OpKick, "adm", "own", social.ErrGroupPermission)
	wantChangeErr(t, s, "g", social.OpDemote, "adm", "own", social.ErrGroupPermission)
	wantChangeErr(t, s, "g", social.OpDemote, "adm", "adm2", social.ErrGroupPermission)
	wantChangeErr(t, s, "g", social.OpPromote, "adm", "adm2", social.ErrGroupPermission)
	wantChangeErr(t, s, "g", social.OpPromote, "own", "outsider", social.ErrNotMember)

	// The last owner cannot leave or be demoted, by itself or by server code.
	wantChangeErr(t, s, "g", social.OpLeave, "own", "own", social.ErrLastOwner)
	wantChangeErr(t, s, "g", social.OpDemote, "own", "own", social.ErrLastOwner)
	wantChangeErr(t, s, "g", social.OpKick, "", "own", social.ErrLastOwner)
	wantChangeErr(t, s, "g", social.OpBan, "", "own", social.ErrLastOwner)

	// Only owners make owners; then an owner may step down or leave.
	mustChange(t, s, "g", social.OpPromote, "own", "adm", social.Owner)
	wantChangeErr(t, s, "g", social.OpKick, "own", "adm", social.ErrGroupPermission)
	mustChange(t, s, "g", social.OpDemote, "adm", "own", social.Admin)
	mustChange(t, s, "g", social.OpDemote, "own", "own", social.Member) // an admin steps down itself
	mustChange(t, s, "g", social.OpPromote, "adm", "own", social.Admin)
	mustChange(t, s, "g", social.OpPromote, "adm", "own", social.Owner)
	mustChange(t, s, "g", social.OpLeave, "own", "own", "")
	if r := roleOf(t, s, "g", "own"); r != "" {
		t.Fatalf("owner that left has role %q", r)
	}

	// Owners kick admins and members; admins kick members.
	mustChange(t, s, "g", social.OpKick, "adm2", "mem2", "")
	mustChange(t, s, "g", social.OpKick, "adm", "adm2", "")
	mustChange(t, s, "g", social.OpKick, "adm", "outsider", "")
	if n := countOf(t, s, "g"); n != 2 {
		t.Fatalf("members = %d, want 2 (adm, mem)", n)
	}

	// Server code passes role checks: it kicks an owner while another remains.
	mustChange(t, s, "g", social.OpPromote, "", "mem", social.Admin)
	mustChange(t, s, "g", social.OpPromote, "", "mem", social.Owner)
	mustChange(t, s, "g", social.OpKick, "", "mem", "")
	if r := roleOf(t, s, "g", "adm"); r != social.Owner {
		t.Fatalf("remaining owner role = %q", r)
	}
	wantChangeErr(t, s, "g", social.OpLeave, "adm", "adm", social.ErrLastOwner)
}

func testGroupClosedAndLimits(t *testing.T, s social.GroupStore) {
	ctx := context.Background()
	mustCreate(t, s, "c", "Closed", "own", false, 2)
	mustChange(t, s, "c", social.OpJoin, "r1", "r1", social.Requested)
	mustChange(t, s, "c", social.OpJoin, "r2", "r2", social.Requested)
	mustChange(t, s, "c", social.OpJoin, "r3", "r3", social.Requested)
	if n := countOf(t, s, "c"); n != 1 {
		t.Fatalf("requests counted as members: %d", n)
	}
	wantChangeErr(t, s, "c", social.OpAccept, "r2", "r1", social.ErrGroupPermission)
	mustChange(t, s, "c", social.OpAccept, "own", "r1", social.Member)
	wantChangeErr(t, s, "c", social.OpAccept, "own", "r2", social.ErrGroupFull)
	wantChangeErr(t, s, "c", social.OpAccept, "own", "nobody", social.ErrNotMember)
	mustChange(t, s, "c", social.OpLeave, "r2", "r2", "")                   // withdraw a request
	mustChange(t, s, "c", social.OpKick, "own", "r3", "")                   // decline a request
	wantChangeErr(t, s, "c", social.OpJoin, "", "srv", social.ErrGroupFull) // server code still meets MaxMembers
	mustChange(t, s, "c", social.OpKick, "own", "r1", "")
	mustChange(t, s, "c", social.OpJoin, "", "srv", social.Member) // server code skips approval

	// The per-account limit counts memberships and requests, and is checked inside the transaction.
	for i := 0; i < 3; i++ {
		mustCreate(t, s, fmt.Sprintf("l%d", i), fmt.Sprintf("Limit %d", i), "own", i != 2, 0)
	}
	join := func(id string) error {
		_, _, err := s.ChangeMember(ctx, social.MemberChange{Group: id, Op: social.OpJoin, Actor: "p", Target: "p"}, 2, groupT0)
		return err
	}
	if err := join("l0"); err != nil {
		t.Fatal(err)
	}
	if err := join("l2"); err != nil {
		t.Fatal(err)
	}
	if err := join("l1"); !errors.Is(err, social.ErrLimit) {
		t.Fatalf("join past the limit = %v", err)
	}
	if err := join("l0"); err != nil {
		t.Fatalf("joining a group again at the limit = %v", err)
	}
	if _, err := s.CreateGroup(ctx, social.Group{ID: "l3", Name: "Limit 3", MaxMembers: 5, Created: groupT0}, "p", 2); !errors.Is(err, social.ErrLimit) {
		t.Fatalf("create past the limit = %v", err)
	}
	mustChange(t, s, "l2", social.OpLeave, "p", "p", "")
	if err := join("l1"); err != nil {
		t.Fatalf("join after leaving = %v", err)
	}
}

func testGroupBans(t *testing.T, s social.GroupStore) {
	mustCreate(t, s, "b", "Bans", "own", true, 0)
	mustChange(t, s, "b", social.OpJoin, "adm", "adm", social.Member)
	mustChange(t, s, "b", social.OpPromote, "own", "adm", social.Admin)
	mustChange(t, s, "b", social.OpJoin, "bad", "bad", social.Member)
	wantChangeErr(t, s, "b", social.OpBan, "bad", "adm", social.ErrGroupPermission)
	mustChange(t, s, "b", social.OpBan, "adm", "bad", social.Banned)
	if n := countOf(t, s, "b"); n != 2 {
		t.Fatalf("banned account still counted: %d", n)
	}
	wantChangeErr(t, s, "b", social.OpJoin, "bad", "bad", social.ErrGroupBanned)
	wantChangeErr(t, s, "b", social.OpLeave, "bad", "bad", social.ErrGroupBanned)
	mustChange(t, s, "b", social.OpKick, "adm", "bad", social.Banned) // a kick does not lift a ban
	mustChange(t, s, "b", social.OpBan, "adm", "stranger", social.Banned)
	wantChangeErr(t, s, "b", social.OpJoin, "stranger", "stranger", social.ErrGroupBanned)
	page, err := s.Members(context.Background(), "b", social.Banned, "", 10)
	if err != nil || len(page.Members) != 2 || page.Members[0].Account != "bad" || page.Members[1].Account != "stranger" {
		t.Fatalf("banned page = (%+v, %v)", page, err)
	}
	wantChangeErr(t, s, "b", social.OpUnban, "bad", "bad", social.ErrGroupPermission)
	mustChange(t, s, "b", social.OpUnban, "adm", "bad", "")
	mustChange(t, s, "b", social.OpJoin, "bad", "bad", social.Member)
	ms, err := s.GroupsOf(context.Background(), "stranger")
	if err != nil || len(ms) != 0 {
		t.Fatalf("GroupsOf(banned) = (%+v, %v), want none", ms, err)
	}
}

func testGroupUpdateAndDelete(t *testing.T, s social.GroupStore) {
	ctx := context.Background()
	mustCreate(t, s, "u", "Update", "own", true, 0)
	mustCreate(t, s, "o", "Other", "own", true, 0)
	mustChange(t, s, "u", social.OpJoin, "adm", "adm", social.Member)
	mustChange(t, s, "u", social.OpPromote, "own", "adm", social.Admin)
	mustChange(t, s, "u", social.OpJoin, "mem", "mem", social.Member)
	name, desc, open, limit := "Renamed", "new", false, 7
	if _, err := s.UpdateGroup(ctx, "u", "mem", social.GroupUpdate{Name: &name}); !errors.Is(err, social.ErrGroupPermission) {
		t.Fatalf("member update = %v", err)
	}
	g, err := s.UpdateGroup(ctx, "u", "adm", social.GroupUpdate{Name: &name, Description: &desc, Open: &open, MaxMembers: &limit})
	if err != nil || g.Name != "Renamed" || g.Description != "new" || g.Open || g.MaxMembers != 7 || g.Members != 3 {
		t.Fatalf("update = (%+v, %v)", g, err)
	}
	meta := json.RawMessage(`{"season":4}`)
	if g, err = s.UpdateGroup(ctx, "u", "", social.GroupUpdate{Metadata: &meta}); err != nil || string(g.Metadata) != `{"season":4}` || g.Name != "Renamed" {
		t.Fatalf("server update = (%+v, %v)", g, err)
	}
	if got, _ := s.Group(ctx, "u"); got.Name != "Renamed" || string(got.Metadata) != `{"season":4}` || got.Open {
		t.Fatalf("stored update = %+v", got)
	}
	taken := "OTHER"
	if _, err := s.UpdateGroup(ctx, "u", "own", social.GroupUpdate{Name: &taken}); !errors.Is(err, social.ErrGroupNameTaken) {
		t.Fatalf("rename to a taken name = %v", err)
	}
	recase := "RENAMED"
	if g, err := s.UpdateGroup(ctx, "u", "own", social.GroupUpdate{Name: &recase}); err != nil || g.Name != "RENAMED" {
		t.Fatalf("recase own name = (%+v, %v)", g, err)
	}
	if _, err := s.UpdateGroup(ctx, "missing", "", social.GroupUpdate{Name: &name}); !errors.Is(err, social.ErrGroupNotFound) {
		t.Fatalf("update missing = %v", err)
	}
	if err := s.DeleteGroup(ctx, "u", "adm"); !errors.Is(err, social.ErrGroupPermission) {
		t.Fatalf("admin delete = %v", err)
	}
	if err := s.DeleteGroup(ctx, "u", "own"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Group(ctx, "u"); !errors.Is(err, social.ErrGroupNotFound) {
		t.Fatalf("deleted group = %v", err)
	}
	if err := s.DeleteGroup(ctx, "u", "own"); !errors.Is(err, social.ErrGroupNotFound) {
		t.Fatalf("delete twice = %v", err)
	}
	if ms, err := s.GroupsOf(ctx, "mem"); err != nil || len(ms) != 0 {
		t.Fatalf("GroupsOf after delete = (%+v, %v)", ms, err)
	}
	mustCreate(t, s, "u2", "renamed", "mem", true, 0) // the name is free again
	if err := s.DeleteGroup(ctx, "o", ""); err != nil {
		t.Fatalf("server delete = %v", err)
	}
}

func testGroupSearchPaging(t *testing.T, s social.GroupStore) {
	ctx := context.Background()
	specs := []struct {
		id, name, lang string
		open           bool
		joiners        int
	}{
		{"s1", "Alpha", "en", true, 0},
		{"s2", "alpine", "en", true, 2},
		{"s3", "ALTO", "de", false, 0},
		{"s4", "Beta", "en", true, 4},
		{"s5", "al_x", "en", true, 0},
		{"s6", "al%y", "en", true, 0},
		{"s7", "Älv", "sv", true, 0},
	}
	for _, sp := range specs {
		if _, err := s.CreateGroup(ctx, social.Group{ID: sp.id, Name: sp.name, Lang: sp.lang, Open: sp.open, MaxMembers: 10, Created: groupT0}, "own-"+sp.id, 0); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < sp.joiners; i++ {
			a := fmt.Sprintf("%s-j%d", sp.id, i)
			mustChange(t, s, sp.id, social.OpJoin, a, a, social.Member)
		}
	}
	names := func(f social.GroupFilter, limit int) []string {
		t.Helper()
		var out []string
		cursor := ""
		for pages := 0; ; pages++ {
			page, err := s.ListGroups(ctx, f, cursor, limit)
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Groups) > limit || pages > 20 {
				t.Fatalf("page of %d over limit %d", len(page.Groups), limit)
			}
			for _, g := range page.Groups {
				out = append(out, g.ID)
			}
			if page.Next == "" {
				return out
			}
			cursor = page.Next
		}
	}
	check := func(label string, got []string, want ...string) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
	yes, no := true, false
	check("all", names(social.GroupFilter{}, 2), "s6", "s5", "s1", "s2", "s3", "s4", "s7")
	check("prefix al", names(social.GroupFilter{NamePrefix: "AL"}, 2), "s6", "s5", "s1", "s2", "s3")
	check("prefix alp", names(social.GroupFilter{NamePrefix: "alp"}, 1), "s1", "s2")
	check("prefix with _", names(social.GroupFilter{NamePrefix: "al_"}, 5), "s5")
	check("prefix with %", names(social.GroupFilter{NamePrefix: "al%"}, 5), "s6")
	check("prefix folded", names(social.GroupFilter{NamePrefix: "äL"}, 5), "s7")
	check("lang", names(social.GroupFilter{Lang: "de"}, 5), "s3")
	check("closed", names(social.GroupFilter{Open: &no}, 5), "s3")
	check("open en", names(social.GroupFilter{Open: &yes, Lang: "en"}, 3), "s6", "s5", "s1", "s2", "s4")
	check("min members", names(social.GroupFilter{MinMembers: 3}, 5), "s2", "s4")
	check("member range", names(social.GroupFilter{MinMembers: 2, MaxMembers: 4}, 5), "s2")
	check("max members", names(social.GroupFilter{MaxMembers: 1, NamePrefix: "b"}, 5))
	if _, err := s.ListGroups(ctx, social.GroupFilter{}, "", 0); !errors.Is(err, social.ErrInvalidQuery) {
		t.Fatalf("limit 0 = %v", err)
	}
	if _, err := s.ListGroups(ctx, social.GroupFilter{}, "", social.MaxGroupPageLimit+1); !errors.Is(err, social.ErrInvalidQuery) {
		t.Fatalf("limit over max = %v", err)
	}
}

func testGroupMembersPaging(t *testing.T, s social.GroupStore) {
	ctx := context.Background()
	mustCreate(t, s, "m", "Members", "m-own", false, 0)
	mustCreate(t, s, "n", "Next", "m-own", true, 0)
	var want []string
	for i := 0; i < 7; i++ {
		a := fmt.Sprintf("m-%02d", i)
		mustChange(t, s, "m", social.OpJoin, a, a, social.Requested)
		if i%2 == 0 {
			mustChange(t, s, "m", social.OpAccept, "m-own", a, social.Member)
			want = append(want, a)
		}
	}
	want = append(want, "m-own")
	var got []string
	cursor := ""
	for {
		page, err := s.Members(ctx, "m", "", cursor, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page.Members {
			got = append(got, m.Account)
			if !m.Updated.Equal(groupT0) {
				t.Fatalf("member %s updated %v", m.Account, m.Updated)
			}
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
	page, err := s.Members(ctx, "m", social.Requested, "", 10)
	if err != nil || len(page.Members) != 3 || page.Members[0].Account != "m-01" || page.Members[0].Role != social.Requested {
		t.Fatalf("requests = (%+v, %v)", page, err)
	}
	mustChange(t, s, "n", social.OpJoin, "m-01", "m-01", social.Member)
	ms, err := s.GroupsOf(ctx, "m-01")
	if err != nil || len(ms) != 2 || ms[0].Group.ID != "m" || ms[0].Role != social.Requested || ms[1].Group.ID != "n" || ms[1].Role != social.Member || ms[1].Group.Members != 2 {
		t.Fatalf("GroupsOf = (%+v, %v)", ms, err)
	}
	if _, err := s.Members(ctx, "m", "bogus", "", 10); !errors.Is(err, social.ErrInvalidQuery) {
		t.Fatalf("bogus role = %v", err)
	}
}

func testGroupConcurrentOwnerLeaves(t *testing.T, s social.GroupStore) {
	ctx := context.Background()
	for round := 0; round < 10; round++ {
		id := fmt.Sprintf("co%d", round)
		mustCreate(t, s, id, "Owners "+id, "a", true, 0)
		mustChange(t, s, id, social.OpJoin, "b", "b", social.Member)
		mustChange(t, s, id, social.OpPromote, "", "b", social.Admin)
		mustChange(t, s, id, social.OpPromote, "a", "b", social.Owner)
		var wg sync.WaitGroup
		var left, refused atomic.Int32
		start := make(chan struct{})
		for _, acct := range []string{"a", "b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, _, err := s.ChangeMember(ctx, social.MemberChange{Group: id, Op: social.OpLeave, Actor: acct, Target: acct}, 0, groupT0)
				switch {
				case err == nil:
					left.Add(1)
				case errors.Is(err, social.ErrLastOwner):
					refused.Add(1)
				default:
					t.Errorf("leave %s: %v", acct, err)
				}
			}()
		}
		close(start)
		wg.Wait()
		if left.Load() != 1 || refused.Load() != 1 {
			t.Fatalf("round %d: left=%d refused=%d, want 1 and 1", round, left.Load(), refused.Load())
		}
		page, err := s.Members(ctx, id, social.Owner, "", 10)
		if err != nil || len(page.Members) != 1 || countOf(t, s, id) != 1 {
			t.Fatalf("round %d owners = (%+v, %v)", round, page, err)
		}
	}
}

func testGroupConcurrentJoins(t *testing.T, s social.GroupStore) {
	ctx := context.Background()
	mustCreate(t, s, "cj", "Crowd", "own", true, 5)
	var wg sync.WaitGroup
	var joined, full atomic.Int32
	start := make(chan struct{})
	for i := 0; i < 12; i++ {
		acct := fmt.Sprintf("cj-%02d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := s.ChangeMember(ctx, social.MemberChange{Group: "cj", Op: social.OpJoin, Actor: acct, Target: acct}, 0, groupT0)
			switch {
			case err == nil:
				joined.Add(1)
			case errors.Is(err, social.ErrGroupFull):
				full.Add(1)
			default:
				t.Errorf("join %s: %v", acct, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if joined.Load() != 4 || full.Load() != 8 || countOf(t, s, "cj") != 5 {
		t.Fatalf("joined=%d full=%d members=%d, want 4, 8 and 5", joined.Load(), full.Load(), countOf(t, s, "cj"))
	}

	// One account joining many groups at once never passes its limit.
	for i := 0; i < 6; i++ {
		mustCreate(t, s, fmt.Sprintf("cl%d", i), fmt.Sprintf("Limit %d", i), "own", true, 0)
	}
	var ok atomic.Int32
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("cl%d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := s.ChangeMember(ctx, social.MemberChange{Group: id, Op: social.OpJoin, Actor: "solo", Target: "solo"}, 3, groupT0)
			if err == nil {
				ok.Add(1)
			} else if !errors.Is(err, social.ErrLimit) {
				t.Errorf("join %s: %v", id, err)
			}
		}()
	}
	wg.Wait()
	if ms, err := s.GroupsOf(ctx, "solo"); ok.Load() != 3 || err != nil || len(ms) != 3 {
		t.Fatalf("joined %d groups, GroupsOf = (%d, %v), want 3", ok.Load(), len(ms), err)
	}
}
