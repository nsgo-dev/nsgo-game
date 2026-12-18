package sqlstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

const groupColumns = `id, name, description, avatar_url, lang, is_open, max_members, member_count, metadata, created_at`

// belongsRoles is the SQL list of the roles MaxMembers counts.
const belongsRoles = `('owner', 'admin', 'member')`

// groupRoles is the SQL list of the roles the per-account group limit counts.
const groupRoles = `('owner', 'admin', 'member', 'requested')`

func groupLockKey(id string) int64 {
	sum := sha256.Sum256([]byte("nsgo-social-group-lock-v1:" + id))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

func groupAccountLockKey(account string) int64 {
	sum := sha256.Sum256([]byte("nsgo-social-group-account-lock-v1:" + account))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanGroup(r rowScanner, extra ...any) (social.Group, error) {
	var g social.Group
	var open int
	var metadata string
	var created int64
	dest := append([]any{&g.ID, &g.Name, &g.Description, &g.AvatarURL, &g.Lang, &open, &g.MaxMembers, &g.Members, &metadata, &created}, extra...)
	if err := r.Scan(dest...); err != nil {
		return social.Group{}, err
	}
	g.Open = open != 0
	if metadata != "" {
		g.Metadata = json.RawMessage(metadata)
	}
	g.Created = time.UnixMilli(created).UTC()
	return g, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CreateGroup stores g with owner as its only owner.
func (s *Store) CreateGroup(ctx context.Context, g social.Group, owner string, maxGroupsPerAccount int) (social.Group, error) {
	if !social.ValidGroupID(g.ID) || !validAccount(owner) {
		return social.Group{}, social.ErrInvalidGroup
	}
	g.Created = normalizeTime(g.Created)
	g.Members = 1
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return social.Group{}, s.wrap("create group", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.lockKeys(ctx, tx, []int64{groupAccountLockKey(owner)}); err != nil {
		return social.Group{}, s.wrap("create group", err)
	}
	if maxGroupsPerAccount > 0 {
		n, err := s.countGroupsTx(ctx, tx, owner)
		if err != nil {
			return social.Group{}, s.wrap("create group", err)
		}
		if n >= maxGroupsPerAccount {
			return social.Group{}, social.ErrLimit
		}
	}
	var taken int
	err = tx.QueryRowContext(ctx, s.q(`SELECT 1 FROM social_groups WHERE name_key = ? OR id = ?`), social.GroupNameKey(g.Name), g.ID).Scan(&taken)
	if err == nil {
		return social.Group{}, social.ErrGroupNameTaken
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return social.Group{}, s.wrap("create group", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO social_groups (`+groupColumns+`, name_key) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		g.ID, g.Name, g.Description, g.AvatarURL, g.Lang, boolInt(g.Open), g.MaxMembers, g.Members, string(g.Metadata), g.Created.UnixMilli(), social.GroupNameKey(g.Name)); err != nil {
		if s.d.IsUnique(err) {
			return social.Group{}, social.ErrGroupNameTaken
		}
		return social.Group{}, s.wrap("create group", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO social_group_members (group_id, account, role, updated_at) VALUES (?, ?, ?, ?)`), g.ID, owner, string(social.Owner), g.Created.UnixMilli()); err != nil {
		return social.Group{}, s.wrap("create group", err)
	}
	if err := tx.Commit(); err != nil {
		if s.d.IsUnique(err) {
			return social.Group{}, social.ErrGroupNameTaken
		}
		return social.Group{}, s.wrap("create group", err)
	}
	return g, nil
}

// UpdateGroup applies u to group id for one of its owners or admins, or for server code.
func (s *Store) UpdateGroup(ctx context.Context, id, actor string, u social.GroupUpdate) (social.Group, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return social.Group{}, s.wrap("update group", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.lockKeys(ctx, tx, []int64{groupLockKey(id)}); err != nil {
		return social.Group{}, s.wrap("update group", err)
	}
	g, err := scanGroup(tx.QueryRowContext(ctx, s.q(`SELECT `+groupColumns+` FROM social_groups WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return social.Group{}, social.ErrGroupNotFound
	}
	if err != nil {
		return social.Group{}, s.wrap("update group", err)
	}
	if actor != "" {
		role, err := s.roleTx(ctx, tx, id, actor)
		if err != nil {
			return social.Group{}, s.wrap("update group", err)
		}
		if role != social.Owner && role != social.Admin {
			return social.Group{}, social.ErrGroupPermission
		}
	}
	next := social.ApplyGroupUpdate(g, u)
	if newKey := social.GroupNameKey(next.Name); newKey != social.GroupNameKey(g.Name) {
		var taken int
		err := tx.QueryRowContext(ctx, s.q(`SELECT 1 FROM social_groups WHERE name_key = ?`), newKey).Scan(&taken)
		if err == nil {
			return social.Group{}, social.ErrGroupNameTaken
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return social.Group{}, s.wrap("update group", err)
		}
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE social_groups SET name = ?, name_key = ?, description = ?, avatar_url = ?, lang = ?, is_open = ?, max_members = ?, metadata = ? WHERE id = ?`),
		next.Name, social.GroupNameKey(next.Name), next.Description, next.AvatarURL, next.Lang, boolInt(next.Open), next.MaxMembers, string(next.Metadata), id); err != nil {
		if s.d.IsUnique(err) {
			return social.Group{}, social.ErrGroupNameTaken
		}
		return social.Group{}, s.wrap("update group", err)
	}
	if err := tx.Commit(); err != nil {
		if s.d.IsUnique(err) {
			return social.Group{}, social.ErrGroupNameTaken
		}
		return social.Group{}, s.wrap("update group", err)
	}
	if len(next.Metadata) == 0 {
		next.Metadata = nil
	}
	return next, nil
}

// DeleteGroup removes group id and everything in it for one of its owners, or for server code.
func (s *Store) DeleteGroup(ctx context.Context, id, actor string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("delete group", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.lockKeys(ctx, tx, []int64{groupLockKey(id)}); err != nil {
		return s.wrap("delete group", err)
	}
	var one int
	err = tx.QueryRowContext(ctx, s.q(`SELECT 1 FROM social_groups WHERE id = ?`), id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return social.ErrGroupNotFound
	}
	if err != nil {
		return s.wrap("delete group", err)
	}
	if actor != "" {
		role, err := s.roleTx(ctx, tx, id, actor)
		if err != nil {
			return s.wrap("delete group", err)
		}
		if role != social.Owner {
			return social.ErrGroupPermission
		}
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM social_group_members WHERE group_id = ?`), id); err != nil {
		return s.wrap("delete group", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM social_groups WHERE id = ?`), id); err != nil {
		return s.wrap("delete group", err)
	}
	if err := tx.Commit(); err != nil {
		return s.wrap("delete group", err)
	}
	return nil
}

// Group returns group id.
func (s *Store) Group(ctx context.Context, id string) (social.Group, error) {
	g, err := scanGroup(s.db.QueryRowContext(ctx, s.q(`SELECT `+groupColumns+` FROM social_groups WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return social.Group{}, social.ErrGroupNotFound
	}
	if err != nil {
		return social.Group{}, s.wrap("group", err)
	}
	return g, nil
}

// ChangeMember applies ch through social.DecideMember in one transaction.
func (s *Store) ChangeMember(ctx context.Context, ch social.MemberChange, maxGroupsPerAccount int, now time.Time) (social.Role, social.Role, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", s.wrap("change member", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.lockKeys(ctx, tx, []int64{groupLockKey(ch.Group), groupAccountLockKey(ch.Target)}); err != nil {
		return "", "", s.wrap("change member", err)
	}
	st := social.MemberState{MaxGroupsPerAccount: maxGroupsPerAccount}
	var open int
	err = tx.QueryRowContext(ctx, s.q(`SELECT is_open, max_members, member_count FROM social_groups WHERE id = ?`), ch.Group).Scan(&open, &st.MaxMembers, &st.Members)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", social.ErrGroupNotFound
	}
	if err != nil {
		return "", "", s.wrap("change member", err)
	}
	st.Open = open != 0
	if err := tx.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM social_group_members WHERE group_id = ? AND role = ?`), ch.Group, string(social.Owner)).Scan(&st.Owners); err != nil {
		return "", "", s.wrap("change member", err)
	}
	if st.Target, err = s.roleTx(ctx, tx, ch.Group, ch.Target); err != nil {
		return "", "", s.wrap("change member", err)
	}
	if ch.Actor != "" {
		if st.Actor, err = s.roleTx(ctx, tx, ch.Group, ch.Actor); err != nil {
			return "", "", s.wrap("change member", err)
		}
	}
	if st.TargetGroups, err = s.countGroupsTx(ctx, tx, ch.Target); err != nil {
		return "", "", s.wrap("change member", err)
	}
	role, err := social.DecideMember(ch, st)
	if err != nil || role == st.Target {
		return st.Target, st.Target, err
	}
	if role == "" {
		_, err = tx.ExecContext(ctx, s.q(`DELETE FROM social_group_members WHERE group_id = ? AND account = ?`), ch.Group, ch.Target)
	} else {
		_, err = tx.ExecContext(ctx, s.q(`INSERT INTO social_group_members (group_id, account, role, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT (group_id, account) DO UPDATE SET role = excluded.role, updated_at = excluded.updated_at`),
			ch.Group, ch.Target, string(role), normalizeTime(now).UnixMilli())
	}
	if err != nil {
		return "", "", s.wrap("change member", err)
	}
	delta := 0
	if st.Target.Belongs() {
		delta--
	}
	if role.Belongs() {
		delta++
	}
	if delta != 0 {
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE social_groups SET member_count = member_count + ? WHERE id = ?`), delta, ch.Group); err != nil {
			return "", "", s.wrap("change member", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return "", "", s.wrap("change member", err)
	}
	return st.Target, role, nil
}

// Member returns account's role in group id.
func (s *Store) Member(ctx context.Context, id, account string) (social.GroupMember, bool, error) {
	var role string
	var ms int64
	err := s.db.QueryRowContext(ctx, s.q(`SELECT role, updated_at FROM social_group_members WHERE group_id = ? AND account = ?`), id, account).Scan(&role, &ms)
	if errors.Is(err, sql.ErrNoRows) {
		return social.GroupMember{}, false, nil
	}
	if err != nil {
		return social.GroupMember{}, false, s.wrap("member", err)
	}
	return social.GroupMember{Account: account, Role: social.Role(role), Updated: time.UnixMilli(ms).UTC()}, true, nil
}

// Members returns a page of group id's accounts holding role, ordered by account in byte order.
func (s *Store) Members(ctx context.Context, id string, role social.Role, cursor string, limit int) (social.MemberPage, error) {
	if limit < 1 || limit > social.MaxGroupPageLimit || (role != "" && !role.Valid()) {
		return social.MemberPage{}, social.ErrInvalidQuery
	}
	var one int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT 1 FROM social_groups WHERE id = ?`), id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return social.MemberPage{}, social.ErrGroupNotFound
	}
	if err != nil {
		return social.MemberPage{}, s.wrap("members", err)
	}
	var b strings.Builder
	args := []any{id}
	b.WriteString(`SELECT account, role, updated_at FROM social_group_members WHERE group_id = ?`)
	if role == "" {
		b.WriteString(` AND role IN ` + belongsRoles)
	} else {
		b.WriteString(` AND role = ?`)
		args = append(args, string(role))
	}
	if cursor != "" {
		b.WriteString(` AND account` + s.d.Collate + ` > ?`)
		args = append(args, cursor)
	}
	b.WriteString(` ORDER BY account` + s.d.Collate + ` ASC LIMIT ?`)
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, s.q(b.String()), args...)
	if err != nil {
		return social.MemberPage{}, s.wrap("members", err)
	}
	defer func() { _ = rows.Close() }()
	members := []social.GroupMember{}
	for rows.Next() {
		var m social.GroupMember
		var r string
		var ms int64
		if err := rows.Scan(&m.Account, &r, &ms); err != nil {
			return social.MemberPage{}, s.wrap("members", err)
		}
		m.Role = social.Role(r)
		m.Updated = time.UnixMilli(ms).UTC()
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return social.MemberPage{}, s.wrap("members", err)
	}
	page := social.MemberPage{Members: members}
	if len(members) > limit {
		page.Members = members[:limit]
		page.Next = members[limit-1].Account
	}
	return page, nil
}

// GroupsOf returns the groups account belongs to or has requested, ordered by group ID.
func (s *Store) GroupsOf(ctx context.Context, account string) ([]social.Membership, error) {
	cols := strings.ReplaceAll("g."+groupColumns, ", ", ", g.")
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+cols+`, m.role FROM social_group_members m JOIN social_groups g ON g.id = m.group_id WHERE m.account = ? AND m.role IN `+groupRoles+` ORDER BY g.id`+s.d.Collate), account)
	if err != nil {
		return nil, s.wrap("groups of", err)
	}
	defer func() { _ = rows.Close() }()
	out := []social.Membership{}
	for rows.Next() {
		var role string
		g, err := scanGroup(rows, &role)
		if err != nil {
			return nil, s.wrap("groups of", err)
		}
		out = append(out, social.Membership{Group: g, Role: social.Role(role)})
	}
	if err := rows.Err(); err != nil {
		return nil, s.wrap("groups of", err)
	}
	return out, nil
}

// ListGroups returns a page of groups matching f, ordered by name key in byte order.
func (s *Store) ListGroups(ctx context.Context, f social.GroupFilter, cursor string, limit int) (social.GroupPage, error) {
	if limit < 1 || limit > social.MaxGroupPageLimit {
		return social.GroupPage{}, social.ErrInvalidQuery
	}
	var b strings.Builder
	var args []any
	b.WriteString(`SELECT ` + groupColumns + `, name_key FROM social_groups WHERE 1 = 1`)
	if prefix := social.GroupNameKey(f.NamePrefix); prefix != "" {
		b.WriteString(` AND name_key LIKE ? ESCAPE '\'`)
		args = append(args, likePrefix(prefix))
	}
	if f.Lang != "" {
		b.WriteString(` AND lang = ?`)
		args = append(args, f.Lang)
	}
	if f.Open != nil {
		b.WriteString(` AND is_open = ?`)
		args = append(args, boolInt(*f.Open))
	}
	if f.MinMembers > 0 {
		b.WriteString(` AND member_count >= ?`)
		args = append(args, f.MinMembers)
	}
	if f.MaxMembers > 0 {
		b.WriteString(` AND member_count <= ?`)
		args = append(args, f.MaxMembers)
	}
	if cursor != "" {
		b.WriteString(` AND name_key` + s.d.Collate + ` > ?`)
		args = append(args, cursor)
	}
	b.WriteString(` ORDER BY name_key` + s.d.Collate + ` ASC LIMIT ?`)
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, s.q(b.String()), args...)
	if err != nil {
		return social.GroupPage{}, s.wrap("list groups", err)
	}
	defer func() { _ = rows.Close() }()
	page := social.GroupPage{Groups: []social.Group{}}
	var keys []string
	for rows.Next() {
		var key string
		g, err := scanGroup(rows, &key)
		if err != nil {
			return social.GroupPage{}, s.wrap("list groups", err)
		}
		page.Groups = append(page.Groups, g)
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return social.GroupPage{}, s.wrap("list groups", err)
	}
	if len(page.Groups) > limit {
		page.Groups = page.Groups[:limit]
		page.Next = keys[limit-1]
	}
	return page, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likePrefix escapes the LIKE wildcards in prefix and appends '%'.
func likePrefix(prefix string) string {
	if !strings.ContainsAny(prefix, `\%_`) {
		return prefix + "%"
	}
	return likeEscaper.Replace(prefix) + "%"
}

func (s *Store) roleTx(ctx context.Context, tx *sql.Tx, id, account string) (social.Role, error) {
	var role string
	err := tx.QueryRowContext(ctx, s.q(`SELECT role FROM social_group_members WHERE group_id = ? AND account = ?`), id, account).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return social.Role(role), err
}

func (s *Store) countGroupsTx(ctx context.Context, tx *sql.Tx, account string) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM social_group_members WHERE account = ? AND role IN `+groupRoles), account).Scan(&n)
	return n, err
}
