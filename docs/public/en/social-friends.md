---
title: Social friends and blocks
description: Friend requests and blocking.
group: Multiplayer & Online
order: 145
---

`social.Service`, `social.Store` (`MemoryStore`, `sqlitestore`, `pgstore`) and `social.Graph` model invite, mutual friend and blocked edges as two rows per pair updated atomically in one transaction, with cursor pagination, YAML configuration, deterministic friend codes, platform identity import, notification hooks, `/v1/friends` HTTP routes, and server-side leaderboard friend queries (`selfhost.Options.Friends`). A block belongs to the account that made it: `Unblock` by the blocked account does not lift it, and `RemoveFriend` never removes a block. See [Social](social.md#friends-and-blocks) for the calls, config and routes.
