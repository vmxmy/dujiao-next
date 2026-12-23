package supplyhttp

import (
	"github.com/dujiao-next/internal/i18n"
	"github.com/dujiao-next/internal/logger"
	supplyapp "github.com/dujiao-next/internal/modules/supply/application"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	ginutil "github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

// AdminService 是后台供货管理端口。
type AdminService interface {
	ListAccountTypes() ([]supplydomain.AccountType, error)
	SelfSupplier() (*supplydomain.Supplier, error)
	ListSuppliers(filter supplycontract.SupplierFilter) ([]supplyapp.SupplierView, int64, error)
	CreateSupplier(input supplyapp.CreateSupplierInput) (*supplydomain.Supplier, error)
	UpdateSupplier(id uint, input supplyapp.UpdateSupplierInput) error
	DisableSupplier(id, adminID uint, reason string) (supplycontract.DelistResult, error)
	EnableSupplier(id uint) error
	ListSpecs() ([]supplyapp.SpecView, error)
	CreateSpec(input supplyapp.SpecInput) (*supplydomain.Spec, error)
	UpdateSpec(id uint, input supplyapp.UpdateSpecInput) error
	ImportTemplate(specID uint, locale string) ([]byte, error)
	ListAdminBatches(filter supplycontract.BatchFilter) ([]supplyapp.AdminBatchView, int64, error)
	SubmitBatch(input supplyapp.SubmitInput) (*supplyapp.SubmitResult, error)
	ImportBatch(input supplyapp.ImportInput) (*supplyapp.SubmitResult, error)
	DelistBatch(batchID, adminID uint, reason string) (supplycontract.DelistResult, error)
	ListAdminItems(filter supplycontract.ItemFilter) ([]supplyapp.AdminItemView, int64, error)
	GetAdminItem(id uint) (*supplyapp.AdminItemDetail, error)
	UpdateItem(id uint, input supplyapp.UpdateItemInput) ([]supplyapp.RowError, error)
	WithdrawItem(supplierID, id uint) error
	ApproveItem(id, adminID uint, input supplyapp.ApproveInput) error
	RejectItem(id, adminID uint, revision int, reason string) error
	DelistItem(id, adminID uint, reason string) (supplycontract.DelistResult, error)
	PublishItem(id uint) error
	MarkItemViolation(id uint, input supplyapp.ViolationInput) (supplyapp.ViolationResult, error)
	MarkBatchViolation(id uint, input supplyapp.ViolationInput) (supplyapp.ViolationResult, error)
	RevokeViolation(id, adminID uint, reason string) error
	DismissDelistRequest(id uint, reason string) error
	RevealCredentials(input supplyapp.RevealInput) (map[string]string, error)
	UploadProof(supplierID uint, content []byte) (uint, error)
	AdminProof(id uint) (*supplycontract.ProofContent, error)
	ListAccessLogs(filter supplycontract.AccessLogFilter) ([]supplydomain.CredentialAccessLog, int64, error)
}

// AdminHandler 处理后台供货管理请求。
type AdminHandler struct {
	service AdminService
}

func NewAdminHandler(service AdminService) *AdminHandler {
	if service == nil {
		panic("supply admin handler: service is nil")
	}
	return &AdminHandler{service: service}
}

type rejectRequest struct {
	Revision int    `json:"revision"`
	Reason   string `json:"reason"`
}

// adminAndID 同时取当前管理员与路径里的记录 ID。
func adminAndID(c *gin.Context) (uint, uint, bool) {
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return 0, 0, false
	}
	id, ok := pathID(c)
	return adminID, id, ok
}

func (h *AdminHandler) ListAccountTypes(c *gin.Context) {
	accountTypes, err := h.service.ListAccountTypes()
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, accountTypes)
}

func (h *AdminHandler) ListSuppliers(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	suppliers, total, err := h.service.ListSuppliers(supplycontract.SupplierFilter{
		Status: c.Query("status"), Keyword: c.Query("keyword"), Page: page, PageSize: pageSize,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, suppliers, response.BuildPagination(page, pageSize, total))
}

func (h *AdminHandler) CreateSupplier(c *gin.Context) {
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	var input supplyapp.CreateSupplierInput
	if !bindJSON(c, &input) {
		return
	}
	input.AdminID = adminID
	supplier, err := h.service.CreateSupplier(input)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, supplier)
}

func (h *AdminHandler) UpdateSupplier(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var input supplyapp.UpdateSupplierInput
	if !bindJSON(c, &input) {
		return
	}
	respondDone(c, h.service.UpdateSupplier(id, input))
}

func (h *AdminHandler) DisableSupplier(c *gin.Context) {
	h.delistMany(c, h.service.DisableSupplier)
}

func (h *AdminHandler) EnableSupplier(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	respondDone(c, h.service.EnableSupplier(id))
}

func (h *AdminHandler) ListSpecs(c *gin.Context) {
	specs, err := h.service.ListSpecs()
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, specs)
}

func (h *AdminHandler) CreateSpec(c *gin.Context) {
	var input supplyapp.SpecInput
	if !bindJSON(c, &input) {
		return
	}
	spec, err := h.service.CreateSpec(input)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, spec)
}

func (h *AdminHandler) UpdateSpec(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var input supplyapp.UpdateSpecInput
	if !bindJSON(c, &input) {
		return
	}
	respondDone(c, h.service.UpdateSpec(id, input))
}

func (h *AdminHandler) ImportTemplate(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	content, err := h.service.ImportTemplate(id, i18n.ResolveLocale(c))
	respondTemplate(c, content, err)
}

func (h *AdminHandler) ListBatches(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	supplierID, err := ginutil.ParseQueryUint(c.Query("supplier_id"), false)
	if err != nil {
		respondBadRequest(c)
		return
	}
	batches, total, err := h.service.ListAdminBatches(supplycontract.BatchFilter{SupplierID: supplierID, Page: page, PageSize: pageSize})
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, batches, response.BuildPagination(page, pageSize, total))
}

func (h *AdminHandler) DelistBatch(c *gin.Context) {
	h.delistMany(c, h.service.DelistBatch)
}

func (h *AdminHandler) delistMany(c *gin.Context, delist func(id, adminID uint, reason string) (supplycontract.DelistResult, error)) {
	adminID, id, ok := adminAndID(c)
	if !ok {
		return
	}
	reason, ok := bindReason(c)
	if !ok {
		return
	}
	result, err := delist(id, adminID, reason)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, result)
}

func (h *AdminHandler) ListItems(c *gin.Context) {
	filter, ok := itemFilter(c)
	if !ok {
		return
	}
	items, total, err := h.service.ListAdminItems(filter)
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, items, response.BuildPagination(filter.Page, filter.PageSize, total))
}

func (h *AdminHandler) GetItem(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	item, err := h.service.GetAdminItem(id)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, item)
}

func (h *AdminHandler) ApproveItem(c *gin.Context) {
	adminID, id, ok := adminAndID(c)
	if !ok {
		return
	}
	var input supplyapp.ApproveInput
	if !bindJSON(c, &input) {
		return
	}
	respondDone(c, h.service.ApproveItem(id, adminID, input))
}

func (h *AdminHandler) RejectItem(c *gin.Context) {
	adminID, id, ok := adminAndID(c)
	if !ok {
		return
	}
	var request rejectRequest
	if !bindJSON(c, &request) {
		return
	}
	respondDone(c, h.service.RejectItem(id, adminID, request.Revision, request.Reason))
}

func (h *AdminHandler) DelistItem(c *gin.Context) {
	h.delistMany(c, h.service.DelistItem)
}

func (h *AdminHandler) MarkItemViolation(c *gin.Context) {
	h.markViolation(c, h.service.MarkItemViolation)
}

func (h *AdminHandler) MarkBatchViolation(c *gin.Context) {
	h.markViolation(c, h.service.MarkBatchViolation)
}

// RevokeViolation 只限超级管理员：即使角色被授予了这条策略也拒绝。
func (h *AdminHandler) RevokeViolation(c *gin.Context) {
	adminID, id, ok := adminAndID(c)
	if !ok {
		return
	}
	if !ginutil.IsSuperAdmin(c) {
		ginutil.RespondError(c, response.CodeForbidden, "error.supply_revoke_super_only", nil)
		return
	}
	reason, ok := bindReason(c)
	if !ok {
		return
	}
	respondDone(c, h.service.RevokeViolation(id, adminID, reason))
}

func (h *AdminHandler) markViolation(c *gin.Context, mark func(id uint, input supplyapp.ViolationInput) (supplyapp.ViolationResult, error)) {
	adminID, id, ok := adminAndID(c)
	if !ok {
		return
	}
	var input supplyapp.ViolationInput
	if !bindJSON(c, &input) {
		return
	}
	input.AdminID = adminID
	result, err := mark(id, input)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, result)
}

type publishFailure struct {
	ID      uint   `json:"id"`
	Message string `json:"message"`
}

// PublishItems 批量上架已通过、还没有上架的成品号；每个号单独处理，失败的逐个给出原因。
func (h *AdminHandler) PublishItems(c *gin.Context) {
	var request struct {
		IDs []uint `json:"ids"`
	}
	if !bindJSON(c, &request) {
		return
	}
	if len(request.IDs) == 0 || len(request.IDs) > supplydomain.MaxBatchItems {
		respondBadRequest(c)
		return
	}
	published := 0
	failures := make([]publishFailure, 0)
	for _, id := range request.IDs {
		err := h.service.PublishItem(id)
		if err == nil {
			published++
			continue
		}
		code, key := resolveError(err)
		if code == response.CodeInternal {
			logger.Errorw("supply_publish_item_failed", "item_id", id, "error", err)
		}
		failures = append(failures, publishFailure{ID: id, Message: i18n.T(i18n.ResolveLocale(c), key)})
	}
	response.Success(c, gin.H{"published": published, "failures": failures})
}

func (h *AdminHandler) DismissDelistRequest(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	reason, ok := bindReason(c)
	if !ok {
		return
	}
	respondDone(c, h.service.DismissDelistRequest(id, reason))
}

// RevealCredentials 返回凭据原文。超级管理员绕过 RBAC，但同样要填原因并留记录。
func (h *AdminHandler) RevealCredentials(c *gin.Context) {
	adminID, id, ok := adminAndID(c)
	if !ok {
		return
	}
	reason, ok := bindReason(c)
	if !ok {
		return
	}
	noStore(c)
	values, err := h.service.RevealCredentials(supplyapp.RevealInput{
		ItemID: id, AdminID: adminID, AdminUsername: c.GetString("username"), Reason: reason,
		ClientIP: c.ClientIP(), RequestID: c.GetString("request_id"),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"values": values})
}

func (h *AdminHandler) GetProof(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	proof, err := h.service.AdminProof(id)
	respondProof(c, proof, err)
}

func (h *AdminHandler) ListAccessLogs(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	itemID, err := ginutil.ParseQueryUint(c.Query("item_id"), false)
	if err != nil {
		respondBadRequest(c)
		return
	}
	logs, total, err := h.service.ListAccessLogs(supplycontract.AccessLogFilter{ItemID: itemID, Page: page, PageSize: pageSize})
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, logs, response.BuildPagination(page, pageSize, total))
}
