package social_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

type eventLog struct {
	mu  sync.Mutex
	evs []social.Event
}

func (l *eventLog) NotifySocialEvent(_ context.Context, ev social.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.evs = append(l.evs, ev)
}

func (l *eventLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, ev := range l.evs {
		out = append(out, fmt.Sprintf("%s %s<-%s %s", ev.Kind, ev.To, ev.From, ev.Role))
	}
	l.evs = nil
	return out
}

func newGroupService(t *testing.T, cfg social.Config, opts social.Options) *social.Service {
	t.Helper()
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC) }
	}
	svc, err := social.New(cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestServiceGroupFieldRules(t *testing.T) {
	ctx := context.Background()
	cfg := social.DefaultConfig()
	cfg.DefaultMaxMembers = 20
	svc := newGroupService(t, cfg, social.Options{GroupNameFilter: func(name string) error {
		if strings.Contains(strings.ToLower(name), "rude") {
			return errors.New("name refused")
		}
		return nil
	}})
	g, err := svc.CreateGroup(ctx, "ana", social.GroupSpec{Name: "  Night Owls ", Lang: "pt-br", AvatarURL: "https://example.com/owl.png"})
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "Night Owls" || g.Lang != "pt-BR" || g.MaxMembers != 20 || g.Members != 1 || !social.ValidGroupID(g.ID) || !g.Created.Equal(time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("created %+v", g)
	}
	invalid := []social.GroupSpec{
		{Name: "ab"},
		{Name: strings.Repeat("x", 33)},
		{Name: "bad\x01name"},
		{Name: "Rude Club"},
		{Name: "Fine", Description: strings.Repeat("d", social.MaxGroupDescriptionLength+1)},
		{Name: "Fine", AvatarURL: "javascript:alert(1)"},
		{Name: "Fine", AvatarURL: "https:///nohost"},
		{Name: "Fine", Lang: "not a tag"},
		{Name: "Fine", MaxMembers: 21},
		{Name: "Fine", MaxMembers: -1},
	}
	for _, spec := range invalid {
		if _, err := svc.CreateGroup(ctx, "ana", spec); !errors.Is(err, social.ErrInvalidGroup) {
			t.Fatalf("CreateGroup(%+v) = %v, want ErrInvalidGroup", spec, err)
		}
	}
	if _, err := svc.CreateGroup(ctx, "ben", social.GroupSpec{Name: "NIGHT OWLS"}); !errors.Is(err, social.ErrGroupNameTaken) {
		t.Fatalf("case-folded duplicate = %v", err)
	}
	if _, err := svc.CreateGroup(ctx, "ben", social.GroupSpec{Name: "Meta", Metadata: json.RawMessage(`{}`)}); !errors.Is(err, social.ErrGroupPermission) {
		t.Fatalf("player metadata = %v", err)
	}
	big, err := svc.CreateGroup(social.AsServer(ctx), "ben", social.GroupSpec{Name: "Big", MaxMembers: 500, Metadata: json.RawMessage(`{"season":1}`)})
	if err != nil || big.MaxMembers != 500 || string(big.Metadata) != `{"season":1}` {
		t.Fatalf("server create = (%+v, %v)", big, err)
	}
	if _, err := svc.CreateGroup(social.AsServer(ctx), "ben", social.GroupSpec{Name: "Broken", Metadata: json.RawMessage(`{`)}); !errors.Is(err, social.ErrInvalidGroup) {
		t.Fatalf("invalid metadata = %v", err)
	}

	// A player may edit a group whose limit server code raised, as long as it leaves the limit alone.
	desc := "updated"
	if g, err := svc.UpdateGroup(ctx, "ben", big.ID, social.GroupUpdate{Description: &desc}); err != nil || g.MaxMembers != 500 || g.Description != "updated" {
		t.Fatalf("player edit of a server limit = (%+v, %v)", g, err)
	}
	raised := 400
	if _, err := svc.UpdateGroup(ctx, "ben", big.ID, social.GroupUpdate{MaxMembers: &raised}); !errors.Is(err, social.ErrInvalidGroup) {
		t.Fatalf("player raises limit = %v", err)
	}
	meta := json.RawMessage(`{"season":2}`)
	if _, err := svc.UpdateGroup(ctx, "ben", big.ID, social.GroupUpdate{Metadata: &meta}); !errors.Is(err, social.ErrGroupPermission) {
		t.Fatalf("player metadata update = %v", err)
	}
	lang := "EN-gb"
	if g, err := svc.UpdateGroup(social.AsServer(ctx), "", big.ID, social.GroupUpdate{Metadata: &meta, Lang: &lang}); err != nil || string(g.Metadata) != `{"season":2}` || g.Lang != "en-GB" {
		t.Fatalf("server update = (%+v, %v)", g, err)
	}
	page, err := svc.ListGroups(ctx, social.GroupFilter{Lang: "en-gb"}, "", 0)
	if err != nil || len(page.Groups) != 1 || page.Groups[0].ID != big.ID {
		t.Fatalf("list by canonical lang = (%+v, %v)", page, err)
	}
	if _, err := svc.Join(ctx, "nope!", "ana"); !errors.Is(err, social.ErrGroupNotFound) {
		t.Fatalf("join malformed id = %v", err)
	}
	if _, err := svc.Join(ctx, g.ID, ""); !errors.Is(err, social.ErrInvalidAccount) {
		t.Fatalf("join empty account = %v", err)
	}
}

func TestServiceGroupLimitsNotificationsAndChat(t *testing.T) {
	ctx := context.Background()
	cfg := social.DefaultConfig()
	cfg.MaxGroupsPerAccount = 2
	log := &eventLog{}
	chat := social.NewChat()
	svc := newGroupService(t, cfg, social.Options{Notifier: log, Chat: chat})
	g, err := svc.CreateGroup(ctx, "own", social.GroupSpec{Name: "Closed Club"})
	if err != nil {
		t.Fatal(err)
	}
	ch := social.ChannelID(social.GroupChannel, g.ID, "")
	if _, err := svc.Join(ctx, g.ID, "adm"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Accept(ctx, g.ID, "own", "adm"); err != nil {
		t.Fatal(err)
	}
	if r, err := svc.Promote(ctx, g.ID, "own", "adm"); err != nil || r != social.Admin {
		t.Fatalf("promote = (%q, %v)", r, err)
	}
	log.take()
	if r, err := svc.Join(ctx, g.ID, "cid"); err != nil || r != social.Requested {
		t.Fatalf("join closed = (%q, %v)", r, err)
	}
	if got, want := log.take(), []string{"group_join_requested own<-cid requested", "group_join_requested adm<-cid requested"}; !slices.Equal(got, want) {
		t.Fatalf("request events = %v, want %v", got, want)
	}
	if _, err := svc.Join(ctx, g.ID, "cid"); err != nil {
		t.Fatal(err)
	}
	if got := log.take(); len(got) != 0 {
		t.Fatalf("repeated request notified again: %v", got)
	}
	if slices.Contains(chat.Members(ch), "cid") {
		t.Fatal("a request joined the group channel")
	}
	if _, err := svc.Accept(ctx, g.ID, "adm", "cid"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Promote(ctx, g.ID, "own", "cid"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Demote(ctx, g.ID, "own", "cid"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Kick(ctx, g.ID, "adm", "cid"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Ban(social.AsServer(ctx), g.ID, "", "cid"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"group_join_accepted cid<-adm member",
		"group_role_changed cid<-own admin",
		"group_role_changed cid<-own member",
		"group_kicked cid<-adm ",
		"group_banned cid<- banned",
	}
	if got := log.take(); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if got := chat.Members(ch); !slices.Equal(got, []string{"adm", "own"}) {
		t.Fatalf("channel members = %v", got)
	}
	if _, err := chat.Send(ch, "adm", json.RawMessage(`"hi"`)); err != nil {
		t.Fatalf("member cannot chat: %v", err)
	}

	// MaxGroupsPerAccount counts requests too.
	if _, err := svc.CreateGroup(ctx, "own", social.GroupSpec{Name: "Second"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateGroup(ctx, "own", social.GroupSpec{Name: "Third"}); !errors.Is(err, social.ErrLimit) {
		t.Fatalf("create past the limit = %v", err)
	}
	ms, err := svc.GroupsOf(ctx, "own")
	if err != nil || len(ms) != 2 {
		t.Fatalf("GroupsOf = (%+v, %v)", ms, err)
	}

	if err := svc.DeleteGroup(ctx, "adm", g.ID); !errors.Is(err, social.ErrGroupPermission) {
		t.Fatalf("admin delete = %v", err)
	}
	if err := svc.DeleteGroup(ctx, "own", g.ID); err != nil {
		t.Fatal(err)
	}
	if got := chat.Members(ch); len(got) != 0 {
		t.Fatalf("channel of a deleted group keeps %v", got)
	}
}

// interleavedGroups runs after once, the first time a join commits, before the Service syncs the join to the chat channel.
type interleavedGroups struct {
	*social.MemoryGroupStore
	after func()
}

func (g *interleavedGroups) ChangeMember(ctx context.Context, ch social.MemberChange, maxGroupsPerAccount int, now time.Time) (social.Role, social.Role, error) {
	before, after, err := g.MemoryGroupStore.ChangeMember(ctx, ch, maxGroupsPerAccount, now)
	if hook := g.after; ch.Op == social.OpJoin && hook != nil {
		g.after = nil
		hook()
	}
	return before, after, err
}

// TestServiceGroupChatFollowsLastCommit checks that a kick committed after a join, but synced to the chat before it, leaves the kicked account out of the group channel.
func TestServiceGroupChatFollowsLastCommit(t *testing.T) {
	ctx := context.Background()
	groups := &interleavedGroups{MemoryGroupStore: social.NewMemoryGroupStore()}
	chat := social.NewChat()
	svc := newGroupService(t, social.DefaultConfig(), social.Options{Groups: groups, Chat: chat})
	g, err := svc.CreateGroup(ctx, "own", social.GroupSpec{Name: "Open Club", Open: true})
	if err != nil {
		t.Fatal(err)
	}
	groups.after = func() {
		if _, err := svc.Kick(ctx, g.ID, "own", "cid"); err != nil {
			t.Error(err)
		}
	}
	if r, err := svc.Join(ctx, g.ID, "cid"); err != nil || r != social.Member {
		t.Fatalf("join = (%q, %v)", r, err)
	}
	if _, ok, _ := svc.Member(ctx, g.ID, "cid"); ok {
		t.Fatal("kick did not remove cid")
	}
	ch := social.ChannelID(social.GroupChannel, g.ID, "")
	if got := chat.Members(ch); !slices.Equal(got, []string{"own"}) {
		t.Fatalf("channel members = %v, want [own]", got)
	}
	if _, err := chat.Send(ch, "cid", json.RawMessage(`"hi"`)); err == nil {
		t.Fatal("a kicked account can still send to the group channel")
	}
}

// TestServiceUsesStoreAsGroupStore checks that a Store that is also a GroupStore holds the groups.
func TestServiceUsesStoreAsGroupStore(t *testing.T) {
	type both struct {
		*social.MemoryStore
		*social.MemoryGroupStore
	}
	groups := social.NewMemoryGroupStore()
	svc := newGroupService(t, social.DefaultConfig(), social.Options{Store: both{social.NewMemoryStore(), groups}})
	g, err := svc.CreateGroup(context.Background(), "ana", social.GroupSpec{Name: "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := groups.Group(context.Background(), g.ID); err != nil {
		t.Fatalf("group not in the store's group store: %v", err)
	}
}

func groupHandler(t *testing.T, svcOpts social.Options) (http.Handler, func(account string) string) {
	t.Helper()
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	signer, err := authtoken.NewSigner(testSigningKey(11), "https://accounts.example.com", "game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	signer.Now = func() time.Time { return now }
	verifier, err := authtoken.NewVerifierFor(signer.KeySet(), social.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	verifier.Now = signer.Now
	cfg := social.DefaultConfig()
	cfg.AllowedOrigins = []string{"https://play.example.com"}
	svcOpts.Tokens = verifier
	svcOpts.Now = signer.Now
	svc := newGroupService(t, cfg, svcOpts)
	return svc.Handler(), func(account string) string {
		tok, _, err := signer.IssueFor(account, social.DefaultAudience)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func TestHTTPGroups(t *testing.T) {
	runHTTPGroups(t, social.NewMemoryGroupStore())
}

func runHTTPGroups(t *testing.T, store social.GroupStore) {
	h, token := groupHandler(t, social.Options{Groups: store})
	own, adm, mem, req := token("own"), token("adm"), token("mem"), token("req")
	expect := func(rec *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if rec.Code != status || (code != "" && !strings.Contains(rec.Body.String(), `"`+code+`"`)) {
			t.Fatalf("status %d %s, want %d %s", rec.Code, rec.Body.String(), status, code)
		}
	}

	rec := doJSON(t, h, http.MethodPost, "/v1/groups", own, `{"name":"Owls","lang":"en","open":false,"maxMembers":3}`)
	expect(rec, http.StatusCreated, "")
	g := decode[social.Group](t, rec)
	base := "/v1/groups/" + g.ID
	expect(doJSON(t, h, http.MethodPost, "/v1/groups", own, `{"name":"owls"}`), http.StatusConflict, "name_taken")
	expect(doJSON(t, h, http.MethodPost, "/v1/groups", own, `{"name":"Meta","metadata":{}}`), http.StatusBadRequest, "bad_request")
	expect(doJSON(t, h, http.MethodPost, "/v1/groups", own, `{"name":"x"}`), http.StatusBadRequest, "invalid_group")
	expect(doJSON(t, h, http.MethodPost, "/v1/groups", "", `{"name":"Anon"}`), http.StatusUnauthorized, "invalid_token")

	for _, tok := range []string{adm, mem, req} {
		rec := doJSON(t, h, http.MethodPost, base+"/join", tok, "")
		expect(rec, http.StatusOK, "requested")
	}
	// Only owners and admins see requests.
	expect(doJSON(t, h, http.MethodGet, base+"/members?role=requested", req, ""), http.StatusForbidden, "forbidden")
	expect(doJSON(t, h, http.MethodGet, "/v1/groups/missing/members?role=requested", req, ""), http.StatusNotFound, "group_not_found")
	page := decode[social.MemberPage](t, doJSON(t, h, http.MethodGet, base+"/members?role=requested&limit=2", own, ""))
	if len(page.Members) != 2 || page.Members[0].Account != "adm" || page.Next != "mem" {
		t.Fatalf("requests page = %+v", page)
	}
	expect(doJSON(t, h, http.MethodPost, base+"/members/adm/accept", mem, ""), http.StatusForbidden, "forbidden")
	expect(doJSON(t, h, http.MethodPost, base+"/members/adm/accept", own, ""), http.StatusOK, "member")
	expect(doJSON(t, h, http.MethodPost, base+"/members/mem/accept", own, ""), http.StatusOK, "member")
	expect(doJSON(t, h, http.MethodPost, base+"/members/req/accept", own, ""), http.StatusConflict, "group_full")
	expect(doJSON(t, h, http.MethodPost, base+"/members/adm/promote", own, ""), http.StatusOK, "admin")

	// A member cannot kick; an admin cannot demote or kick an owner.
	expect(doJSON(t, h, http.MethodPost, base+"/members/adm/kick", mem, ""), http.StatusForbidden, "forbidden")
	expect(doJSON(t, h, http.MethodPost, base+"/members/own/demote", adm, ""), http.StatusForbidden, "forbidden")
	expect(doJSON(t, h, http.MethodPost, base+"/members/own/kick", adm, ""), http.StatusForbidden, "forbidden")
	expect(doJSON(t, h, http.MethodPost, base+"/leave", own, ""), http.StatusConflict, "last_owner")
	expect(doJSON(t, h, http.MethodPost, base+"/members/req/promote", own, ""), http.StatusConflict, "not_member")
	expect(doJSON(t, h, http.MethodPost, base+"/members/mem/frobnicate", own, ""), http.StatusNotFound, "not_found")

	expect(doJSON(t, h, http.MethodPost, base+"/members/mem/ban", adm, ""), http.StatusOK, "banned")
	expect(doJSON(t, h, http.MethodPost, base+"/join", mem, ""), http.StatusForbidden, "banned")
	expect(doJSON(t, h, http.MethodPost, base+"/members/mem/unban", adm, ""), http.StatusOK, "")
	expect(doJSON(t, h, http.MethodPost, base+"/members/req/kick", adm, ""), http.StatusOK, "")

	expect(doJSON(t, h, http.MethodPatch, base, mem, `{"description":"x"}`), http.StatusForbidden, "forbidden")
	expect(doJSON(t, h, http.MethodPatch, base, adm, `{"metadata":{}}`), http.StatusBadRequest, "bad_request")
	rec = doJSON(t, h, http.MethodPatch, base, adm, `{"description":"We fly at night","open":true}`)
	expect(rec, http.StatusOK, "")
	if got := decode[social.Group](t, rec); got.Description != "We fly at night" || !got.Open || got.Members != 2 {
		t.Fatalf("patched %+v", got)
	}
	expect(doJSON(t, h, http.MethodPost, base+"/join", req, ""), http.StatusOK, "member")

	list := decode[social.GroupPage](t, doJSON(t, h, http.MethodGet, "/v1/groups?prefix=OW&lang=en&open=true&minMembers=3", mem, ""))
	if len(list.Groups) != 1 || list.Groups[0].ID != g.ID || list.Groups[0].Members != 3 {
		t.Fatalf("search = %+v", list)
	}
	for _, q := range []string{"open=maybe", "minMembers=-1", "limit=0", "limit=101", "lang=%21%21", "cursor=%FF"} {
		expect(doJSON(t, h, http.MethodGet, "/v1/groups?"+q, mem, ""), http.StatusBadRequest, "bad_request")
	}
	mine := decode[struct {
		Groups []social.Membership `json:"groups"`
	}](t, doJSON(t, h, http.MethodGet, "/v1/groups/mine", adm, ""))
	if len(mine.Groups) != 1 || mine.Groups[0].Role != social.Admin || mine.Groups[0].Group.ID != g.ID {
		t.Fatalf("mine = %+v", mine)
	}
	expect(doJSON(t, h, http.MethodGet, base, mem, ""), http.StatusOK, g.ID)
	expect(doJSON(t, h, http.MethodDelete, base, adm, ""), http.StatusForbidden, "forbidden")
	expect(doJSON(t, h, http.MethodDelete, base, own, ""), http.StatusOK, "deleted")
	expect(doJSON(t, h, http.MethodGet, base, own, ""), http.StatusNotFound, "group_not_found")

	req2 := httptest.NewRequest(http.MethodOptions, base, nil)
	req2.Header.Set("Origin", "https://play.example.com")
	req2.Header.Set("Access-Control-Request-Method", http.MethodPatch)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req2)
	if rec.Code != http.StatusNoContent || !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), http.MethodPatch) {
		t.Fatalf("PATCH preflight = %d %v", rec.Code, rec.Header())
	}
}
