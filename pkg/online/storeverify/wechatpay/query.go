package wechatpay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultAPIBaseURL is the production WeChat API origin for server-side virtual payment calls.
	DefaultAPIBaseURL = "https://api.weixin.qq.com"

	// queryOrderPath is the WeChat mini game virtual payment 2.0 order query URI (pay_v2.queryOrder).
	queryOrderPath = "/wxa/game/queryorderinfo"

	// BizCurrency and BizGoods identify the virtual payment business type in QueryOrderRequest.BizID.
	BizCurrency = 1
	BizGoods    = 2

	// PayStateUnpaid and PayStatePaid are the pay_state values QueryOrder returns.
	PayStateUnpaid = 1
	PayStatePaid   = 2

	// DeliverStateUndelivered and DeliverStateDelivered are the deliver_state values QueryOrder returns.
	DeliverStateUndelivered = 1
	DeliverStateDelivered   = 2

	defaultQueryTimeout   = 10 * time.Second
	maxQueryResponseBytes = 1 << 20 // 1 MiB
)

// APIError is a non-zero errcode returned by WeChat's server payment API.
type APIError struct {
	Code    int
	Message string
}

// Error implements error.
func (e *APIError) Error() string {
	return fmt.Sprintf("wechatpay: api error %d: %s", e.Code, e.Message)
}

// Client calls WeChat mini game virtual payment server APIs, such as QueryOrder for order reconciliation.
// It has no NSGo dependency and runs in a game's backend.
type Client struct {
	// AppKey is the payment environment's AppKey, matching Env. Keep it on the server.
	AppKey string
	// OfferID is the offer ID from the mini game's payment settings (mp-支付基础配置).
	OfferID string
	// Env is EnvProduction or EnvSandbox.
	Env int
	// AccessToken returns a valid mini game access_token for each request.
	AccessToken func(context.Context) (string, error)
	// BaseURL overrides DefaultAPIBaseURL (for tests or reverse proxies).
	BaseURL string
	// HTTPClient performs outbound HTTP requests; nil uses a client with a 10-second timeout.
	HTTPClient *http.Client
	// Now returns the current time for request timestamps; nil uses time.Now.
	Now func() time.Time
}

// QueryOrderRequest identifies one order to query through pay_v2.queryOrder (/wxa/game/queryorderinfo).
type QueryOrderRequest struct {
	// OpenID is the player's OpenID that created the order.
	OpenID string
	// SessionKey is the player's current WeChat session key from code2Session, used to sign the request body.
	SessionKey string
	// OutTradeNo is the game's order number passed when creating the order.
	OutTradeNo string
	// ZoneID is the optional zone; empty defaults to "1".
	ZoneID string
	// BizID is BizGoods (the default when 0) or BizCurrency.
	BizID int
}

// OrderInfo is the order state returned by Client.QueryOrder.
type OrderInfo struct {
	ProductID     string `json:"product_id"`
	PayState      int    `json:"pay_state"`
	DeliverState  int    `json:"deliver_state"`
	PayFinishTime int64  `json:"pay_finish_time"`
	OutTradeNo    string `json:"out_trade_no"`
	MchOrderNo    string `json:"mch_order_no"`
	TransactionID string `json:"transaction_id"`
}

// Paid reports whether the platform recorded the order as paid.
func (o OrderInfo) Paid() bool { return o.PayState == PayStatePaid }

// Delivered reports whether the platform recorded the order as delivered.
func (o OrderInfo) Delivered() bool { return o.DeliverState == DeliverStateDelivered }

// queryOrderBody has fixed JSON field order so request signing is deterministic.
type queryOrderBody struct {
	OpenID     string `json:"openid"`
	OfferID    string `json:"offer_id"`
	TS         int64  `json:"ts"`
	ZoneID     string `json:"zone_id"`
	Env        int    `json:"env"`
	OutTradeNo string `json:"out_trade_no"`
	BizID      int    `json:"biz_id"`
}

type queryOrderResponse struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
	OrderInfo
}

// QueryOrder queries one order's payment and delivery state through WeChat's pay_v2.queryOrder
// endpoint (POST /wxa/game/queryorderinfo) for reconciliation when a push notification was missed
// or delayed. It signs pay_sig with AppKey over "/wxa/game/queryorderinfo&" + body and signature
// with SessionKey over body. Errors never echo AppKey, SessionKey or access_token.
func (c *Client) QueryOrder(ctx context.Context, req QueryOrderRequest) (OrderInfo, error) {
	if c == nil || c.AppKey == "" || c.OfferID == "" || c.AccessToken == nil {
		return OrderInfo{}, fmt.Errorf("%w: client needs AppKey, OfferID and AccessToken", ErrInvalid)
	}
	if c.Env != EnvProduction && c.Env != EnvSandbox {
		return OrderInfo{}, fmt.Errorf("%w: unknown environment %d", ErrInvalid, c.Env)
	}
	if req.OpenID == "" || req.SessionKey == "" {
		return OrderInfo{}, fmt.Errorf("%w: query needs OpenID and SessionKey", ErrInvalid)
	}
	if !validOutTradeNo(req.OutTradeNo) {
		return OrderInfo{}, fmt.Errorf("%w: invalid OutTradeNo %q", ErrInvalid, req.OutTradeNo)
	}
	bizID := req.BizID
	if bizID == 0 {
		bizID = BizGoods
	}
	if bizID != BizCurrency && bizID != BizGoods {
		return OrderInfo{}, fmt.Errorf("%w: unknown BizID %d", ErrInvalid, req.BizID)
	}
	zoneID := req.ZoneID
	if zoneID == "" {
		zoneID = "1"
	}

	token, err := c.AccessToken(ctx)
	if err != nil {
		return OrderInfo{}, fmt.Errorf("wechatpay: access token: %w", err)
	}
	if strings.TrimSpace(token) == "" {
		return OrderInfo{}, fmt.Errorf("%w: empty access token", ErrInvalid)
	}

	now := c.Now
	if now == nil {
		now = time.Now
	}
	bodyBytes, err := json.Marshal(queryOrderBody{
		OpenID:     req.OpenID,
		OfferID:    c.OfferID,
		TS:         now().Unix(),
		ZoneID:     zoneID,
		Env:        c.Env,
		OutTradeNo: req.OutTradeNo,
		BizID:      bizID,
	})
	if err != nil {
		return OrderInfo{}, err
	}
	bodyStr := string(bodyBytes)
	paySig := hmacHex(c.AppKey, queryOrderPath+"&"+bodyStr)
	sig := hmacHex(req.SessionKey, bodyStr)

	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultAPIBaseURL
	}
	u, err := url.Parse(base + queryOrderPath)
	if err != nil {
		return OrderInfo{}, fmt.Errorf("%w: base URL: %v", ErrInvalid, err)
	}
	q := u.Query()
	q.Set("access_token", token)
	q.Set("signature", sig)
	q.Set("sig_method", "hmac_sha256")
	q.Set("pay_sig", paySig)
	u.RawQuery = q.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return OrderInfo{}, fmt.Errorf("wechatpay: build query request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	hc := c.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: defaultQueryTimeout}
	}
	resp, err := hc.Do(httpReq)
	if err != nil {
		// Unwrap *url.Error so access_token in the query string never leaks into error logs.
		var ue *url.Error
		if errors.As(err, &ue) && ue.Err != nil {
			return OrderInfo{}, fmt.Errorf("wechatpay: query order request: %w", ue.Err)
		}
		return OrderInfo{}, fmt.Errorf("wechatpay: query order request failed")
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxQueryResponseBytes+1))
	if err != nil {
		return OrderInfo{}, fmt.Errorf("wechatpay: read query order response: %w", err)
	}
	if len(raw) > maxQueryResponseBytes {
		return OrderInfo{}, fmt.Errorf("wechatpay: query order response exceeds %d bytes", maxQueryResponseBytes)
	}
	if resp.StatusCode != http.StatusOK {
		return OrderInfo{}, fmt.Errorf("wechatpay: query order HTTP %d", resp.StatusCode)
	}

	var out queryOrderResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return OrderInfo{}, fmt.Errorf("wechatpay: decode query order response: %w", err)
	}
	if out.ErrCode != 0 {
		return OrderInfo{}, &APIError{Code: out.ErrCode, Message: out.ErrMsg}
	}
	return out.OrderInfo, nil
}
