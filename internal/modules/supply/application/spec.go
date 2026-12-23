package application

import (
	"strings"

	"github.com/dujiao-next/internal/constants"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

func (s *Service) ListAccountTypes() ([]supplydomain.AccountType, error) {
	return s.store.ListAccountTypes()
}

// ListSpecs 返回后台配置的全部可供货规格。
func (s *Service) ListSpecs() ([]SpecView, error) {
	return s.specViews(false)
}

// ListOpenSpecs 返回供应商可以选择的规格，只含商品名、规格名与录入模板。
func (s *Service) ListOpenSpecs() ([]OpenSpecView, error) {
	specs, err := s.specViews(true)
	if err != nil {
		return nil, err
	}
	open := make([]OpenSpecView, 0, len(specs))
	for _, spec := range specs {
		if !spec.Available || spec.AccountType == nil {
			continue
		}
		open = append(open, OpenSpecView{ID: spec.ID, ProductLabel: spec.ProductLabel, AccountType: *spec.AccountType})
	}
	return open, nil
}

func (s *Service) specViews(enabledOnly bool) ([]SpecView, error) {
	specs, err := s.store.ListSpecs(enabledOnly)
	if err != nil {
		return nil, err
	}
	skuIDs := make([]uint, 0, len(specs))
	productIDs := make([]uint, 0, len(specs))
	for _, spec := range specs {
		skuIDs = append(skuIDs, spec.SKUID)
		productIDs = append(productIDs, spec.ProductID)
	}
	labels, err := s.loadLabels(productIDs, skuIDs)
	if err != nil {
		return nil, err
	}
	accountTypes, err := s.latestAccountTypes()
	if err != nil {
		return nil, err
	}
	views := make([]SpecView, 0, len(specs))
	for _, spec := range specs {
		view := SpecView{Spec: spec, ProductLabel: labels.label(spec.ProductID, spec.SKUID), Available: labels.acceptsSupply(spec.ProductID, spec.SKUID)}
		if accountType, ok := accountTypes[spec.AccountTypeCode]; ok {
			view.AccountType = &accountType
		}
		views = append(views, view)
	}
	return views, nil
}

func (s *Service) CreateSpec(input SpecInput) (*supplydomain.Spec, error) {
	spec := &supplydomain.Spec{
		ProductID:       input.ProductID,
		SKUID:           input.SKUID,
		AccountTypeCode: strings.TrimSpace(input.AccountTypeCode),
		Enabled:         input.Enabled,
	}
	days := supplydomain.DefaultDelistDays
	if input.DelistDays != nil {
		days = *input.DelistDays
	}
	if !supplydomain.ValidDelistDays(days) {
		return nil, supplycontract.ErrDelistDaysInvalid
	}
	spec.DelistDays = &days
	if _, err := s.accountTypeForSpec(*spec); err != nil {
		return nil, err
	}
	if err := s.checkRestock(*spec); err != nil {
		return nil, err
	}
	err := s.store.WithinTransaction(func(tx supplycontract.Store) error {
		if spec.Enabled {
			if err := reserveSKU(tx, spec.SKUID); err != nil {
				return err
			}
		}
		return tx.CreateSpec(spec)
	})
	if err != nil {
		return nil, err
	}
	return spec, nil
}

// checkRestock 拒绝把仍绑定卡台补货的 SKU 开放供货，避免继续购买无法入库的卡密。
func (s *Service) checkRestock(spec supplydomain.Spec) error {
	if !spec.Enabled {
		return nil
	}
	bound, err := s.restock.HasRestockBinding(spec.ProductID, spec.SKUID)
	if err != nil {
		return err
	}
	if bound {
		return supplycontract.ErrSKUHasRestock
	}
	return nil
}

// UpdateSpec 调整账号类型、开关与临期天数；已录入的成品号继续使用录入时的模板，已上架的号按新天数重算可售期限。
func (s *Service) UpdateSpec(id uint, input UpdateSpecInput) error {
	spec, err := s.store.SpecByID(id)
	if err != nil {
		return err
	}
	if spec == nil {
		return supplycontract.ErrSpecNotFound
	}
	updated := *spec
	updated.AccountTypeCode = strings.TrimSpace(input.AccountTypeCode)
	updated.Enabled = input.Enabled
	days := spec.DelistBeforeDays()
	if input.DelistDays != nil {
		days = *input.DelistDays
	}
	if !supplydomain.ValidDelistDays(days) {
		return supplycontract.ErrDelistDaysInvalid
	}
	// 商品已删除或改成人工交付时，仍要允许后台关闭供货。
	if updated.Enabled {
		if _, err := s.accountTypeForSpec(updated); err != nil {
			return err
		}
	} else if accountType, err := s.store.LatestAccountType(updated.AccountTypeCode); err != nil {
		return err
	} else if accountType == nil {
		return supplycontract.ErrAccountTypeNotFound
	}
	if !spec.Enabled {
		if err := s.checkRestock(updated); err != nil {
			return err
		}
	}
	return s.store.WithinTransaction(func(tx supplycontract.Store) error {
		if updated.Enabled && !spec.Enabled {
			if err := reserveSKU(tx, updated.SKUID); err != nil {
				return err
			}
		} else if _, err := tx.LockSKU(updated.SKUID); err != nil {
			return err
		}
		if err := tx.UpdateSpec(id, updated.AccountTypeCode, updated.Enabled, days); err != nil {
			return err
		}
		return applyDelistDays(tx, updated.SKUID, days)
	})
}

// openSpec 读取仍开放供货的规格及其最新模板。
func (s *Service) openSpec(id uint) (*supplydomain.Spec, *supplydomain.AccountType, error) {
	spec, err := s.store.SpecByID(id)
	if err != nil {
		return nil, nil, err
	}
	if spec == nil || !spec.Enabled {
		return nil, nil, supplycontract.ErrSpecNotFound
	}
	accountType, err := s.accountTypeForSpec(*spec)
	if err != nil {
		return nil, nil, err
	}
	return spec, accountType, nil
}

// accountTypeForSpec 确认 SKU 属于自动交付商品且已启用，并返回账号类型的最新模板。
func (s *Service) accountTypeForSpec(spec supplydomain.Spec) (*supplydomain.AccountType, error) {
	labels, err := s.loadLabels([]uint{spec.ProductID}, []uint{spec.SKUID})
	if err != nil {
		return nil, err
	}
	if !labels.acceptsSupply(spec.ProductID, spec.SKUID) {
		return nil, supplycontract.ErrSpecTargetInvalid
	}
	accountType, err := s.store.LatestAccountType(spec.AccountTypeCode)
	if err != nil {
		return nil, err
	}
	if accountType == nil {
		return nil, supplycontract.ErrAccountTypeNotFound
	}
	return accountType, nil
}

func (s *Service) latestAccountTypes() (map[string]supplydomain.AccountType, error) {
	all, err := s.store.ListAccountTypes()
	if err != nil {
		return nil, err
	}
	latest := make(map[string]supplydomain.AccountType, len(all))
	for _, accountType := range all {
		if accountType.Version > latest[accountType.Code].Version {
			latest[accountType.Code] = accountType
		}
	}
	return latest, nil
}

type catalogLabels struct {
	products map[uint]productdomain.Product
	skus     map[uint]productdomain.ProductSKU
}

func (s *Service) loadLabels(productIDs, skuIDs []uint) (catalogLabels, error) {
	products, err := s.products.ListByIDs(unique(productIDs))
	if err != nil {
		return catalogLabels{}, err
	}
	skus, err := s.skus.ListByIDs(unique(skuIDs))
	if err != nil {
		return catalogLabels{}, err
	}
	labels := catalogLabels{
		products: make(map[uint]productdomain.Product, len(products)),
		skus:     make(map[uint]productdomain.ProductSKU, len(skus)),
	}
	for _, product := range products {
		labels.products[product.ID] = product
	}
	for _, sku := range skus {
		labels.skus[sku.ID] = sku
	}
	return labels, nil
}

func (l catalogLabels) label(productID, skuID uint) ProductLabel {
	return ProductLabel{ProductTitle: l.products[productID].TitleJSON, SKUSpecValues: l.skus[skuID].SpecValuesJSON}
}

func (l catalogLabels) acceptsSupply(productID, skuID uint) bool {
	product, ok := l.products[productID]
	if !ok || strings.TrimSpace(product.FulfillmentType) != constants.FulfillmentTypeAuto {
		return false
	}
	sku, ok := l.skus[skuID]
	return ok && sku.ProductID == productID && sku.IsActive
}
