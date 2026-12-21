# Agent Note: Pass the browser WebSocket's close only codes it accepts

Status: implemented

## Problem

The browser `wsclient.Client` (`pkg/online/wsclient/ws_js.go`) handed `WebSocket.close` codes that RFC 6455 lets a client send but the WebSocket API refuses. The API accepts only 1000 and 3000-4999 and throws an `InvalidAccessError` for anything else, which `syscall/js` turns into a Go panic. The oversized-message branch of `onMessage` called `close(1009)`, so a server that sent one message over `MaxMessage` crashed the page's Go program inside the message callback. `Close` passed through every code `validCloseCode` allows, so `Close(CloseGoingAway, ...)` and the other 1001-1014 codes panicked the same way.

## Decision

- The oversized-message branch calls `close(1000, "message too big")`. The client records `CloseMessageTooBig` and `ErrMessageTooLarge` before it calls `close`, as before, so `CloseStatus` and `Err` report the same thing on both targets.
- `Close` sends the code as given when `browserCloseCode` accepts it (1000 or 3000-4999), no code for zero, and 1000 with the caller's reason for any other valid code. `CloseStatus` reports the code `Close` was called with, which is what a native client reports for its own close.
- The stub sockets in `ws_js_release_test.go` and `ws_js_test.go` throw a `DOMException` named `InvalidAccessError` for a refused code, as a browser does. `TestJSOversizedMessageReleasesTheHandlers` and the new `TestJSCloseSendsOnlyCodesTheBrowserAccepts` and `TestBrowserCloseWithACodeTheBrowserRefuses` panic without the fix.

## Alternatives considered

- **Return `ErrInvalidCloseCode` from a browser `Close` for a code the API refuses**: honest about what reaches the wire, but the same call would succeed natively and fail on the web, which a game finds only after it ships to a browser.
- **Close an oversized message's socket with no code**: the browser then sends a close frame without a status, and the server learns nothing about why; 1000 with a reason at least tells it.
- **Map 1009 to an application code such as 4009**: application codes belong to the game's own protocol, and a third-party server would read it as one of its own.

## Consequences

- A browser client no longer panics when a server sends an oversized message or when a game closes with a library code.
- The server sees 1000 instead of the code the client meant, with the reason as the only hint; the client's `CloseStatus` keeps the intended code.
- A `Close` reason longer than 123 bytes still makes the browser throw a `SyntaxError`, and a native client sends a close frame over the 125-byte control frame limit for it; neither target validates the reason's length.
