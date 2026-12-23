package application

import (
	"errors"
	"strconv"
	"strings"

	"github.com/dujiao-next/internal/constants"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
)

// ListBindings 返回绑定列表及每个 SKU 当前可用库存。
func (s *Service) ListBindings(page, pageSize int) ([]BindingView, int64, error) {
	bindings, total, err := s.bindings.List(page, pageSize)
	if err != nil {
		return nil, 0, err
	}
	views := make([]BindingView, 0, len(bindings))
	for _, binding := range bindings {
		available, err := s.inventory.CountAvailable(binding.ProductID, binding.SKUID)
		if err != nil {
			return nil, 0, err
		}
		views = append(views, toBindingView(binding, available))
	}
	return views, total, nil
}

// CreateBinding 绑定一个自动交付 SKU 到卡台套餐；同一 SKU 只能绑定一次。
func (s *Service) CreateBinding(input BindingInput) (*zovocarddomain.Binding, error) {
	binding := bindingFromInput(input)
	if err := s.validateBinding(&binding); err != nil {
		return nil, err
	}
	existing, err := s.bindings.GetBySKU(binding.ProductID, binding.SKUID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, zovocardcontract.ErrBindingExists
	}
	if err := s.bindings.Create(&binding); err != nil {
		return nil, err
	}
	return &binding, nil
}

// UpdateBinding 修改套餐与补货规则；绑定的商品和 SKU 不可修改。
func (s *Service) UpdateBinding(id uint, input BindingInput) (*zovocarddomain.Binding, error) {
	existing, err := s.bindings.GetByID(id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, zovocardcontract.ErrBindingNotFound
	}
	updated := bindingFromInput(input)
	updated.ID = existing.ID
	updated.ProductID = existing.ProductID
	updated.SKUID = existing.SKUID
	updated.CreatedAt = existing.CreatedAt
	if err := s.validateBinding(&updated); err != nil {
		return nil, err
	}
	if err := s.bindings.Update(&updated); err != nil {
		return nil, err
	}
	return &updated, nil
}

// DeleteBinding 删除绑定；已入库的卡密与导入记录保留。
func (s *Service) DeleteBinding(id uint) error {
	existing, err := s.bindings.GetByID(id)
	if err != nil {
		return err
	}
	if existing == nil {
		return zovocardcontract.ErrBindingNotFound
	}
	return s.bindings.Delete(id)
}

// ListJobs 返回导入任务记录。
func (s *Service) ListJobs(filter zovocardcontract.JobFilter) ([]zovocarddomain.Job, int64, error) {
	return s.jobs.List(filter)
}

func (s *Service) validateBinding(binding *zovocarddomain.Binding) error {
	binding.Normalize()
	if err := binding.Validate(); err != nil {
		return errors.Join(zovocardcontract.ErrBindingInvalid, err)
	}
	return s.validateTarget(binding.ProductID, binding.SKUID)
}

// validateTarget 确认商品是自动交付、SKU 属于该商品且已启用，与卡密导入的规则一致。
func (s *Service) validateTarget(productID, skuID uint) error {
	if productID == 0 || skuID == 0 {
		return zovocardcontract.ErrTargetInvalid
	}
	product, err := s.products.GetByID(strconv.FormatUint(uint64(productID), 10))
	if err != nil {
		return err
	}
	if product == nil || strings.TrimSpace(product.FulfillmentType) != constants.FulfillmentTypeAuto {
		return zovocardcontract.ErrTargetInvalid
	}
	sku, err := s.skus.GetByID(skuID)
	if err != nil {
		return err
	}
	if sku == nil || sku.ProductID != productID || !sku.IsActive {
		return zovocardcontract.ErrTargetInvalid
	}
	supplied, err := s.supplySKUs.IsSupplySKU(skuID)
	if err != nil {
		return err
	}
	if supplied {
		return zovocardcontract.ErrTargetSupplied
	}
	return nil
}

func bindingFromInput(input BindingInput) zovocarddomain.Binding {
	return zovocarddomain.Binding{
		ProductID:         input.ProductID,
		SKUID:             input.SKUID,
		Plan:              input.Plan,
		PaymentCountry:    input.PaymentCountry,
		AutoReplenish:     input.AutoReplenish,
		LowStockThreshold: input.LowStockThreshold,
		TargetStock:       input.TargetStock,
		MaxPerRun:         input.MaxPerRun,
		DailyLimit:        input.DailyLimit,
	}
}

func toBindingView(binding zovocarddomain.Binding, available int64) BindingView {
	return BindingView{
		ID:                binding.ID,
		ProductID:         binding.ProductID,
		SKUID:             binding.SKUID,
		Plan:              binding.Plan,
		PaymentCountry:    binding.PaymentCountry,
		AutoReplenish:     binding.AutoReplenish,
		LowStockThreshold: binding.LowStockThreshold,
		TargetStock:       binding.TargetStock,
		MaxPerRun:         binding.MaxPerRun,
		DailyLimit:        binding.DailyLimit,
		AvailableStock:    available,
		CreatedAt:         binding.CreatedAt,
		UpdatedAt:         binding.UpdatedAt,
	}
}
