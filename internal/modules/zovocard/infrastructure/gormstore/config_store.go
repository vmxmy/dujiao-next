package gormstore

import (
	"errors"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"

	"gorm.io/gorm"
)

// ConfigStore 持久化卡台接入配置。
type ConfigStore struct {
	db *gorm.DB
}

var _ zovocardcontract.ConfigRepository = (*ConfigStore)(nil)

func NewConfigStore(db *gorm.DB) *ConfigStore {
	return &ConfigStore{db: db}
}

// Get 返回唯一的一行配置；没有时返回 nil, nil。
func (r *ConfigStore) Get() (*zovocarddomain.Config, error) {
	var config zovocarddomain.Config
	if err := r.db.Order("id ASC").First(&config).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &config, nil
}

// Save 新建或覆盖配置。
func (r *ConfigStore) Save(config *zovocarddomain.Config) error {
	return r.db.Save(config).Error
}

// BindingStore 持久化 SKU 绑定。
type BindingStore struct {
	db *gorm.DB
}

var _ zovocardcontract.BindingRepository = (*BindingStore)(nil)

func NewBindingStore(db *gorm.DB) *BindingStore {
	return &BindingStore{db: db}
}

func (r *BindingStore) GetByID(id uint) (*zovocarddomain.Binding, error) {
	var binding zovocarddomain.Binding
	if err := r.db.First(&binding, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &binding, nil
}

func (r *BindingStore) GetBySKU(productID, skuID uint) (*zovocarddomain.Binding, error) {
	var binding zovocarddomain.Binding
	err := r.db.Where("product_id = ? AND sku_id = ?", productID, skuID).First(&binding).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &binding, nil
}

func (r *BindingStore) List(page, pageSize int) ([]zovocarddomain.Binding, int64, error) {
	query := r.db.Model(&zovocarddomain.Binding{})
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var bindings []zovocarddomain.Binding
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&bindings).Error; err != nil {
		return nil, 0, err
	}
	return bindings, total, nil
}

func (r *BindingStore) ListAutoReplenish() ([]zovocarddomain.Binding, error) {
	var bindings []zovocarddomain.Binding
	if err := r.db.Where("auto_replenish = ?", true).Order("id ASC").Find(&bindings).Error; err != nil {
		return nil, err
	}
	return bindings, nil
}

func (r *BindingStore) Create(binding *zovocarddomain.Binding) error {
	return r.db.Create(binding).Error
}

func (r *BindingStore) Update(binding *zovocarddomain.Binding) error {
	return r.db.Save(binding).Error
}

func (r *BindingStore) Delete(id uint) error {
	return r.db.Delete(&zovocarddomain.Binding{}, id).Error
}
