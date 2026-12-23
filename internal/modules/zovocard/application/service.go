package application

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/dujiao-next/internal/crypto"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

const (
	providerQueryTimeout = 20 * time.Second
	// providerIssueTimeout 对齐卡台发码最长处理时间；超时后任务进入「结果不明」。
	providerIssueTimeout = 170 * time.Second
	maxAPIKeyLength      = 256
)

// Dependencies 是卡台导入服务的装配依赖。
type Dependencies struct {
	Configs      zovocardcontract.ConfigRepository
	Bindings     zovocardcontract.BindingRepository
	Jobs         zovocardcontract.JobRepository
	ImportedCDKs zovocardcontract.ImportedCDKRepository
	Transactions zovocardcontract.UnitOfWork
	Products     zovocardcontract.ProductReader
	SKUs         zovocardcontract.SKUReader
	SupplySKUs   zovocardcontract.SupplySKUReader
	Inventory    zovocardcontract.InventoryCounter
	Provider     zovocardcontract.Provider
	AppSecretKey string
	Now          func() time.Time

	ReconcileStates zovocardcontract.ReconcileStateRepository
	HeldStock       zovocardcontract.HeldStockReader
	Secrets         zovocardcontract.SecretStateReader
	// Notifier 为 nil 时对账照常运行，只是不发告警。
	Notifier zovocardcontract.AlertNotifier
}

// Service 管理卡台接入配置、SKU 绑定、导入任务与自动补货。
type Service struct {
	configs      zovocardcontract.ConfigRepository
	bindings     zovocardcontract.BindingRepository
	jobs         zovocardcontract.JobRepository
	importedCDKs zovocardcontract.ImportedCDKRepository
	transactions zovocardcontract.UnitOfWork
	products     zovocardcontract.ProductReader
	skus         zovocardcontract.SKUReader
	supplySKUs   zovocardcontract.SupplySKUReader
	inventory    zovocardcontract.InventoryCounter
	provider     zovocardcontract.Provider
	encryptKey   []byte
	now          func() time.Time

	reconcileStates zovocardcontract.ReconcileStateRepository
	heldStock       zovocardcontract.HeldStockReader
	secrets         zovocardcontract.SecretStateReader
	notifier        zovocardcontract.AlertNotifier
}

// NewService 创建卡台导入服务。
func NewService(deps Dependencies) *Service {
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		configs:      deps.Configs,
		bindings:     deps.Bindings,
		jobs:         deps.Jobs,
		importedCDKs: deps.ImportedCDKs,
		transactions: deps.Transactions,
		products:     deps.Products,
		skus:         deps.SKUs,
		supplySKUs:   deps.SupplySKUs,
		inventory:    deps.Inventory,
		provider:     deps.Provider,
		encryptKey:   crypto.DeriveKey(deps.AppSecretKey),
		now:          now,

		reconcileStates: deps.ReconcileStates,
		heldStock:       deps.HeldStock,
		secrets:         deps.Secrets,
		notifier:        deps.Notifier,
	}
}

// GetConfig 返回脱敏后的接入配置。
func (s *Service) GetConfig() (*ConfigView, error) {
	config, err := s.configs.Get()
	if err != nil {
		return nil, err
	}
	if config == nil {
		return &ConfigView{BaseURL: zovocarddomain.DefaultBaseURL}, nil
	}
	updatedAt := config.UpdatedAt
	return &ConfigView{
		BaseURL:           config.BaseURL,
		HasAPIKey:         config.HasAPIKey(),
		APIKeyHint:        config.APIKeyHint,
		CheckoutCurrency:  config.CheckoutCurrency,
		CheckoutMinorPerU: config.CheckoutMinorPerU,
		UpdatedAt:         &updatedAt,
	}, nil
}

// SaveConfig 保存接入配置，API Key 以 AES-GCM 加密存储。
func (s *Service) SaveConfig(input SaveConfigInput) (*ConfigView, error) {
	baseURL, err := normalizeBaseURL(input.BaseURL)
	if err != nil {
		return nil, err
	}
	apiKey := strings.TrimSpace(input.APIKey)
	if len(apiKey) > maxAPIKeyLength || strings.ContainsAny(apiKey, " \t\r\n") {
		return nil, zovocardcontract.ErrConfigInvalid
	}
	currency := strings.TrimSpace(input.CheckoutCurrency)
	if (currency != "" && !isCurrencyCode(currency)) || input.CheckoutMinorPerU < 0 {
		return nil, zovocardcontract.ErrConfigInvalid
	}
	config, err := s.configs.Get()
	if err != nil {
		return nil, err
	}
	if config == nil {
		config = &zovocarddomain.Config{}
	}
	if apiKey == "" && !config.HasAPIKey() {
		return nil, zovocardcontract.ErrConfigInvalid
	}
	updated := *config
	updated.BaseURL = baseURL
	updated.CheckoutCurrency = currency
	updated.CheckoutMinorPerU = input.CheckoutMinorPerU
	if apiKey != "" {
		cipher, err := crypto.Encrypt(s.encryptKey, apiKey)
		if err != nil {
			return nil, fmt.Errorf("encrypt zovocard api key: %w", err)
		}
		updated.APIKeyCipher = cipher
		updated.APIKeyHint = apiKeyHint(apiKey)
	}
	if err := s.configs.Save(&updated); err != nil {
		return nil, err
	}
	return s.GetConfig()
}

// TestConnection 用已保存的配置读取套餐和余额。
func (s *Service) TestConnection(ctx context.Context) (*ConnectionCheck, error) {
	creds, err := s.credentials()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, providerQueryTimeout)
	defer cancel()
	catalog, err := s.provider.ListPlans(ctx, creds)
	if err != nil {
		return nil, wrapQueryError(err)
	}
	balance, err := s.provider.GetBalance(ctx, creds)
	if err != nil {
		return nil, wrapQueryError(err)
	}
	return &ConnectionCheck{PlanCount: len(catalog.Plans), Balance: balance}, nil
}

// ListPlans 返回卡台可发码套餐，供绑定时选择。
func (s *Service) ListPlans(ctx context.Context) (*zovocardcontract.PlanCatalog, error) {
	creds, err := s.credentials()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, providerQueryTimeout)
	defer cancel()
	catalog, err := s.provider.ListPlans(ctx, creds)
	if err != nil {
		return nil, wrapQueryError(err)
	}
	return catalog, nil
}

func (s *Service) credentials() (zovocardcontract.Credentials, error) {
	config, err := s.configs.Get()
	if err != nil {
		return zovocardcontract.Credentials{}, err
	}
	return s.credentialsOf(config)
}

func (s *Service) credentialsOf(config *zovocarddomain.Config) (zovocardcontract.Credentials, error) {
	if !config.HasAPIKey() {
		return zovocardcontract.Credentials{}, zovocardcontract.ErrNotConfigured
	}
	apiKey, err := crypto.Decrypt(s.encryptKey, config.APIKeyCipher)
	if err != nil {
		return zovocardcontract.Credentials{}, fmt.Errorf("decrypt zovocard api key: %w", err)
	}
	return zovocardcontract.Credentials{BaseURL: config.BaseURL, APIKey: apiKey}, nil
}

func normalizeBaseURL(raw string) (string, error) {
	value := strings.TrimRight(strings.TrimSpace(raw), "/")
	if value == "" {
		return zovocarddomain.DefaultBaseURL, nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", zovocardcontract.ErrConfigInvalid
	}
	return strings.TrimSuffix(strings.TrimSuffix(value, "/openapi/v1"), "/openapi"), nil
}

func isCurrencyCode(value string) bool {
	if len(value) != 3 {
		return false
	}
	for _, r := range value {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func apiKeyHint(apiKey string) string {
	if len(apiKey) <= 8 {
		return "****"
	}
	return apiKey[:3] + "…" + apiKey[len(apiKey)-4:]
}

// wrapQueryError 用于只读查询：网络或 5xx 错误表示连不上卡台，不涉及扣费，也不产生任务。
func wrapQueryError(err error) error {
	var providerErr *zovocardcontract.ProviderError
	if errors.As(err, &providerErr) && providerErr.Uncertain {
		return fmt.Errorf("%w: %w", zovocardcontract.ErrProviderUnreachable, err)
	}
	return wrapProviderError(err)
}

// wrapProviderError 让调用方既能用 errors.Is 区分类别，又能用 errors.As 取卡台原始错误。
func wrapProviderError(err error) error {
	var providerErr *zovocardcontract.ProviderError
	if !errors.As(err, &providerErr) {
		return err
	}
	if providerErr.Uncertain {
		return fmt.Errorf("%w: %w", zovocardcontract.ErrProviderUncertain, err)
	}
	return fmt.Errorf("%w: %w", zovocardcontract.ErrProviderRejected, err)
}
