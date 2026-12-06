# Agent Note: WeChat mini game push URL endpoint

Status: implemented

## Problem

[The payment boundary](2026-11-28-wechat-mini-payments.md) verified the goods delivery `Payload` and its `PayEventSig` but left the push URL to each game: the GET URL verification, the token `signature` on every POST, safe mode's `msg_signature` and AES-256-CBC body, and the safe-mode answer, which the platform requires encrypted unless it is an empty string or `success`. Every game reimplements the same crypto, and a mistake there (comparing the wrong signature, skipping the AppID check, answering in plaintext) either drops paid deliveries or accepts pushes nobody sent.

## Decision

`wechatpay.Endpoint` is an `http.Handler` for the push URL with the JSON data format:

- GET answers `echostr` unchanged when `signature = sha1(sort(token, timestamp, nonce))` in lowercase hex matches, in both modes, as the platform's guide states.
- Plaintext mode (`EncodingAESKey` empty) checks the same `signature` on every POST and refuses an `encrypt_type=aes` push with 500, since the server cannot read it and the operator must fix the configuration while the platform keeps retrying.
- Safe mode checks `msg_signature = sha1(sort(token, timestamp, nonce, Encrypt))` and never the plain `signature`, as the guide requires, then decrypts with `key = base64(EncodingAESKey + "=")`, IV `key[:16]`, PKCS#7 padding to 32-byte blocks, over `random(16) + msg_len(4, big-endian) + msg + appid`, and refuses a push whose `appid` is not `AppID`. It refuses plaintext pushes, so turning safe mode on cannot be bypassed by an unencrypted request.
- A failed token, signature or AppID check answers 403 and never reaches `Handler`. A goods delivery that `Handler.Handle` refuses or fails answers 200 with `ErrCode` 99999 (`invalid request` for `ErrInvalid`, `internal error` otherwise), so the platform retries and the cause stays in the server's log through `OnError`, not in the answer.
- Safe-mode answers are sealed the same way with a fresh 16-byte random prefix, a decimal nonce from four random bytes and the current Unix time, as `{"Encrypt","MsgSignature","TimeStamp","Nonce"}` with `TimeStamp` a JSON number.
- Every other event on the URL goes to `Other` with its decrypted JSON and answers `success`; with no `Other`, it is acknowledged so the platform does not retry messages the game does not handle.

## Fixtures

`endpoint_test.go` pins the crypto to the guide's worked example (token `AAAAA`, an all-`A` `EncodingAESKey`, AppID `wxba5fad812f8e6fb9`): its request `Encrypt` and `msg_signature`, and its encrypted answer, which `encryptMessage` reproduces byte for byte from the answer's random prefix. Both were checked outside Go with `shasum -a 1` and `openssl enc -aes-256-cbc -nopad`. The endpoint tests cover the URL verification, ten plaintext retries and sixteen concurrent safe-mode retries delivering once, a tampered `Encrypt`, a wrong `msg_signature`, `signature` or timestamp, another AppID, mode mismatches, refused and failed deliveries, and misconfiguration.

## Alternatives considered

### Leaving the HTTP endpoint to the game's server

Strongest argument: the package stays a pure verifier, and games already run their own routers. Rejected: the token check and the safe-mode cipher are fixed by the platform, not by the game, and getting them wrong is the failure the issue guards against; `Endpoint` is a plain `http.Handler`, so it mounts on any router, and `Handler.Handle` stays for servers that receive pushes another way.

### Answering a refused delivery with 4xx

Strongest argument: an unverifiable payload is the sender's fault. Rejected: the guide defines failure as a non-zero `ErrCode`, and a payload refused because, for example, the handler's store briefly failed must be retried. Only requests that fail the token or AppID checks, which the platform itself never sends, get 403.

### Also checking `signature` in safe mode

Strongest argument: two checks are stricter than one. Rejected: the guide says not to use `signature` in safe mode, and `msg_signature` already covers the token, timestamp, nonce and ciphertext.

## Consequences

Games mount one handler instead of writing the push crypto. The endpoint does not bound the age of `timestamp`: the platform's retries span hours and the guide gives no window, and a replayed delivery is harmless because `Handler` delivers once per `OutTradeNo`. Only the JSON data format is served; a push URL configured for XML fails the body decode and is answered 400. The remaining pieces of #1740 (order query reconciliation, economy crediting, client `Purchases` mode and `-15009` mapping) are covered in [the client Purchases mode and order query](2026-12-06-wechat-minigame-purchases-and-query.md).
