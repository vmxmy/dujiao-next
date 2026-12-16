package zovoclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
)

const (
	openAPIPrefix   = "/openapi/v1"
	maxResponseSize = 4 << 20
	defaultTimeout  = 180 * time.Second
)

// Client 是卡台 Open API 的 HTTP 实现；凭据随每次调用传入。
type Client struct {
	http *http.Client
}

var _ zovocardcontract.Provider = (*Client)(nil)

// New 创建客户端；httpClient 为 nil 时使用带整体超时的默认客户端。
func New(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultTimeout}
	}
	return &Client{http: httpClient}
}

type envelope struct {
	Code      int             `json:"code"`
	Msg       string          `json:"msg"`
	ErrorCode string          `json:"error_code"`
	Data      json.RawMessage `json:"data"`
}

func (c *Client) ListPlans(ctx context.Context, creds zovocardcontract.Credentials) (*zovocardcontract.PlanCatalog, error) {
	data, err := c.do(ctx, creds, http.MethodGet, "/gpt-direct/plans", nil, "")
	if err != nil {
		return nil, err
	}
	var raw struct {
		Plans    map[string]map[string]any        `json:"plans"`
		Registry []registryItem                   `json:"registry"`
		Regions  []zovocardcontract.PaymentRegion `json:"payment_regions"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, invalidResponse(http.StatusOK, err)
	}
	return &zovocardcontract.PlanCatalog{Plans: mergePlans(raw.Plans, raw.Registry), PaymentRegions: raw.Regions}, nil
}

func (c *Client) GetBalance(ctx context.Context, creds zovocardcontract.Credentials) (*zovocardcontract.Balance, error) {
	data, err := c.do(ctx, creds, http.MethodGet, "/balance", nil, "")
	if err != nil {
		return nil, err
	}
	var raw struct {
		Balance          json.Number `json:"balance"`
		SpendableBalance json.Number `json:"spendable_balance"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, invalidResponse(http.StatusOK, err)
	}
	return &zovocardcontract.Balance{Balance: raw.Balance.String(), SpendableBalance: raw.SpendableBalance.String()}, nil
}

func (c *Client) ListCDKs(ctx context.Context, creds zovocardcontract.Credentials, query zovocardcontract.ListCDKsQuery) (*zovocardcontract.CDKPage, error) {
	values := url.Values{}
	values.Set("page", strconv.Itoa(query.Page))
	values.Set("page_size", strconv.Itoa(query.PageSize))
	if query.Status != "" {
		values.Set("status", query.Status)
	}
	if query.Plan != "" {
		values.Set("plan", query.Plan)
	}
	return c.fetchCDKPage(ctx, creds, values)
}

// FindCDK 与卡台自己的 CDK 站点一样用 q=<id> 查单张码，且不带状态过滤，再只保留 ID 完全相等的那一项。
func (c *Client) FindCDK(ctx context.Context, creds zovocardcontract.Credentials, providerCDKID int64) (*zovocardcontract.CDK, error) {
	values := url.Values{}
	values.Set("page", "1")
	values.Set("page_size", "5")
	values.Set("q", strconv.FormatInt(providerCDKID, 10))
	page, err := c.fetchCDKPage(ctx, creds, values)
	if err != nil {
		return nil, err
	}
	for i := range page.Items {
		if page.Items[i].ID == providerCDKID {
			return &page.Items[i], nil
		}
	}
	return nil, nil
}

func (c *Client) fetchCDKPage(ctx context.Context, creds zovocardcontract.Credentials, values url.Values) (*zovocardcontract.CDKPage, error) {
	data, err := c.do(ctx, creds, http.MethodGet, "/gpt-direct/cdks?"+values.Encode(), nil, "")
	if err != nil {
		return nil, err
	}
	var raw struct {
		List  []cdkItem   `json:"list"`
		Total json.Number `json:"total"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, invalidResponse(http.StatusOK, err)
	}
	total, _ := strconv.ParseFloat(raw.Total.String(), 64)
	items := make([]zovocardcontract.CDK, 0, len(raw.List))
	for _, item := range raw.List {
		items = append(items, item.toCDK())
	}
	return &zovocardcontract.CDKPage{Items: items, Total: int(total)}, nil
}

func (c *Client) IssueCDKs(ctx context.Context, creds zovocardcontract.Credentials, request zovocardcontract.IssueRequest, idempotencyKey string) ([]zovocardcontract.CDK, error) {
	body := map[string]any{
		"plan":              request.Plan,
		"count":             request.Count,
		"funding_confirmed": true,
	}
	if request.PaymentCountry != "" {
		body["payment_country"] = request.PaymentCountry
	}
	data, err := c.do(ctx, creds, http.MethodPost, "/gpt-direct/cdks", body, idempotencyKey)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Issued []cdkItem `json:"issued"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		// 2xx 但读不出发码结果：卡台可能已扣费，必须按结果不明处理。
		return nil, invalidResponse(http.StatusOK, err)
	}
	issued := make([]zovocardcontract.CDK, 0, len(raw.Issued))
	for _, item := range raw.Issued {
		issued = append(issued, item.toCDK())
	}
	return issued, nil
}

// DisableCDKs 只信 data.disabled：卡台逐项处理，200 不代表全部成功，failed 的字段没有文档，不解析。
func (c *Client) DisableCDKs(ctx context.Context, creds zovocardcontract.Credentials, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	data, err := c.do(ctx, creds, http.MethodPost, "/gpt-direct/cdks/batch-disable", map[string]any{"ids": ids}, "")
	if err != nil {
		return nil, err
	}
	var raw struct {
		Disabled []int64 `json:"disabled"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		// 2xx 但读不出停用结果：卡台可能已停用，必须按结果不明处理。
		return nil, invalidResponse(http.StatusOK, err)
	}
	return raw.Disabled, nil
}

func (c *Client) do(ctx context.Context, creds zovocardcontract.Credentials, method, path string, body any, idempotencyKey string) (json.RawMessage, error) {
	if strings.TrimSpace(creds.APIKey) == "" {
		return nil, &zovocardcontract.ProviderError{HTTPStatus: http.StatusUnauthorized, Message: "api key is empty"}
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode zovocard request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(creds.BaseURL, "/")+openAPIPrefix+path, reader)
	if err != nil {
		return nil, fmt.Errorf("build zovocard request: %w", err)
	}
	req.Header.Set("X-API-Key", creds.APIKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &zovocardcontract.ProviderError{Message: sanitizeTransportError(err), Uncertain: true}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, &zovocardcontract.ProviderError{HTTPStatus: resp.StatusCode, Message: "read response failed", Uncertain: true}
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, invalidResponse(resp.StatusCode, err)
	}
	if resp.StatusCode >= http.StatusBadRequest || env.Code != 0 {
		return nil, &zovocardcontract.ProviderError{
			HTTPStatus: resp.StatusCode,
			Code:       env.Code,
			ErrorCode:  env.ErrorCode,
			Message:    env.Msg,
			Uncertain:  isUncertainStatus(resp.StatusCode),
		}
	}
	return env.Data, nil
}

// isUncertainStatus：5xx 与 409（同一幂等键仍在处理）都不能断定卡台未处理请求。
func isUncertainStatus(status int) bool {
	return status >= http.StatusInternalServerError || status == http.StatusConflict
}

func invalidResponse(status int, cause error) error {
	return &zovocardcontract.ProviderError{
		HTTPStatus: status,
		Message:    "invalid response: " + cause.Error(),
		Uncertain:  status < http.StatusBadRequest || isUncertainStatus(status),
	}
}

// sanitizeTransportError 去掉错误里的完整 URL，只保留错误类别。
func sanitizeTransportError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return "request timeout"
		}
		return "request failed: " + urlErr.Err.Error()
	}
	return "request failed"
}

type registryItem struct {
	Key                 string `json:"key"`
	Label               string `json:"label"`
	SortOrder           int    `json:"sort_order"`
	IsCredit            bool   `json:"is_credit"`
	CheckoutCurrency    string `json:"checkout_currency"`
	CheckoutAmountMinor int64  `json:"checkout_amount_minor"`
}

type cdkItem struct {
	ID             int64  `json:"id"`
	Plan           string `json:"plan"`
	Code           string `json:"code"`
	FullCode       string `json:"full_code"`
	CodePrefix     string `json:"code_prefix"`
	Status         string `json:"status"`
	PaymentCountry string `json:"payment_country"`
	FeeAmountMinor int64  `json:"fee_amount_minor"`
}

// toCDK 选出完整码；只返回前缀（极早期仅存哈希的码）时 Code 为空。
func (item cdkItem) toCDK() zovocardcontract.CDK {
	prefix := strings.TrimSpace(item.CodePrefix)
	code := ""
	for _, candidate := range []string{item.FullCode, item.Code} {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" && candidate != prefix && len(candidate) > len(prefix) {
			code = candidate
			break
		}
	}
	return zovocardcontract.CDK{
		ID:             item.ID,
		Code:           code,
		Plan:           item.Plan,
		Status:         item.Status,
		PaymentCountry: strings.ToUpper(strings.TrimSpace(item.PaymentCountry)),
		FeeMinor:       item.FeeAmountMinor,
	}
}

// mergePlans 以 registry 的顺序和文案为准，费用与启用状态取自 plans。
func mergePlans(plans map[string]map[string]any, registry []registryItem) []zovocardcontract.Plan {
	merged := make([]zovocardcontract.Plan, 0, len(plans))
	seen := make(map[string]bool, len(registry))
	for _, entry := range registry {
		info, ok := plans[entry.Key]
		if !ok {
			continue
		}
		seen[entry.Key] = true
		plan := planFromInfo(entry.Key, info)
		if entry.Label != "" {
			plan.Label = entry.Label
		}
		plan.SortOrder = entry.SortOrder
		plan.IsCredit = entry.IsCredit
		plan.CheckoutCurrency = entry.CheckoutCurrency
		plan.CheckoutAmountMinor = entry.CheckoutAmountMinor
		merged = append(merged, plan)
	}
	rest := make([]string, 0)
	for key := range plans {
		if !seen[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		merged = append(merged, planFromInfo(key, plans[key]))
	}
	return merged
}

func planFromInfo(key string, info map[string]any) zovocardcontract.Plan {
	plan := zovocardcontract.Plan{Key: key, Label: key, Enabled: true}
	if label, _ := info["label"].(string); label != "" {
		plan.Label = label
	}
	if enabled, ok := info["enabled"].(bool); ok {
		plan.Enabled = enabled
	}
	for _, field := range []string{"serviceFeeUsdMinor", "service_fee_usd_minor"} {
		if fee, ok := info[field].(float64); ok {
			plan.ServiceFeeUSDMinor = int64(fee)
			break
		}
	}
	return plan
}
