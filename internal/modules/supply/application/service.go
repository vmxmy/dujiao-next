package application

import (
	"strings"
	"time"
	"unicode/utf8"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

// Dependencies 是供货服务的装配依赖。
type Dependencies struct {
	Store        supplycontract.Store
	Products     supplycontract.ProductReader
	SKUs         supplycontract.SKUReader
	Users        supplycontract.UserReader
	Cards        supplycontract.CardStateReader
	Restock      supplycontract.RestockChecker
	Alerts       supplycontract.AlertNotifier
	AppSecretKey string
	Now          func() time.Time
}

// Service 管理供应商、可供货规格、录入、审核、上架与凭据查看。
// 是否在售、已售以卡密行为准，本模块只负责生成和撤下这些行。
type Service struct {
	store    supplycontract.Store
	products supplycontract.ProductReader
	skus     supplycontract.SKUReader
	users    supplycontract.UserReader
	cards    supplycontract.CardStateReader
	restock  supplycontract.RestockChecker
	alerts   supplycontract.AlertNotifier
	vault    *vault
	clock    func() time.Time
}

// NewService 创建供货服务；缺少 app.secret_key 时返回错误，不会退化成明文存储。
func NewService(deps Dependencies) (*Service, error) {
	vault, err := newVault(deps.AppSecretKey)
	if err != nil {
		return nil, err
	}
	clock := deps.Now
	if clock == nil {
		clock = time.Now
	}
	return &Service{
		store:    deps.Store,
		products: deps.Products,
		skus:     deps.SKUs,
		users:    deps.Users,
		cards:    deps.Cards,
		restock:  deps.Restock,
		alerts:   deps.Alerts,
		vault:    vault,
		clock:    clock,
	}, nil
}

func (s *Service) now() time.Time { return s.clock().UTC() }

func requireReason(raw string) (string, error) {
	reason, err := optionalReason(raw)
	if err != nil {
		return "", err
	}
	if reason == "" {
		return "", supplycontract.ErrReasonRequired
	}
	return reason, nil
}

func optionalReason(raw string) (string, error) {
	reason := strings.TrimSpace(raw)
	if utf8.RuneCountInString(reason) > supplydomain.MaxReasonLength {
		return "", supplycontract.ErrReasonTooLong
	}
	return reason, nil
}

func unique(ids []uint) []uint {
	seen := make(map[uint]struct{}, len(ids))
	result := make([]uint, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok || id == 0 {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}
