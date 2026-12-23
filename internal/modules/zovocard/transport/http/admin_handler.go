package zovocardhttp

import (
	"context"
	"errors"

	"github.com/dujiao-next/internal/i18n"
	zovocardapp "github.com/dujiao-next/internal/modules/zovocard/application"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
	ginutil "github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

// AdminService 是后台卡台导入端口。
type AdminService interface {
	GetConfig() (*zovocardapp.ConfigView, error)
	SaveConfig(input zovocardapp.SaveConfigInput) (*zovocardapp.ConfigView, error)
	TestConnection(ctx context.Context) (*zovocardapp.ConnectionCheck, error)
	ListPlans(ctx context.Context) (*zovocardcontract.PlanCatalog, error)
	ListBindings(page, pageSize int) ([]zovocardapp.BindingView, int64, error)
	CreateBinding(input zovocardapp.BindingInput) (*zovocarddomain.Binding, error)
	UpdateBinding(id uint, input zovocardapp.BindingInput) (*zovocarddomain.Binding, error)
	DeleteBinding(id uint) error
	SyncExisting(ctx context.Context, input zovocardapp.SyncInput) (*zovocarddomain.Job, error)
	IssueNew(ctx context.Context, input zovocardapp.IssueInput) (*zovocarddomain.Job, error)
	DisableStock(ctx context.Context, input zovocardapp.DisableInput) (*zovocardapp.DisableResult, error)
	ListJobs(filter zovocardcontract.JobFilter) ([]zovocarddomain.Job, int64, error)
	RetryJob(ctx context.Context, jobID uint) (*zovocarddomain.Job, error)
	GetReconcile() (*zovocardapp.ReconcileView, error)
	ReconcileNow(ctx context.Context) (*zovocardapp.ReconcileView, error)
}

// AdminHandler 处理后台卡台导入请求。
type AdminHandler struct {
	service AdminService
}

func NewAdminHandler(service AdminService) *AdminHandler {
	if service == nil {
		panic("zovocard admin handler: service is nil")
	}
	return &AdminHandler{service: service}
}

type issueRequest struct {
	Count int `json:"count" binding:"required,min=1,max=200"`
}

type disableRequest struct {
	Count int `json:"count" binding:"required,min=1,max=100"`
}

type syncRequest struct {
	Limit int `json:"limit" binding:"required,min=1,max=1000"`
}

func (h *AdminHandler) GetConfig(c *gin.Context) {
	config, err := h.service.GetConfig()
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, config)
}

func (h *AdminHandler) SaveConfig(c *gin.Context) {
	var input zovocardapp.SaveConfigInput
	if err := c.ShouldBindJSON(&input); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	config, err := h.service.SaveConfig(input)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, config)
}

func (h *AdminHandler) TestConnection(c *gin.Context) {
	check, err := h.service.TestConnection(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, check)
}

func (h *AdminHandler) ListPlans(c *gin.Context) {
	catalog, err := h.service.ListPlans(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, catalog)
}

func (h *AdminHandler) ListBindings(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	bindings, total, err := h.service.ListBindings(page, pageSize)
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, bindings, response.BuildPagination(page, pageSize, total))
}

func (h *AdminHandler) CreateBinding(c *gin.Context) {
	var input zovocardapp.BindingInput
	if err := c.ShouldBindJSON(&input); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	binding, err := h.service.CreateBinding(input)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, binding)
}

func (h *AdminHandler) UpdateBinding(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var input zovocardapp.BindingInput
	if err := c.ShouldBindJSON(&input); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	binding, err := h.service.UpdateBinding(id, input)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, binding)
}

func (h *AdminHandler) DeleteBinding(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.service.DeleteBinding(id); err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *AdminHandler) SyncExisting(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req syncRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	adminID, _ := ginutil.GetAdminID(c)
	job, err := h.service.SyncExisting(c.Request.Context(), zovocardapp.SyncInput{BindingID: id, Limit: req.Limit, AdminID: adminID})
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, job)
}

func (h *AdminHandler) IssueNew(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req issueRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	adminID, _ := ginutil.GetAdminID(c)
	job, err := h.service.IssueNew(c.Request.Context(), zovocardapp.IssueInput{BindingID: id, Count: req.Count, AdminID: adminID})
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, job)
}

func (h *AdminHandler) DisableStock(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req disableRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	adminID, _ := ginutil.GetAdminID(c)
	result, err := h.service.DisableStock(c.Request.Context(), zovocardapp.DisableInput{BindingID: id, Count: req.Count, AdminID: adminID})
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, result)
}

func (h *AdminHandler) ListJobs(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	bindingID, err := ginutil.ParseQueryUint(c.Query("binding_id"), false)
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	jobs, total, err := h.service.ListJobs(zovocardcontract.JobFilter{BindingID: bindingID, Page: page, PageSize: pageSize})
	if err != nil {
		respondError(c, err)
		return
	}
	response.SuccessWithPage(c, jobs, response.BuildPagination(page, pageSize, total))
}

func (h *AdminHandler) RetryJob(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	job, err := h.service.RetryJob(c.Request.Context(), id)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, job)
}

func (h *AdminHandler) GetReconcile(c *gin.Context) {
	view, err := h.service.GetReconcile()
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, view)
}

func (h *AdminHandler) RunReconcile(c *gin.Context) {
	view, err := h.service.ReconcileNow(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, view)
}

func parseID(c *gin.Context) (uint, bool) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return 0, false
	}
	return id, true
}

type errorMapping struct {
	target error
	code   int
	key    string
}

var errorMappings = []errorMapping{
	{zovocardcontract.ErrNotConfigured, response.CodeBadRequest, "error.zovocard_not_configured"},
	{zovocardcontract.ErrConfigInvalid, response.CodeBadRequest, "error.zovocard_config_invalid"},
	{zovocardcontract.ErrBindingNotFound, response.CodeNotFound, "error.zovocard_binding_not_found"},
	{zovocarddomain.ErrBindingPlanRequired, response.CodeBadRequest, "error.zovocard_binding_plan_required"},
	{zovocarddomain.ErrBindingCountryInvalid, response.CodeBadRequest, "error.zovocard_binding_country_invalid"},
	{zovocarddomain.ErrBindingThresholdRange, response.CodeBadRequest, "error.zovocard_binding_threshold_range"},
	{zovocarddomain.ErrBindingTargetRange, response.CodeBadRequest, "error.zovocard_binding_target_range"},
	{zovocarddomain.ErrBindingMaxPerRunRange, response.CodeBadRequest, "error.zovocard_binding_max_per_run_range"},
	{zovocarddomain.ErrBindingDailyLimitRange, response.CodeBadRequest, "error.zovocard_binding_daily_limit_range"},
	{zovocardcontract.ErrBindingInvalid, response.CodeBadRequest, "error.zovocard_binding_invalid"},
	{zovocardcontract.ErrBindingExists, response.CodeBadRequest, "error.zovocard_binding_exists"},
	{zovocardcontract.ErrTargetInvalid, response.CodeBadRequest, "error.zovocard_target_invalid"},
	{zovocardcontract.ErrTargetSupplied, response.CodeBadRequest, "error.card_secret_account_sku"},
	{zovocardcontract.ErrCountInvalid, response.CodeBadRequest, "error.zovocard_count_invalid"},
	{zovocardcontract.ErrJobNotFound, response.CodeNotFound, "error.zovocard_job_not_found"},
	{zovocardcontract.ErrJobNotRetryable, response.CodeBadRequest, "error.zovocard_job_not_retryable"},
	{zovocardcontract.ErrJobInProgress, response.CodeBadRequest, "error.zovocard_job_in_progress"},
	{zovocardcontract.ErrReconcileInProgress, response.CodeBadRequest, "error.zovocard_reconcile_in_progress"},
	{zovocardcontract.ErrCDKNotVisible, response.CodeBadRequest, "error.zovocard_cdk_not_visible"},
	{zovocardcontract.ErrPersistFailed, response.CodeInternal, "error.zovocard_persist_failed"},
	{zovocardcontract.ErrProviderUnreachable, response.CodeInternal, "error.zovocard_provider_unreachable"},
	{zovocardcontract.ErrProviderUncertain, response.CodeInternal, "error.zovocard_provider_uncertain"},
}

// respondError 把领域错误映射成 i18n 文案；卡台拒绝时附上卡台返回的原因（如余额不足）。
func respondError(c *gin.Context, err error) {
	var providerErr *zovocardcontract.ProviderError
	if errors.Is(err, zovocardcontract.ErrProviderRejected) && errors.As(err, &providerErr) {
		message := i18n.T(i18n.ResolveLocale(c), "error.zovocard_provider_rejected")
		if providerErr.Message != "" {
			message += ": " + providerErr.Message
		}
		ginutil.RespondErrorWithMsg(c, response.CodeBadRequest, message, err)
		return
	}
	for _, mapping := range errorMappings {
		if errors.Is(err, mapping.target) {
			ginutil.RespondError(c, mapping.code, mapping.key, err)
			return
		}
	}
	ginutil.RespondError(c, response.CodeInternal, "error.zovocard_operation_failed", err)
}
