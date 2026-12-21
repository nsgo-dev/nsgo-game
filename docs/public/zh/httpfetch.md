---
title: httpfetch
description: 调用服务器的 HTTP API，Web 构建不带 net/http。
group: 联机与在线服务
order: 132.5
---

`game/online/httpfetch` 向游戏自己的服务器发送 HTTP 请求。原生平台使用 `net/http`；Web（`js/wasm`）使用浏览器的 `fetch`，从不导入 `net/http`、`net` 和 `crypto/tls`。这些浏览器本来就提供，链接进来会让首次下载多出一兆以上。[leaderboard/selfhost](leaderboard-selfhost.md#游戏客户端) 的客户端也经它发送请求。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
```

```go
resp, err := httpfetch.DefaultTransport().Do(ctx, httpfetch.Request{
	Method: "POST",
	URL:    "https://api.example.com/v1/runs",
	Header: map[string][]string{
		"Authorization": {"Bearer " + token},
		"Content-Type":  {"application/json"},
	},
	Body: body,
}, 64<<10)
if err != nil {
	return err
}
retryAfter := resp.Header.Get("retry-after") // 不区分大小写
_ = retryAfter
```

`Do` 把整个响应体读入 `resp.Body`，上限是最后一个参数（为 0 时取 4 MiB）：响应体或声明的 `Content-Length` 超出上限时返回 `ErrResponseTooLarge`。取消 `ctx` 会中止请求。

## 它遵守的规则

- **从不跟随重定向**，持有者令牌不会发往其他主机。原生平台返回带响应头的 3xx 响应；Web 上浏览器隐藏重定向，`Do` 返回 `ErrRedirect`。
- **凭据**：`Request.Credentials` 是 `fetch` 的 credentials 模式。零值是 `CredentialsSameOrigin`，即浏览器默认值，只向页面自身的源发送 Cookie；`CredentialsOmit` 从不发送，`CredentialsInclude` 也发往允许它的其他源。原生平台忽略此项。
- **Web 上的响应头**：跨源响应只暴露 CORS 安全列表中的头和服务器在 `Access-Control-Expose-Headers` 中列出的头，且服务器必须允许页面的源。
- **没有 `fetch`**：宿主没有 `fetch` 时（如小程序），传入基于宿主请求 API 的 `TransportFunc`。测试也用它充当假服务器。
