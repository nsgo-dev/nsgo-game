---
title: Multiplayer & Online Services
description: Connect players, run a server and add accounts, saves and leaderboards.
group: Multiplayer & Online
order: 127
---

Start from a template that already plays online, then change the game inside it:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template coop2d mygame
```

| Template | How it keeps players in step |
| --- | --- |
| [coop2d](template-coop2d.md) | The server decides; players join rooms by code |
| [versus2d](template-versus2d.md) | Rollback between two players |
| [league2d](template-league2d.md) | No live match: accounts and shared leaderboards |

## Add only the services you need

| You want | Use |
| --- | --- |
| Players in the same match | [netplay](netplay.md) |
| A match on a server, with rooms and matchmaking | [gameserver](gameserver.md) |
| Games found on the local network | [lan](lan.md) |
| Sign-in | [accounts](accounts.md) |
| Progress on every device | [cloudsave](cloudsave.md) |
| High scores | [leaderboard](leaderboard.md), or your own with [leaderboard/selfhost](leaderboard-selfhost.md) |
| Purchases, ads, news and crash reports | [liveops](liveops.md) |

The services are Go code you run yourself. [backend](backend.md) serves them from one program, and [Deploying the backend](backend-deploy.md) puts it into production.

## Read next

| Guide | What it covers |
| --- | --- |
| [netplay](netplay.md) | Connect players over WebSocket or UDP, with lockstep, rollback or server authority. |
| [netplay/wire](netplay-wire.md) | Describe network messages in YAML and generate their Go code. |
| [Voice chat (voice)](voice.md) | Pure-Go real-time VoIP with VAD, IMA-ADPCM, adaptive jitter buffer/PLC, channel relay and 2D/3D spatial audio. |
| [LAN discovery (lan)](lan.md) | Find and join games on the same network without typing an address. |
| [Port mapping (portmap)](portmap.md) | Open a port on the player's router to host a game. |
| [wsclient](wsclient.md) | Connect to a WebSocket server this engine did not write. |
| [httpfetch](httpfetch.md) | Call your server's HTTP API without shipping `net/http` in web builds. |
| [gameserver](gameserver.md) | Run the game's simulation on a server with no window, with rooms and matchmaking. |
| [backend](backend.md) | Serve accounts, saves, leaderboards and your own calls from one handler. |
| [Deploying backend services](backend-deploy.md) | Put the services into production with Postgres, backups and monitoring. |
| [accounts](accounts.md) | Guest accounts that upgrade to email or other sign-ins, on your own server. |
| [cloudsave](cloudsave.md) | Keep save slots on your server and resolve conflicts between devices. |
| [economy](economy.md) | Currencies, items, stores and purchases the server decides. |
| [records](records.md) | JSON records the server checks, with versions and transactions. |
| [leaderboard](leaderboard.md) | Submit and show scores on Game Center, Play Games, Steam or your server. |
| [leaderboard/selfhost](leaderboard-selfhost.md) | Run your own leaderboards with signed scores and periods. |
| [Achievements](achievements.md) | Define achievements once and unlock them on every platform service. |
| [presence](presence.md) | Show what the player is doing on Steam and Discord. |
| [Social](social.md) | Friends, parties, chat and notifications on your server. |
| [Social friends and blocks](social-friends.md) | Friend requests and blocking. |
| [Social chat](social-chat.md) | Direct, party and group messages with moderation. |
| [Live operations](liveops.md) | Crash reports, analytics, purchases, ads, remote config and events. |
| [admin](admin.md) | An operator console for the services, with roles and an audit log. |
