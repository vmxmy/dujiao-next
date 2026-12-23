package supplyhttp

import (
	"slices"
	"time"

	"github.com/dujiao-next/internal/modules/supply/application/settlement"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	ginutil "github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// SettlementService 是财务结算与供应商账务查询的端口。
type SettlementService interface {
	ListBalances(filter supplycontract.SupplierFilter) ([]settlement.SupplierBalance, int64, error)
	Balance(supplierID uint) (settlement.BalanceView, error)
	ListPayables(filter supplycontract.PayableFilter) ([]settlement.PayableView, int64, error)
	ListAdminPayments(filter supplycontract.LedgerFilter) ([]settlement.AdminPaymentView, int64, error)
	ListPayments(supplierID uint, page, pageSize int) ([]settlement.PaymentView, int64, error)
	Pay(input settlement.PayInput) (*supplydomain.Payment, error)
	Reverse(paymentID, adminID uint, reason string) (*supplydomain.Payment, error)
}

// SettlementHandler 处理后台供应商结算请求。
type SettlementHandler struct {
	service SettlementService
}

func NewSettlementHandler(service SettlementService) *SettlementHandler {
	if service == nil {
		panic("supply settlement handler: service is nil")
	}
	return &SettlementHandler{service: service}
}

func (h *SettlementHandler) ListBalances(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	rows, total, err := h.service.ListBalances(supplycontract.SupplierFilter{Keyword: c.Query("keyword"), Page: page, PageSize: pageSize})
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}

func (h *SettlementHandler) ListPayables(c *gin.Context) {
	supplierID, err := ginutil.ParseQueryUint(c.Query("supplier_id"), true)
	if err != nil {
		respondBadRequest(c)
		return
	}
	respondPayables(c, h.service, supplierID)
}

func (h *SettlementHandler) ListPayments(c *gin.Context) {
	supplierID, err := ginutil.ParseQueryUint(c.Query("supplier_id"), true)
	if err != nil {
		respondBadRequest(c)
		return
	}
	page, pageSize := ginutil.ParsePagination(c)
	rows, total, err := h.service.ListAdminPayments(supplycontract.LedgerFilter{SupplierID: supplierID, Page: page, PageSize: pageSize})
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}

type payRequest struct {
	SupplierID uint   `json:"supplier_id"`
	PayableIDs []uint `json:"payable_ids"`
	// 金额用字符串传，避免经过浮点数。
	GrossAmount  string    `json:"gross_amount"`
	OffsetAmount string    `json:"offset_amount"`
	PaidAmount   string    `json:"paid_amount"`
	Method       string    `json:"method"`
	Reference    string    `json:"reference"`
	PaidAt       time.Time `json:"paid_at"`
	Note         string    `json:"note"`
}

func (h *SettlementHandler) Pay(c *gin.Context) {
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	var request payRequest
	if !bindJSON(c, &request) {
		return
	}
	gross, grossErr := decimal.NewFromString(request.GrossAmount)
	offset, offsetErr := decimal.NewFromString(request.OffsetAmount)
	paid, paidErr := decimal.NewFromString(request.PaidAmount)
	if grossErr != nil || offsetErr != nil || paidErr != nil {
		respondBadRequest(c)
		return
	}
	payment, err := h.service.Pay(settlement.PayInput{
		SupplierID: request.SupplierID, PayableIDs: request.PayableIDs, GrossAmount: gross, OffsetAmount: offset, PaidAmount: paid,
		Method: request.Method, Reference: request.Reference, PaidAt: request.PaidAt, Note: request.Note, AdminID: adminID,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"id": payment.ID})
}

func (h *SettlementHandler) Reverse(c *gin.Context) {
	adminID, id, ok := adminAndID(c)
	if !ok {
		return
	}
	reason, ok := bindReason(c)
	if !ok {
		return
	}
	reversal, err := h.service.Reverse(id, adminID, reason)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"id": reversal.ID})
}

func respondPayables(c *gin.Context, service SettlementService, supplierID uint) {
	page, pageSize := ginutil.ParsePagination(c)
	status := c.Query("status")
	if status != "" && !slices.Contains(supplydomain.PayableStatuses(), status) {
		respondBadRequest(c)
		return
	}
	rows, total, err := service.ListPayables(supplycontract.PayableFilter{SupplierID: supplierID, Status: status, Page: page, PageSize: pageSize})
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}

func (h *SupplierHandler) GetBalance(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	balance, err := h.settlements.Balance(supplier.ID)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, balance)
}

func (h *SupplierHandler) ListPayables(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	respondPayables(c, h.settlements, supplier.ID)
}

func (h *SupplierHandler) ListPayments(c *gin.Context) {
	supplier, ok := h.supplier(c)
	if !ok {
		return
	}
	page, pageSize := ginutil.ParsePagination(c)
	rows, total, err := h.settlements.ListPayments(supplier.ID, page, pageSize)
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}
