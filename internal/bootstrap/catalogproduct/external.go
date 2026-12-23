package catalogproductbootstrap

import (
	"slices"
	"strconv"

	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	productapplication "github.com/dujiao-next/internal/modules/catalog/product/application"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
)

// AccountSKUReader 列出按成品号销售的 SKU。
type AccountSKUReader interface {
	ListAccountSKUIDs() ([]uint, error)
}

// PlainStockCounter 统计不含成品号的卡密库存。
type PlainStockCounter interface {
	CountPlainStockByProductIDs(productIDs []uint) ([]cardsecretcontract.SKUStockCount, error)
}

// CategoryProductCounter 统计分类下已上架的商品数。
type CategoryProductCounter interface {
	CountActiveProducts(categoryID string) (int64, error)
}

// ExternalCatalog 是主站以外的销售渠道（分销子站、下游对接、渠道 API）看到的商品目录。
// 成品号只在主站销售，因此这里去掉成品号 SKU 及其库存；没有其他可售 SKU 的商品视为不存在。
type ExternalCatalog struct {
	productcontract.Repository
	accounts   AccountSKUReader
	stock      PlainStockCounter
	categories CategoryProductCounter
}

func NewExternalCatalog(products productcontract.Repository, accounts AccountSKUReader, stock PlainStockCounter, categories CategoryProductCounter) *ExternalCatalog {
	return &ExternalCatalog{Repository: products, accounts: accounts, stock: stock, categories: categories}
}

func (c *ExternalCatalog) List(filter productcontract.ListFilter) ([]productdomain.Product, int64, error) {
	excluded, err := c.accounts.ListAccountSKUIDs()
	if err != nil {
		return nil, 0, err
	}
	filter.ExcludeSKUIDs = excluded
	return c.Repository.List(filter)
}

func (c *ExternalCatalog) GetBySlug(slug string, onlyActive bool) (*productdomain.Product, error) {
	return c.withoutAccounts(c.Repository.GetBySlug(slug, onlyActive))
}

func (c *ExternalCatalog) GetByID(id string) (*productdomain.Product, error) {
	return c.withoutAccounts(c.Repository.GetByID(id))
}

func (c *ExternalCatalog) GetAdminByID(id string) (*productdomain.Product, error) {
	return c.withoutAccounts(c.Repository.GetAdminByID(id))
}

func (c *ExternalCatalog) withoutAccounts(product *productdomain.Product, err error) (*productdomain.Product, error) {
	if err != nil || product == nil {
		return nil, err
	}
	excluded, err := c.accounts.ListAccountSKUIDs()
	if err != nil {
		return nil, err
	}
	kept := make([]productdomain.ProductSKU, 0, len(product.SKUs))
	hasActive := false
	for _, sku := range product.SKUs {
		if !slices.Contains(excluded, sku.ID) {
			kept = append(kept, sku)
			hasActive = hasActive || sku.IsActive
		}
	}
	if len(kept) == len(product.SKUs) {
		return product, nil
	}
	if !hasActive {
		return nil, nil
	}
	visible := *product
	visible.SKUs = kept
	return &visible, nil
}

// CountStockByProductIDs 让库存统计与目录一致，不计入成品号。
func (c *ExternalCatalog) CountStockByProductIDs(productIDs []uint) ([]cardsecretcontract.SKUStockCount, error) {
	return c.stock.CountPlainStockByProductIDs(productIDs)
}

// CountActiveProducts 只统计该渠道看得到的商品。
func (c *ExternalCatalog) CountActiveProducts(categoryID string) (int64, error) {
	total, err := c.categories.CountActiveProducts(categoryID)
	if err != nil || total == 0 {
		return total, err
	}
	excluded, err := c.accounts.ListAccountSKUIDs()
	if err != nil || len(excluded) == 0 {
		return total, err
	}
	id, err := strconv.ParseUint(categoryID, 10, 64)
	if err != nil {
		return 0, err
	}
	_, visible, err := c.Repository.List(productcontract.ListFilter{
		Page: 1, PageSize: 1, CategoryIDs: []uint{uint(id)}, OnlyActive: true, ExcludeSKUIDs: excluded,
	})
	return visible, err
}

// ReadService 返回基于该目录的商品查询服务。
func (c *ExternalCatalog) ReadService(categories productapplication.CategoryRepository) *productapplication.Service {
	return productapplication.NewService(productapplication.Options{Products: c, Categories: categories, Stock: c})
}
