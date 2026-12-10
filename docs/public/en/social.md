---
title: Social
description: Friends, parties, chat and notifications on your server.
group: Multiplayer & Online
order: 144
---

`online/social` provides the server-side social layer for a game: the friend and block graph (`Graph`, persistent `Store` backends in SQLite and Postgres, and the configured HTTP `Service`), persistent groups and clans with roles (`Service.CreateGroup` and friends), parties that queue together (`Parties`), and moderated chat channels (`Chat`). `online/realtime` serves the authenticated realtime WebSocket, online status fan-out, and persistent notification inbox, and `online/realtime/client` connects NSGo games to it on native targets and the web.

## Parties

`social.PartyService` manages ephemeral parties over `online/realtime` so friends can group up before a match, stay together across matches, and queue as a single matchmaking ticket:

- **Open and closed parties**: `Create(ctx, leader, maxSize, open, label)` opens a party (`maxSize < 1` defaults to `DefaultPartyMaxSize = 4`, capped at `MaxPartySize` / `64`; `label` is validated UTF-8 up to `MaxPartyLabelBytes = 128`). `Create` returns `ErrPartyFull` when the leader already belongs to `MaxPartiesPerAccount` (default `DefaultMaxPartiesPerAccount = 8`) of the replica's parties, so one account cannot fill the replica's party table; an account may otherwise lead or join several parties at once. `Join(ctx, partyID, member)` admits `member` directly when `Open` is true or when `member` holds a valid invitation (`PartyJoined`), or records a join request and pushes `CodePartyJoinRequest` to the leader when closed (`PartyRequested`). `Accept` admits a pending join request when called by the leader (pushing `CodePartyJoinAccepted`) or accepts an invitation when called by the invitee.
- **Invites and blocks**: `Invite(ctx, partyID, inviter, invitee)` sends `CodePartyInvite` via `online/realtime` (honoring `InviteTTL`, `InviteRateLimit`, and `PartyOptions.Friends` blocks via `Blocked` and optional `RequireFriendToInvite`). `Kick`, `Promote`, `SetOpen`, `SetLabel`, `Decline`, and `CloseParty` enforce leader authorization.
- **Deterministic leader handover and disconnect grace**: when the leader calls `Leave` or stays offline on `online/realtime` past `LeaderGracePeriod` (default `15s`, multi-device safe), the disconnected member is removed and leadership passes deterministically to the earliest remaining member (`Members[0]`). When the last member leaves, the party closes.
- **Matchmaking and seat reservations**: `Queue(ctx, partyID, leader, mode, region, properties)` submits one `gameserver.Ticket` containing every member and `QueueProperties` (`Rating`, `Deadline`, `Strings`, `Numbers`, `Query`, `MinCount`, `MaxCount`, `CountMultiple`), refusing duplicate queues with `ErrPartyPending`. Any membership change (`Join`, `Accept`, `Leave`, `Kick`, `CloseParty`, or disconnect timeout) atomically cancels the pending ticket in `PartyMatchmaker`. Calling `DeliverMatch` pushes `CodePartyMatchFound` (with the `Matchup` and each member's own `gameserver.SignedReservation`) to every member while keeping the party intact for the next match.
- **Party data relay**: `SendData(ctx, partyID, sender, opcode, payload)` relays small messages (up to `MaxPartyDataBytes = 2048`) as `CodePartyData` to all other members, protected by `DataRateLimit`.
- **Cross-process routing and realtime socket**: party state lives in memory on the replica that created it, and party IDs encode the owning node so operations from any replica route over `realtime.Bus`. `NewPartyService` registers the `"party"` WebSocket message handler on `PartyOptions.Realtime`, allowing clients using `online/realtime/client` to invoke `create`, `get`, `join`, `accept`, `decline`, `invite`, `leave`, `kick`, `promote`, `close`, `set_open`, `set_label`, `queue`, `cancel_queue`, and `data` via `Client.Request`.

```go
rt, _ := realtime.NewService(realtime.Config{})
defer rt.Close()
mm := gameserver.NewMatchmaker(4)
parties, _ := social.NewPartyService(social.PartyOptions{
	Realtime:   rt,
	Matchmaker: mm,
})
defer parties.Close()

p, _ := parties.Create(context.Background(), "ana", 4, true, "coop")
_, _, _ = parties.Join(context.Background(), p.ID, "ben")
_, _ = parties.Queue(context.Background(), p.ID, "ana", "coop", "eu", social.QueueProperties{
	Rating:  1200,
	Strings: map[string]string{"version": "1.0"},
})
```

For lightweight single-process callers that do not need realtime notifications, rate limits, or cross-replica routing, `social.NewParties()` provides the synchronous in-memory `Parties` core (`Create`, `Get`, `Join`, `RequestJoin`, `Accept`, `Leave`, `Kick`, `Promote`, `Close`, `SetOpen`, `SetLabel`, `SetPending`).

## Friends and blocks

Every relationship between two accounts is modeled as two directed `Edge{Account, Other, State, Updated}` rows (`StateFriend`, `StateInviteSent`, `StateInviteReceived`, `StateBlocked`) updated atomically in one transaction:

- `AddFriend(a, b)` invites `b`, or makes both accounts mutual friends (`StateFriend`) when `b` already invited `a`; re-adding a friend or pending invitee leaves both rows unchanged. A block in either direction refuses with `ErrBlocked`, and exceeding `MaxFriends` (checked on both sides when accepting) or `MaxPendingInvites` refuses with `ErrLimit`.
- `RemoveFriend(a, b)` cancels an outgoing invite, declines an incoming invite, or ends a mutual friendship on both sides; it never lifts a block.
- `Block(a, b)` sets `a -> b` to `StateBlocked` and removes any non-block edge `b -> a` atomically while preserving a block `b` already holds on `a`. Only `Unblock(a, b)` by the blocker lifts it, and `Blocked(a, b)` reports a block in either direction for chat, parties, and leaderboards.
- `Friends(ctx, account, state, cursor, limit)` returns a cursor-paginated `EdgePage` ordered by `Other` ascending in byte order (`COLLATE "C"` on Postgres), filtered by `state` or returning all states when empty.

### Service, YAML config, friend codes, import, and HTTP

`social.Service` wraps a `social.Store` (`NewMemoryStore`, `pkg/online/social/sqlitestore.Open`, or `pkg/online/social/pgstore.Open`, all verified by `pkg/online/social/storetest.Run`) with a versioned YAML `Config` (`version: 1`; see [File formats](formats.md)):

```yaml
version: 1
audience: social
maxFriends: 100
maxPendingInvites: 50
inviteRateLimit:
  limit: 20
  window: 1h
maxGroupsPerAccount: 10
defaultMaxMembers: 50
groupNameMinLength: 3
groupNameMaxLength: 32
allowedOrigins:
  - https://play.example.com
```

- **Invite rate limiting**: `inviteRateLimit` caps new outgoing invitations per account over a rolling window (`ErrRateLimited` / HTTP 429). Accepting an incoming invite, re-adding an existing friend/invitee, or hitting a block does not consume quota.
- **Friend codes**: `FriendCode` deterministically derives and stores a unique 8-character code (`XXXX-XXXX`, retrying on collision). `AccountByFriendCode` and `AddFriendByCode` normalize casing/spacing and enforce the exact same invite, accept, block, limit, and rate-limit rules. Set `disableFriendCodes: true` in config to disable friend codes.
- **Identity import**: `ImportFriends(ctx, account, provider, subjects)` resolves platform friend IDs (such as Steam or Game Center subjects) through `Options.Identities` (`accounts.Store.AccountByIdentity`) and passes each matched account through `AddFriend`, respecting blocks, limits, and rate limits.
- **Notifications**: `Options.Notifier` receives `Event{Kind, To, From, Group, Role, At}` for `EventInviteReceived` and `EventInviteAccepted`, and for the group events listed under [Groups](#groups), which can be forwarded directly to `pkg/online/realtime.Service.Notify`.
- **HTTP routes**: `Service.Handler()` serves `/v1/friends` and the [group routes](#group-routes) under `/v1/groups`, authenticated with a Bearer account token for `Config.TokenAudience()` (default `"social"`), and `backend.Backend.MountSocial(svc.Handler())` mounts both directly on an embeddable `pkg/online/backend.Backend`:

| Request | Response |
| --- | --- |
| `GET /v1/friends?state=&cursor=&limit=` | `{"edges": [...], "next": "..."}` |
| `POST /v1/friends` `{"account"}` or `{"code"}` | `{"account", "result": "invited"\|"accepted"\|"unchanged"}` |
| `DELETE /v1/friends/{account}` | `{"removed": true\|false}` |
| `POST /v1/friends/blocks` `{"account"}` | `{"blocked": true}` |
| `DELETE /v1/friends/blocks/{account}` | `{"unblocked": true\|false}` |
| `GET /v1/friends/code` | `{"code": "XXXX-XXXX"}` |
| `POST /v1/friends/import` `{"provider", "subjects"}` | `ImportResult` |

### Server-side friends scope for leaderboards

Both `*social.Service` and `*social.Graph` implement `FriendIDs(ctx, account, limit) ([]string, error)`, satisfying `pkg/online/leaderboard/selfhost.FriendGraph`. Passing `selfhost.Options{Friends: socialSvc}` switches the leaderboard's `GET /v1/boards/{board}/friends` and `POST /v1/boards/{board}/friends` routes (and `Service.FriendsOf`) to read mutual friends strictly from the server-side social graph instead of trusting a client-supplied account list.

### In-memory graph

For lightweight tests or embedded callers that do not need SQL persistence or HTTP routes, `social.NewGraph()` provides the original synchronous in-memory `Graph` with `MaxFriends`, `MaxPendingInvites`, and `FriendIDs`.

## Groups

A group is a clan, guild or team that outlives a session: `Group{ID, Name, Description, AvatarURL, Lang, Open, MaxMembers, Members, Metadata, Created}`. Names are unique once trimmed, NFKC-normalized and case-folded (`GroupNameKey`), so `Raiders` and `RAIDERS` cannot both exist; `Lang` is stored as a canonical BCP 47 tag; `Metadata` is JSON that only server code writes.

Each account holds one role in a group: `Owner`, `Admin` or `Member`, which belong to it, `Requested`, a pending request, or `Banned`. `social.DecideMember` holds the rules, and every store applies them in one transaction per call that serializes all changes to the group and every join or create by the target account:

| Call | Who | Rule |
| --- | --- | --- |
| `Join` | the account | A member of an open group, a request in a closed one; an account already in the group keeps its role, a banned one gets `ErrGroupBanned` |
| `Leave` | the account | Leaves or withdraws its request; a banned account stays banned, and the last owner gets `ErrLastOwner` |
| `Accept` | owners, admins | Turns a request into a member |
| `Kick`, `Ban` | owners over admins, members and requests; admins over members and requests | `Kick` removes (or declines a request); `Ban` bans, also accounts outside the group; owners are kicked or banned only by server code, never the last one |
| `Unban` | owners, admins | Lifts a ban |
| `Promote` | owners and admins make members admins; only owners make admins owners | |
| `Demote` | only owners demote owners (never the last one); owners, or the admin itself, demote admins | |
| `UpdateGroup`, `DeleteGroup` | owners and admins update; only owners delete | Deleting removes every member, request and ban |

`MaxMembers` counts owners, admins and members, never requests, so a closed group may hold requests past its limit and `Accept` refuses with `ErrGroupFull`. `maxGroupsPerAccount` caps the groups an account belongs to or has requested, so requests cannot be spammed. A group created without `MaxMembers` gets `defaultMaxMembers`, which is also the highest limit a player may set; group names are `groupNameMinLength` to `groupNameMaxLength` characters (at most 64) with no control characters, and `Options.GroupNameFilter`, which has the type of `accounts.PublicDirectory.NameFilter` so one word filter can serve usernames and group names, may refuse them.

Server code bypasses the role checks by passing `social.AsServer(ctx)`: it can add an account to a closed group directly, kick an owner while another remains, raise `MaxMembers` above `defaultMaxMembers` and write `Metadata`. The invariants still hold for it: the last owner, bans, `MaxMembers` and `maxGroupsPerAccount`.

`Members(ctx, id, role, cursor, limit)` pages through a group's accounts in byte order, its owners, admins and members when `role` is empty; `GroupsOf(account)` lists an account's groups and requests with its role in each; `ListGroups(ctx, filter, cursor, limit)` searches by case-folded name prefix, language, open or closed, and member count, ordered by `GroupNameKey`.

`Options.Notifier` receives `EventGroupJoinRequested` (sent to every owner and admin), `EventGroupJoinAccepted`, `EventGroupKicked`, `EventGroupBanned` and `EventGroupRoleChanged` with `Event.Group` and the recipient's new `Event.Role`. With `Options.Chat` set, the group's channel (`ChannelID(GroupChannel, id, "")`) holds exactly its owners, admins and members as membership changes through the service; `Chat` keeps channel members in memory, so after a restart a game rejoins them from `Members`.

Groups live in the same stores as friends: `sqlstore` (schema version 2, which adds `social_groups` and `social_group_members` to a version 1 database on open), `sqlitestore` and `pgstore` implement `GroupStore`, `NewMemoryGroupStore` keeps groups in memory, and `storetest.RunGroups` checks a store against the rules, the last-owner rule under concurrent leaves, limits, bans and search paging. `social.New` uses `Options.Groups`, or `Options.Store` when it is also a `GroupStore`.

### Group routes

| Request | Response |
| --- | --- |
| `GET /v1/groups?prefix=&lang=&open=&minMembers=&maxMembers=&cursor=&limit=` | `{"groups": [...], "next": "..."}` |
| `POST /v1/groups` `{"name", "description", "avatarUrl", "lang", "open", "maxMembers"}` | `201` and the group |
| `GET /v1/groups/mine` | `{"groups": [{"group", "role"}]}` |
| `GET /v1/groups/{id}` | the group |
| `PATCH /v1/groups/{id}` with the fields to change | the group |
| `DELETE /v1/groups/{id}` | `{"deleted": true}` |
| `POST /v1/groups/{id}/join`, `POST /v1/groups/{id}/leave` | `{"role": "member"\|"requested"\|""}` |
| `GET /v1/groups/{id}/members?role=&cursor=&limit=` | `{"members": [...], "next": "..."}`; `requested` and `banned` for owners and admins only |
| `POST /v1/groups/{id}/members/{account}/{accept\|kick\|ban\|unban\|promote\|demote}` | `{"role": ...}`, the account's role afterwards |

Requests act as the token's account and never as server code, and a request body with `metadata` is refused. Errors map to `403 forbidden`, `403 banned`, `404 group_not_found`, `409 group_full`, `409 last_owner`, `409 not_member`, `409 name_taken`, `409 limit_reached` and `400 invalid_group`.

## Chat

`social.Chat` keeps channel members and messages. `ChannelID` names a room, group or direct channel, sorting a direct channel's two accounts so both sides name the same channel. `BeforeSend` may rewrite or refuse a message before it is stored, as a moderation filter, `MaxBytes` caps a message's content, a group channel takes messages only from accounts that joined it and a DM channel only from its two accounts, `Blocks` refuses a DM when either account blocks the other, and `Sweep` drops messages older than `Retention`. A sender may `Edit` or `Delete` its own message; a deleted message keeps its place in `History` and `HistoryBefore`, which page backwards from a message ID.

## Realtime notifications

`online/realtime.Service` serves one authenticated WebSocket per `(account, device)` at `GET /v1/socket` alongside the HTTP persistent notification inbox (`GET /v1/notifications` with cursor pagination and `DELETE /v1/notifications/{id}`). Mount it into the combined backend with `backend.Backend.MountRealtime(svc.Handler())` (or under a custom prefix with `Mount`).

### Socket handshake and envelope

Clients authenticate during the opening handshake with an account token verified by `Config.Verify`:

- Native clients send `Authorization: Bearer <token>` and negotiate subprotocol `nsgo-realtime.v1`.
- Browser (`js/wasm`) clients cannot attach custom HTTP headers to `WebSocket`; they pass the token via `Sec-WebSocket-Protocol` using `realtime.EncodeAuthSubprotocol(token)` alongside `nsgo-realtime.v1`, and the server replies with only `nsgo-realtime.v1`.
- An optional `device` query parameter (`?device=<id>`) or `X-Device-ID` header binds one socket per `(account, device)`. Duplicate sessions on the same `(account, device)` either replace the older socket with close code `4000` (`DuplicateReplaceOld`, the default) or reject the new handshake with HTTP `409 Conflict` (`DuplicateRejectNew`).

All messages travel as UTF-8 JSON text frames carrying a strict versioned envelope `{v, type, id, body}` (`v: 1`):

- Server to client: `welcome`, `notification`, `status`, `ack`, `error`.
- Client to server: `follow`, `unfollow`, `status`, `ping`, `party`.

### Online status and auto-follow

Clients send `follow` and `unfollow` envelopes (subject to `Config.MaxFollow`, default 200) and update their own short status text up to 128 bytes (`MaxStatusBytes`) with `status`. An account stays online while at least one device socket is active; transitions and status updates fan out to all followers on the local process and across replicas. Setting `Config.Friends` (a `FriendLister`, which adapts `social.Graph` or a database friend store) automatically follows an account's friends when its socket connects and immediately pushes their current online status.

### Persistent notification inbox and SQL stores

Server code sends notifications with `Service.Notify(ctx, realtime.Notification{To, Code, Subject, Content, Sender, Persistent})`:

- Codes below `0` are reserved for built-in events (`CodeFriendRequest = -1`, `CodeFriendAccepted = -2`, `CodeGroupJoinRequest = -3`, `CodeGroupJoinAccepted = -4`, `CodeTournamentRoundEnd = -5`, `CodeReward = -6`, `CodePartyInvite = -7`, `CodePartyJoinRequest = -8`, `CodePartyJoinAccepted = -9`, `CodePartyUpdated = -10`, `CodePartyClosed = -11`, `CodePartyMatchFound = -12`, `CodePartyData = -13`). Game-defined notifications use codes `>= 0`.
- When `Persistent` is true, the notification is saved in `Config.Store` before live delivery so offline recipients can retrieve it later with cursor pagination (`GET /v1/notifications?cursor=&limit=`) and delete it (`DELETE /v1/notifications/{id}`, recipient-only).
- When `Persistent` is false, the notification is pushed only to currently connected sessions and dropped if the recipient is offline.

`MemoryStore` keeps persistent notifications in memory; `online/realtime/sqlitestore` (SQLite via `modernc.org/sqlite`) and `online/realtime/pgstore` (PostgreSQL via `pgx/v5`) share the schema and queries in `online/realtime/sqlstore` and pass the contract suite in `online/realtime/storetest`.

### Cross-process bus

Across multiple backend replicas, `Service` distributes live notifications, online status transitions, duplicate-session kicks, and party routing messages through `realtime.Bus`. `MemoryBus` runs in-process by default; `pgstore.OpenBus(ctx, dsn, channel)` uses PostgreSQL `LISTEN/NOTIFY` with `pgx/v5` and no extra dependencies. Persistent notifications whose JSON exceeds `MaxBusPayloadBytes` are sent across the bus as compact ID references and loaded from the shared SQL store by receiving replicas.

### Game client

`online/realtime/client` connects NSGo games to `realtime.Service` on native targets and in the browser (`GOOS=js GOARCH=wasm`). Call `client.New` and `Start(ctx)` to maintain the socket with exponential reconnect backoff; inside the game loop's `Update`, call `Poll()` or `Drain(fn)` without blocking to consume `EventConnected`, `EventDisconnected`, `EventNotification`, `EventStatus`, and `EventError`. `Follow`, `Unfollow`, and `SetStatus` automatically replay after reconnects, `Request` / `Send` exchange application envelopes such as `realtime.TypeParty` with server acks/errors, and `ListNotifications` / `DeleteNotification` access the HTTP inbox.
