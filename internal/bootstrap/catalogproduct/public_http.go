package catalogproductbootstrap

import (
	"slices"

	productapplication "github.com/dujiao-next/internal/modules/catalog/product/application"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	producthttp "github.com/dujiao-next/internal/modules/catalog/product/transport/http"
	promotionapp "github.com/dujiao-next/internal/modules/promotion/application"
	promotioncontract "github.com/dujiao-next/internal/modules/promotion/contract"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
)

// PublicHTTPDependencies 是公开 Product HTTP 入口的显式装配依赖。
type PublicHTTPDependencies struct {
	Products     *productapplication.Service
	External     *productapplication.Service
	Accounts     AccountSKUReader
	Hidden       productapplication.HiddenProductRepository
	Pricer       producthttp.ResellerDisplayPricer
	Promotions   promotioncontract.Repository
	MemberLevels producthttp.MemberLevelPricing
	Mappings     producthttp.LocalProductMappingReader
	SKUMappings  producthttp.SKUMappingLookup
	RelatedPosts producthttp.RelatedPostReader
}

// publicProductAdapter 将 Product 查询服务和租户隐藏策略组合成公开查询端口。
// 分销子站使用不含成品号的目录；主站额外标出成品号 SKU，供页面显示质保说明。
type publicProductAdapter struct {
	products *productapplication.Service
	external *productapplication.Service
	accounts AccountSKUReader
	hidden   productapplication.HiddenProductRepository
}

func (adapter publicProductAdapter) service(tenant reseller.TenantContext) *productapplication.Service {
	if tenant.IsReseller() {
		return adapter.external
	}
	return adapter.products
}

func (adapter publicProductAdapter) ListPublicForTenant(
	tenant reseller.TenantContext,
	categoryID, search string,
	page, pageSize int,
) ([]productdomain.Product, int64, error) {
	products, total, err := adapter.service(tenant).ListPublicForTenant(tenant, adapter.hidden, categoryID, search, page, pageSize)
	if err != nil || tenant.IsReseller() {
		return products, total, err
	}
	products, err = adapter.markAccounts(products)
	return products, total, err
}

func (adapter publicProductAdapter) GetPublicBySlugForTenant(
	tenant reseller.TenantContext,
	slug string,
) (*productdomain.Product, error) {
	product, err := adapter.service(tenant).GetPublicBySlugForTenant(tenant, adapter.hidden, slug)
	if err != nil || tenant.IsReseller() {
		return product, err
	}
	marked, err := adapter.markAccounts([]productdomain.Product{*product})
	if err != nil {
		return nil, err
	}
	return &marked[0], nil
}

func (adapter publicProductAdapter) markAccounts(products []productdomain.Product) ([]productdomain.Product, error) {
	accountSKUs, err := adapter.accounts.ListAccountSKUIDs()
	if err != nil {
		return nil, err
	}
	marked := slices.Clone(products)
	for i := range marked {
		marked[i].SKUs = slices.Clone(marked[i].SKUs)
		for j := range marked[i].SKUs {
			marked[i].SKUs[j].IsAccount = slices.Contains(accountSKUs, marked[i].SKUs[j].ID)
		}
	}
	return marked, nil
}

func (adapter publicProductAdapter) ApplyAutoStockCounts(tenant reseller.TenantContext, products []productdomain.Product) error {
	return adapter.service(tenant).ApplyAutoStockCounts(products)
}

// NewPublicHTTP 装配公开 Product HTTP Handler。
func NewPublicHTTP(dependencies PublicHTTPDependencies) *producthttp.PublicHandler {
	var promotions producthttp.ProductPromotionDecorator
	if dependencies.Promotions != nil {
		promotions = promotionapp.NewService(dependencies.Promotions)
	}
	return producthttp.NewPublicHandler(
		publicProductAdapter{
			products: dependencies.Products, external: dependencies.External,
			accounts: dependencies.Accounts, hidden: dependencies.Hidden,
		},
		dependencies.Pricer,
		promotions,
		dependencies.MemberLevels,
		dependencies.Mappings,
		dependencies.SKUMappings,
		dependencies.RelatedPosts,
	)
}
