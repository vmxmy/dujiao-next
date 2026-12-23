package supplyhttp

import (
	"slices"

	"github.com/dujiao-next/internal/i18n"
	supplyapp "github.com/dujiao-next/internal/modules/supply/application"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	ginutil "github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

// SupplierService 是供应商控制台端口；除 ResolveSupplier 外都要求传入服务端解析出的供应商 ID。
type SupplierService interface {
	ResolveSupplier(userID uint) (*supplydomain.Supplier, error)
	ListOpenSpecs() ([]supplyapp.OpenSpecView, error)
	ImportTemplate(specID uint, locale string) ([]byte, error)
	ListBatches(supplierID uint, page, pageSize int) ([]supplyapp.BatchView, int64, error)
	SubmitBatch(input supplyapp.SubmitInput) (*supplyapp.SubmitResult, error)
	ImportBatch(input supplyapp.ImportInput) (*supplyapp.SubmitResult, error)
	ListItems(supplierID uint, filter supplycontract.ItemFilter) ([]supplyapp.ItemView, int64, error)
	GetItem(supplierID, id uint) (*supplyapp.ItemDetail, error)
	UpdateItem(id uint, input supplyapp.UpdateItemInput) ([]supplyapp.RowError, error)
	WithdrawItem(supplierID, id uint) error
	RequestDelist(supplierID, id uint, reason string) error
	UploadProof(supplierID uint, content []byte) (uint, error)
	SupplierProof(supplierID, id uint) (*supplycontract.ProofContent, error)
}

// SupplierHandler 处理供应商控制台请求。
type SupplierHandler struct {
	service     SupplierService
	settlements SettlementService
}

func NewSupplierHandler(service SupplierService, settlements SettlementService) *SupplierHandler {
	if service == nil || settlements == nil {
		panic("supply supplier handler: required dependency is nil")
	}
	return &SupplierHandler{service: service, settlements: settlements}
}

// supplier 用登录用户换取供应商身份，是本控制台唯一的身份来源。
func (h *SupplierHandler) supplier(c *gin.Context) (*supplydomain.Supplier, bool) {
	userID, ok := ginutil.GetUserID(c)
	if !ok {
		return nil, false
	}
	supplier, err := h.service.ResolveSupplier(userID)
	if err != nil {
		respondError(c, err)
		return nil, false
	}
	return supplier, true
}

// supplierAndID 同时取供应商身份与路径里的记录 ID。
func (h *SupplierHandler) supplierAndID(c *gin.Context) (uint, uint, bool) {
	supplier, ok := h.supplier(c)
	if !ok {
		return 0, 0, false
	}
	id, ok := pathID(c)
	return supplier.ID, id, ok
}

func (h *SupplierHandler) GetProfile(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	response.Success(c, gin.H{"id": supplier.ID, "name": supplier.Name})
}

func (h *SupplierHandler) ListSpecs(c *gin.Context) {
	if _, ok := h.supplier(c); !ok {
		return
	}
	specs, err := h.service.ListOpenSpecs()
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, specs)
}

func (h *SupplierHandler) ImportTemplate(c *gin.Context) {
	_, id, ok := h.supplierAndID(c)
	if !ok {
		return
	}
	content, err := h.service.ImportTemplate(id, i18n.ResolveLocale(c))
	respondTemplate(c, content, err)
}

func (h *SupplierHandler) ListBatches(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	page, pageSize := ginutil.ParsePagination(c)
	batches, total, err := h.service.ListBatches(supplier.ID, page, pageSize)
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, batches, response.BuildPagination(page, pageSize, total))
}

func (h *SupplierHandler) SubmitBatch(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	input, ok := bindSubmit(c, supplier.ID, 0)
	if !ok {
		return
	}
	result, err := h.service.SubmitBatch(input)
	respondSubmit(c, result, err)
}

func (h *SupplierHandler) ImportBatch(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	input, ok := bindImport(c, supplier.ID, 0)
	if !ok {
		return
	}
	result, err := h.service.ImportBatch(input)
	respondSubmit(c, result, err)
}

func (h *SupplierHandler) ListItems(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	filter, ok := itemFilter(c)
	if !ok {
		return
	}
	items, total, err := h.service.ListItems(supplier.ID, filter)
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, items, response.BuildPagination(filter.Page, filter.PageSize, total))
}

func (h *SupplierHandler) GetItem(c *gin.Context) {
	supplierID, id, ok := h.supplierAndID(c)
	if !ok {
		return
	}
	item, err := h.service.GetItem(supplierID, id)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, item)
}

func (h *SupplierHandler) UpdateItem(c *gin.Context) {
	supplierID, id, ok := h.supplierAndID(c)
	if !ok {
		return
	}
	var input supplyapp.UpdateItemInput
	if !bindJSON(c, &input) {
		return
	}
	input.SupplierID = supplierID
	rowErrors, err := h.service.UpdateItem(id, input)
	respondUpdate(c, rowErrors, err)
}

func (h *SupplierHandler) WithdrawItem(c *gin.Context) {
	supplierID, id, ok := h.supplierAndID(c)
	if !ok {
		return
	}
	respondDone(c, h.service.WithdrawItem(supplierID, id))
}

func (h *SupplierHandler) RequestDelist(c *gin.Context) {
	supplierID, id, ok := h.supplierAndID(c)
	if !ok {
		return
	}
	reason, ok := bindReason(c)
	if !ok {
		return
	}
	respondDone(c, h.service.RequestDelist(supplierID, id, reason))
}

func (h *SupplierHandler) UploadProof(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	uploadProof(c, func(content []byte) (uint, error) {
		return h.service.UploadProof(supplier.ID, content)
	})
}

func (h *SupplierHandler) GetProof(c *gin.Context) {
	supplierID, id, ok := h.supplierAndID(c)
	if !ok {
		return
	}
	proof, err := h.service.SupplierProof(supplierID, id)
	respondProof(c, proof, err)
}

// itemFilter 解析列表筛选；供应商端的 SupplierID 由 service 覆盖，前端传什么都无效。
func itemFilter(c *gin.Context) (supplycontract.ItemFilter, bool) {
	page, pageSize := ginutil.ParsePagination(c)
	supplierID, supplierErr := ginutil.ParseQueryUint(c.Query("supplier_id"), false)
	batchID, batchErr := ginutil.ParseQueryUint(c.Query("batch_id"), false)
	delistRequested, flagErr := ginutil.ParseQueryBool(c, "delist_requested")
	saleStatus := c.Query("sale_status")
	saleStatusValid := saleStatus == "" || slices.Contains(supplydomain.SaleStatuses(), saleStatus)
	if supplierErr != nil || batchErr != nil || flagErr != nil || !saleStatusValid {
		respondBadRequest(c)
		return supplycontract.ItemFilter{}, false
	}
	return supplycontract.ItemFilter{
		SupplierID: supplierID, BatchID: batchID, Status: c.Query("status"), SaleStatus: saleStatus,
		DelistRequested: delistRequested, Page: page, PageSize: pageSize,
	}, true
}
