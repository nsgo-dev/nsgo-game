package storeverify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultSteamPartnerBaseURL is Valve's production Steamworks Partner Web API origin.
	DefaultSteamPartnerBaseURL = "https://partner.steam-api.com"

	// Steam ISteamMicroTxn QueryTxn status strings.
	SteamTxnStatusInit                   = "Init"
	SteamTxnStatusApproved               = "Approved"
	SteamTxnStatusSucceeded              = "Succeeded"
	SteamTxnStatusFailed                 = "Failed"
	SteamTxnStatusRefunded               = "Refunded"
	SteamTxnStatusPartialRefund          = "PartialRefund"
	SteamTxnStatusChargedBack            = "ChargedBack"
	SteamTxnStatusRefundedSuspectedFraud = "RefundedSuspectedFraud"
	SteamTxnStatusRefundedFriendlyFraud  = "RefundedFriendlyFraud"

	// Well-known Steam ISteamMicroTxn error codes.
	SteamErrCodeOperationFailed    = 2
	SteamErrCodeInvalidParam       = 3
	SteamErrCodeInternalError      = 4
	SteamErrCodeUserNotApproved    = 5
	SteamErrCodeAlreadyCommitted   = 6
	SteamErrCodeUserNotLoggedIn    = 7
	SteamErrCodeCurrencyMismatch   = 8
	SteamErrCodeAccountUnavailable = 9
	SteamErrCodeDeniedByUser       = 10
	SteamErrCodeRestrictedCountry  = 11
	SteamErrCodeAgreementInactive  = 12
	SteamErrCodeInsufficientFunds  = 100
	SteamErrCodeTimeLimitExceeded  = 101
	SteamErrCodeAccountDisabled    = 102
	SteamErrCodePurchaseNotAllowed = 103
	SteamErrCodeDeniedFraud        = 104
	SteamErrCodeNoPaymentMethod    = 105
	SteamErrCodeSpendingLimit      = 106
	SteamErrCodeAlreadyRefunded    = 107

	maxSteamItemDescriptionLen = 128
)

// SteamAPIError reports a Failure result returned by Valve's ISteamMicroTxn Web API.
// Unwrap returns a sentinel error (ErrPurchaseConsumed, ErrPurchaseExpired,
// ErrPurchasePending, or ErrPurchaseRevoked) when the Steam error code maps to a
// known purchase failure state.
type SteamAPIError struct {
	Code        int
	Description string
	Err         error
}

// Error implements error.
func (e *SteamAPIError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("storeverify: steam microtxn error %d: %s", e.Code, e.Description)
	}
	return fmt.Sprintf("storeverify: steam microtxn error %d", e.Code)
}

// Unwrap returns the mapped sentinel error, if any.
func (e *SteamAPIError) Unwrap() error { return e.Err }

// SteamMicroTxnVerifier calls Valve's ISteamMicroTxn (or ISteamMicroTxnSandbox when
// Sandbox is true) Web API to initiate, finalize, query, and verify Steam microtransactions.
//
// A SteamMicroTxnVerifier is safe for concurrent use by multiple goroutines once configured.
type SteamMicroTxnVerifier struct {
	// WebAPIKey is the Steamworks Publisher Web API key. Required; never echoed in errors.
	WebAPIKey string
	// AppID is the Steamworks numeric application ID. Required.
	AppID uint32
	// Sandbox switches requests from ISteamMicroTxn to ISteamMicroTxnSandbox.
	// False by default (fail closed to production).
	Sandbox bool
	// BaseURL overrides DefaultSteamPartnerBaseURL (for tests or proxies).
	BaseURL string
	// HTTPClient performs outbound HTTP requests; nil uses a 10-second timeout client.
	HTTPClient *http.Client
}

// SteamTxnItem is one line item in a SteamInitTxnRequest.
type SteamTxnItem struct {
	ItemID      uint32
	Quantity    uint32
	Amount      int64 // Total price for Quantity units in minor currency units (e.g. cents).
	Description string
	Category    string
}

// SteamInitTxnRequest configures a call to ISteamMicroTxn/InitTxn/v3.
type SteamInitTxnRequest struct {
	OrderID     uint64
	SteamID     string // 64-bit SteamID as base-10 digits.
	Language    string // ISO 639-1 language code; defaults to "en".
	Currency    string // 3-letter uppercase ISO 4217 currency code (e.g. "USD").
	UserSession string // "client" (default) or "web".
	IPAddress   string // Required by Steam when UserSession == "web".
	Items       []SteamTxnItem
}

// SteamTxnResult is returned by InitTxn and FinalizeTxn.
type SteamTxnResult struct {
	OrderID  uint64
	TransID  uint64
	SteamURL string
}

// SteamTxnStatusItem is one line item returned by QueryTxn.
type SteamTxnStatusItem struct {
	ItemID     uint32
	Quantity   uint32
	Amount     int64
	VAT        int64
	ItemStatus string
}

// SteamTxnStatus is the transaction state returned by QueryTxn and VerifyTxn.
type SteamTxnStatus struct {
	OrderID  uint64
	TransID  uint64
	SteamID  string
	Status   string
	Currency string
	Time     time.Time
	Country  string
	USState  string
	Sandbox  bool
	Items    []SteamTxnStatusItem
}

// Succeeded reports whether Steam recorded the transaction as Succeeded.
func (s SteamTxnStatus) Succeeded() bool {
	return s.Status == SteamTxnStatusSucceeded
}

// Pending reports whether the transaction is still awaiting user approval or finalization.
func (s SteamTxnStatus) Pending() bool {
	return s.Status == SteamTxnStatusInit || s.Status == SteamTxnStatusApproved
}

// Revoked reports whether the transaction was refunded or charged back.
func (s SteamTxnStatus) Revoked() bool {
	switch s.Status {
	case SteamTxnStatusRefunded,
		SteamTxnStatusPartialRefund,
		SteamTxnStatusChargedBack,
		SteamTxnStatusRefundedSuspectedFraud,
		SteamTxnStatusRefundedFriendlyFraud:
		return true
	default:
		return false
	}
}

// ToTransaction converts a SteamTxnStatus into a storeverify.Transaction for economy crediting.
// When productID is empty and Items is non-empty, the first item's numeric ItemID is formatted as a string.
func (s SteamTxnStatus) ToTransaction(productID string) Transaction {
	txID := strconv.FormatUint(s.OrderID, 10)
	if s.OrderID == 0 && s.TransID != 0 {
		txID = strconv.FormatUint(s.TransID, 10)
	}
	qty := 1
	var totalAmount int64
	if len(s.Items) > 0 {
		if productID == "" {
			productID = strconv.FormatUint(uint64(s.Items[0].ItemID), 10)
		}
		if len(s.Items) == 1 && s.Items[0].Quantity > 0 {
			qty = int(s.Items[0].Quantity)
		}
		for _, item := range s.Items {
			totalAmount += item.Amount
		}
	}
	origTxID := ""
	if s.TransID != 0 {
		origTxID = strconv.FormatUint(s.TransID, 10)
	}
	env := EnvProduction
	if s.Sandbox {
		env = EnvSandbox
	}
	return Transaction{
		TransactionID:         txID,
		OriginalTransactionID: origTxID,
		ProductID:             productID,
		PurchaseDate:          s.Time,
		Quantity:              qty,
		AppAccountToken:       s.SteamID,
		Storefront:            s.Country,
		Price:                 totalAmount,
		Currency:              s.Currency,
		Environment:           env,
	}
}

// InitTxn creates a new microtransaction order via POST /{interface}/InitTxn/v3/.
func (v *SteamMicroTxnVerifier) InitTxn(ctx context.Context, req SteamInitTxnRequest) (SteamTxnResult, error) {
	if err := v.validateConfig(); err != nil {
		return SteamTxnResult{}, err
	}
	if req.OrderID == 0 {
		return SteamTxnResult{}, fmt.Errorf("%w: OrderID must be non-zero", ErrInvalidConfig)
	}
	if !validSteamID(req.SteamID) {
		return SteamTxnResult{}, fmt.Errorf("%w: invalid SteamID", ErrInvalidConfig)
	}
	if !validISO4217(req.Currency) {
		return SteamTxnResult{}, fmt.Errorf("%w: Currency must be a 3-letter uppercase ISO 4217 code", ErrInvalidConfig)
	}
	if len(req.Items) == 0 {
		return SteamTxnResult{}, fmt.Errorf("%w: at least one item is required", ErrInvalidConfig)
	}
	session := strings.TrimSpace(req.UserSession)
	if session == "" {
		session = "client"
	}
	if session != "client" && session != "web" {
		return SteamTxnResult{}, fmt.Errorf("%w: UserSession must be \"client\" or \"web\"", ErrInvalidConfig)
	}
	if session == "web" && strings.TrimSpace(req.IPAddress) == "" {
		return SteamTxnResult{}, fmt.Errorf("%w: IPAddress is required when UserSession is \"web\"", ErrInvalidConfig)
	}
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "en"
	}

	form := url.Values{
		"key":         {v.WebAPIKey},
		"orderid":     {strconv.FormatUint(req.OrderID, 10)},
		"steamid":     {req.SteamID},
		"appid":       {strconv.FormatUint(uint64(v.AppID), 10)},
		"itemcount":   {strconv.Itoa(len(req.Items))},
		"language":    {lang},
		"currency":    {req.Currency},
		"usersession": {session},
	}
	if req.IPAddress != "" {
		form.Set("ipaddress", req.IPAddress)
	}
	for i, item := range req.Items {
		if item.ItemID == 0 || item.Quantity == 0 || item.Amount <= 0 {
			return SteamTxnResult{}, fmt.Errorf("%w: item[%d] requires positive ItemID, Quantity, and Amount", ErrInvalidConfig, i)
		}
		desc := strings.TrimSpace(item.Description)
		if desc == "" || len(desc) > maxSteamItemDescriptionLen {
			return SteamTxnResult{}, fmt.Errorf("%w: item[%d] Description must be 1..%d bytes", ErrInvalidConfig, i, maxSteamItemDescriptionLen)
		}
		idx := strconv.Itoa(i)
		form.Set("itemid["+idx+"]", strconv.FormatUint(uint64(item.ItemID), 10))
		form.Set("qty["+idx+"]", strconv.FormatUint(uint64(item.Quantity), 10))
		form.Set("amount["+idx+"]", strconv.FormatInt(item.Amount, 10))
		form.Set("description["+idx+"]", desc)
		if item.Category != "" {
			form.Set("category["+idx+"]", item.Category)
		}
	}

	endpoint := fmt.Sprintf("%s/%s/InitTxn/v3/", v.baseURL(), v.ifaceName())
	params, err := v.doPost(ctx, endpoint, form)
	if err != nil {
		return SteamTxnResult{}, err
	}
	var out struct {
		OrderID  flexUint64 `json:"orderid"`
		TransID  flexUint64 `json:"transid"`
		SteamURL string     `json:"steamurl"`
	}
	if err := json.Unmarshal(params, &out); err != nil {
		return SteamTxnResult{}, fmt.Errorf("%w: decode InitTxn params: %v", ErrInvalidResponse, err)
	}
	return SteamTxnResult{
		OrderID:  uint64(out.OrderID),
		TransID:  uint64(out.TransID),
		SteamURL: out.SteamURL,
	}, nil
}

// FinalizeTxn commits a user-approved order via POST /{interface}/FinalizeTxn/v2/.
func (v *SteamMicroTxnVerifier) FinalizeTxn(ctx context.Context, orderID uint64) (SteamTxnResult, error) {
	if err := v.validateConfig(); err != nil {
		return SteamTxnResult{}, err
	}
	if orderID == 0 {
		return SteamTxnResult{}, fmt.Errorf("%w: orderID must be non-zero", ErrInvalidConfig)
	}
	form := url.Values{
		"key":     {v.WebAPIKey},
		"orderid": {strconv.FormatUint(orderID, 10)},
		"appid":   {strconv.FormatUint(uint64(v.AppID), 10)},
	}
	endpoint := fmt.Sprintf("%s/%s/FinalizeTxn/v2/", v.baseURL(), v.ifaceName())
	params, err := v.doPost(ctx, endpoint, form)
	if err != nil {
		return SteamTxnResult{}, err
	}
	var out struct {
		OrderID flexUint64 `json:"orderid"`
		TransID flexUint64 `json:"transid"`
	}
	if err := json.Unmarshal(params, &out); err != nil {
		return SteamTxnResult{}, fmt.Errorf("%w: decode FinalizeTxn params: %v", ErrInvalidResponse, err)
	}
	return SteamTxnResult{
		OrderID: uint64(out.OrderID),
		TransID: uint64(out.TransID),
	}, nil
}

// QueryTxn fetches the current transaction state via GET /{interface}/QueryTxn/v2/.
// At least one of orderID or transID must be non-zero.
func (v *SteamMicroTxnVerifier) QueryTxn(ctx context.Context, orderID, transID uint64) (SteamTxnStatus, error) {
	if err := v.validateConfig(); err != nil {
		return SteamTxnStatus{}, err
	}
	if orderID == 0 && transID == 0 {
		return SteamTxnStatus{}, fmt.Errorf("%w: orderID or transID is required", ErrInvalidConfig)
	}
	u, err := url.Parse(fmt.Sprintf("%s/%s/QueryTxn/v2/", v.baseURL(), v.ifaceName()))
	if err != nil {
		return SteamTxnStatus{}, fmt.Errorf("%w: base URL: %v", ErrInvalidConfig, err)
	}
	q := u.Query()
	q.Set("key", v.WebAPIKey)
	q.Set("appid", strconv.FormatUint(uint64(v.AppID), 10))
	if orderID != 0 {
		q.Set("orderid", strconv.FormatUint(orderID, 10))
	}
	if transID != 0 {
		q.Set("transid", strconv.FormatUint(transID, 10))
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return SteamTxnStatus{}, fmt.Errorf("%w: build QueryTxn request", ErrInvalidConfig)
	}
	params, err := v.doRequest(req)
	if err != nil {
		return SteamTxnStatus{}, err
	}
	var out struct {
		OrderID  flexUint64 `json:"orderid"`
		TransID  flexUint64 `json:"transid"`
		SteamID  string     `json:"steamid"`
		Status   string     `json:"status"`
		Currency string     `json:"currency"`
		Time     string     `json:"time"`
		Country  string     `json:"country"`
		USState  string     `json:"usstate"`
		Items    []struct {
			ItemID     flexUint64 `json:"itemid"`
			Quantity   flexUint64 `json:"qty"`
			Amount     flexInt64  `json:"amount"`
			VAT        flexInt64  `json:"vat"`
			ItemStatus string     `json:"itemstatus"`
		} `json:"items"`
	}
	if err := json.Unmarshal(params, &out); err != nil {
		return SteamTxnStatus{}, fmt.Errorf("%w: decode QueryTxn params: %v", ErrInvalidResponse, err)
	}
	var ts time.Time
	if out.Time != "" {
		t, err := time.Parse(time.RFC3339, out.Time)
		if err != nil {
			t, err = time.Parse("2006-01-02T15:04:05Z", out.Time)
			if err != nil {
				return SteamTxnStatus{}, fmt.Errorf("%w: parse QueryTxn time: %v", ErrInvalidResponse, err)
			}
		}
		ts = t.UTC()
	}
	items := make([]SteamTxnStatusItem, 0, len(out.Items))
	for _, it := range out.Items {
		if it.ItemID > math.MaxUint32 {
			return SteamTxnStatus{}, fmt.Errorf("%w: QueryTxn itemid %d overflows uint32", ErrInvalidResponse, it.ItemID)
		}
		if it.Quantity > math.MaxUint32 {
			return SteamTxnStatus{}, fmt.Errorf("%w: QueryTxn qty %d overflows uint32", ErrInvalidResponse, it.Quantity)
		}
		items = append(items, SteamTxnStatusItem{
			ItemID:     uint32(it.ItemID),
			Quantity:   uint32(it.Quantity),
			Amount:     int64(it.Amount),
			VAT:        int64(it.VAT),
			ItemStatus: it.ItemStatus,
		})
	}
	return SteamTxnStatus{
		OrderID:  uint64(out.OrderID),
		TransID:  uint64(out.TransID),
		SteamID:  out.SteamID,
		Status:   out.Status,
		Currency: out.Currency,
		Time:     ts,
		Country:  out.Country,
		USState:  out.USState,
		Sandbox:  v.Sandbox,
		Items:    items,
	}, nil
}

// VerifyTxn queries the transaction and enforces that it has succeeded.
// It returns the decoded SteamTxnStatus alongside ErrPurchaseRevoked for refunded or
// charged-back transactions, ErrPurchasePending for Init/Approved transactions, or
// ErrInvalidResponse for Failed or unrecognized statuses.
func (v *SteamMicroTxnVerifier) VerifyTxn(ctx context.Context, orderID, transID uint64) (SteamTxnStatus, error) {
	st, err := v.QueryTxn(ctx, orderID, transID)
	if err != nil {
		return SteamTxnStatus{}, err
	}
	switch {
	case st.Succeeded():
		return st, nil
	case st.Revoked():
		return st, fmt.Errorf("%w: steam transaction status %s", ErrPurchaseRevoked, st.Status)
	case st.Pending():
		return st, fmt.Errorf("%w: steam transaction status %s", ErrPurchasePending, st.Status)
	default:
		return st, fmt.Errorf("%w: steam transaction status %q", ErrInvalidResponse, st.Status)
	}
}

func (v *SteamMicroTxnVerifier) doPost(ctx context.Context, endpoint string, form url.Values) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("%w: build Steam request: %v", ErrInvalidConfig, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return v.doRequest(req)
}

func (v *SteamMicroTxnVerifier) doRequest(req *http.Request) (json.RawMessage, error) {
	resp, err := v.httpClient().Do(req)
	if err != nil {
		return nil, redactedTransportError("steam microtxn request", err)
	}
	defer resp.Body.Close()

	raw, err := readBoundedBody(resp.Body, maxStoreResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: read steam response: %v", ErrInvalidResponse, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("storeverify: steam microtxn HTTP %d", resp.StatusCode)
	}
	var env struct {
		Response *struct {
			Result string          `json:"result"`
			Params json.RawMessage `json:"params"`
			Error  *struct {
				Code flexInt64 `json:"errorcode"`
				Desc string    `json:"errordesc"`
			} `json:"error"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%w: decode steam envelope: %v", ErrInvalidResponse, err)
	}
	if env.Response == nil {
		return nil, fmt.Errorf("%w: missing steam response object", ErrInvalidResponse)
	}
	if env.Response.Result != "OK" {
		if env.Response.Error != nil {
			code := int(env.Response.Error.Code)
			return nil, &SteamAPIError{
				Code:        code,
				Description: env.Response.Error.Desc,
				Err:         mapSteamErrorCode(code),
			}
		}
		return nil, fmt.Errorf("%w: steam microtxn result %q", ErrInvalidResponse, env.Response.Result)
	}
	if isJSONNullOrEmpty(env.Response.Params) {
		return nil, fmt.Errorf("%w: missing steam response params", ErrInvalidResponse)
	}
	return env.Response.Params, nil
}

func mapSteamErrorCode(code int) error {
	switch code {
	case SteamErrCodeAlreadyCommitted:
		return ErrPurchaseConsumed
	case SteamErrCodeTimeLimitExceeded:
		return ErrPurchaseExpired
	case SteamErrCodeDeniedByUser, SteamErrCodeDeniedFraud, SteamErrCodeAlreadyRefunded:
		return ErrPurchaseRevoked
	case SteamErrCodeUserNotApproved:
		return ErrPurchasePending
	default:
		return nil
	}
}

func (v *SteamMicroTxnVerifier) validateConfig() error {
	if v == nil || strings.TrimSpace(v.WebAPIKey) == "" || v.AppID == 0 {
		return fmt.Errorf("%w: WebAPIKey and AppID are required", ErrInvalidConfig)
	}
	return nil
}

func (v *SteamMicroTxnVerifier) ifaceName() string {
	if v.Sandbox {
		return "ISteamMicroTxnSandbox"
	}
	return "ISteamMicroTxn"
}

func (v *SteamMicroTxnVerifier) baseURL() string {
	if s := strings.TrimRight(strings.TrimSpace(v.BaseURL), "/"); s != "" {
		return s
	}
	return DefaultSteamPartnerBaseURL
}

var defaultSteamHTTPClient = &http.Client{
	Timeout: defaultStoreHTTPTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("redirects are not allowed")
	},
}

func (v *SteamMicroTxnVerifier) httpClient() *http.Client {
	if v.HTTPClient == nil {
		return defaultSteamHTTPClient
	}
	hc := *v.HTTPClient
	hc.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("redirects are not allowed")
	}
	return &hc
}

func validSteamID(s string) bool {
	v, err := strconv.ParseUint(s, 10, 64)
	return err == nil && v != 0
}

func validISO4217(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := range 3 {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}
