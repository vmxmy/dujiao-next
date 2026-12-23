package supplyhttp

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/dujiao-next/internal/modules/supply/application/aftersale"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	ginutil "github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

// AfterSaleService 是客服处理成品号售后的端口。
type AfterSaleService interface {
	List(query aftersale.Query) ([]aftersale.View, int64, error)
	Get(id uint) (*aftersale.Detail, error)
	Screenshot(afterSaleID, id uint) (*supplycontract.ProofContent, error)
	Register(input aftersale.RegisterInput) (uint, error)
	Replace(id, adminID uint, note string) error
	Refund(input aftersale.RefundInput) error
	Reject(id, adminID uint, note string) error
	ListHolds(page, pageSize int) ([]aftersale.HoldView, int64, error)
	RefundHeld(orderID, adminID uint, reason string) error
}

// AfterSaleHandler 处理后台成品号售后请求。
type AfterSaleHandler struct {
	service AfterSaleService
}

func NewAfterSaleHandler(service AfterSaleService) *AfterSaleHandler {
	if service == nil {
		panic("supply after-sale handler: service is nil")
	}
	return &AfterSaleHandler{service: service}
}

func (h *AfterSaleHandler) List(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	status := c.Query("status")
	if status != "" && !slices.Contains(supplydomain.AfterSaleStatuses(), status) {
		respondBadRequest(c)
		return
	}
	rows, total, err := h.service.List(aftersale.Query{Status: status, OrderNo: c.Query("order_no"), Page: page, PageSize: pageSize})
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}

func (h *AfterSaleHandler) Get(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	detail, err := h.service.Get(id)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, detail)
}

// Register 接收 multipart 表单：delivery_id、first_contact_at（RFC3339）、reason 与一张以上截图。
func (h *AfterSaleHandler) Register(c *gin.Context) {
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	screenshots, ok := readScreenshots(c)
	if !ok {
		return
	}
	deliveryID, err := ginutil.ParseQueryUint(c.PostForm("delivery_id"), true)
	if err != nil {
		respondBadRequest(c)
		return
	}
	contactAt, err := time.Parse(time.RFC3339, c.PostForm("first_contact_at"))
	if err != nil {
		respondError(c, supplycontract.ErrContactTimeInvalid)
		return
	}
	id, err := h.service.Register(aftersale.RegisterInput{
		DeliveryID: deliveryID, FirstContactAt: contactAt, Reason: c.PostForm("reason"), Screenshots: screenshots, AdminID: adminID,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (h *AfterSaleHandler) GetScreenshot(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	screenshotID, err := ginutil.ParseParamUint(c, "screenshot_id")
	if err != nil {
		respondBadRequest(c)
		return
	}
	content, err := h.service.Screenshot(id, screenshotID)
	respondProof(c, content, err)
}

func (h *AfterSaleHandler) Replace(c *gin.Context) {
	h.resolve(c, func(id, adminID uint, request resolveRequest) error {
		return h.service.Replace(id, adminID, request.Reason)
	})
}

func (h *AfterSaleHandler) Refund(c *gin.Context) {
	h.resolve(c, func(id, adminID uint, request resolveRequest) error {
		return h.service.Refund(aftersale.RefundInput{
			ID: id, AdminID: adminID, Kind: request.Kind, Reason: request.Reason, NoReplaceReason: request.NoReplaceReason,
		})
	})
}

// ListHolds 列出已付款但交付被扣住的订单。
func (h *AfterSaleHandler) ListHolds(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	rows, total, err := h.service.ListHolds(page, pageSize)
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}

// RefundHeld 全额退回一个待处理的交付，路径里是（子）订单 ID。
func (h *AfterSaleHandler) RefundHeld(c *gin.Context) {
	h.resolve(c, func(id, adminID uint, request resolveRequest) error {
		return h.service.RefundHeld(id, adminID, request.Reason)
	})
}

func (h *AfterSaleHandler) Reject(c *gin.Context) {
	h.resolve(c, func(id, adminID uint, request resolveRequest) error {
		return h.service.Reject(id, adminID, request.Reason)
	})
}

type resolveRequest struct {
	Kind            string `json:"kind"`
	Reason          string `json:"reason"`
	NoReplaceReason string `json:"no_replace_reason"`
}

func (h *AfterSaleHandler) resolve(c *gin.Context, apply func(id, adminID uint, request resolveRequest) error) {
	adminID, id, ok := adminAndID(c)
	if !ok {
		return
	}
	var request resolveRequest
	if !bindJSON(c, &request) {
		return
	}
	respondDone(c, apply(id, adminID, request))
}

func readScreenshots(c *gin.Context) ([][]byte, bool) {
	limit := int64(supplydomain.MaxScreenshots*supplydomain.MaxProofBytes + multipartOverhead)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	form, err := c.MultipartForm()
	if err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			respondError(c, supplycontract.ErrProofTooLarge)
		} else {
			respondBadRequest(c)
		}
		return nil, false
	}
	files := form.File["file"]
	if len(files) > supplydomain.MaxScreenshots {
		respondError(c, supplycontract.ErrScreenshotTooMany)
		return nil, false
	}
	contents := make([][]byte, 0, len(files))
	for _, file := range files {
		content, err := readAll(file)
		if err != nil {
			respondError(c, err)
			return nil, false
		}
		contents = append(contents, content)
	}
	return contents, true
}
