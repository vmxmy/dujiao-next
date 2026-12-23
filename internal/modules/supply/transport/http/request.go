package supplyhttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"

	"github.com/dujiao-next/internal/i18n"
	supplyapp "github.com/dujiao-next/internal/modules/supply/application"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	ginutil "github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

const (
	maxJSONBytes = 4 << 20
	// multipartOverhead 给表单边界与随表单提交的凭证对照表留余量。
	multipartOverhead = 256 << 10
)

type submitRequest struct {
	SpecID         uint                  `json:"spec_id"`
	SourceDeclared bool                  `json:"source_declared"`
	Items          []supplyapp.ItemInput `json:"items"`
}

type reasonRequest struct {
	Reason string `json:"reason"`
}

type rowErrorView struct {
	supplyapp.RowError
	Message string `json:"message"`
}

type submitResponse struct {
	BatchID uint           `json:"batch_id"`
	Errors  []rowErrorView `json:"errors"`
}

// bindJSON 限制请求体大小，失败时只回通用提示。
func bindJSON(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSONBytes)
	if err := c.ShouldBindJSON(target); err != nil {
		respondBadRequest(c)
		return false
	}
	return true
}

func bindReason(c *gin.Context) (string, bool) {
	var request reasonRequest
	ok := bindJSON(c, &request)
	return request.Reason, ok
}

func pathID(c *gin.Context) (uint, bool) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		respondBadRequest(c)
		return 0, false
	}
	return id, true
}

// readFormFile 读取表单文件；超出上限时返回 tooLarge。
func readFormFile(c *gin.Context, limit int64, tooLarge error) ([]byte, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+multipartOverhead)
	header, err := c.FormFile("file")
	if err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			respondError(c, tooLarge)
		} else {
			respondBadRequest(c)
		}
		return nil, false
	}
	if header.Size > limit {
		respondError(c, tooLarge)
		return nil, false
	}
	content, err := readAll(header)
	if err != nil {
		respondError(c, err)
		return nil, false
	}
	return content, true
}

func readAll(header *multipart.FileHeader) ([]byte, error) {
	file, err := header.Open()
	if err != nil {
		return nil, fmt.Errorf("open uploaded file: %w", err)
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("read uploaded file: %w", err)
	}
	return content, nil
}

func bindSubmit(c *gin.Context, supplierID, adminID uint) (supplyapp.SubmitInput, bool) {
	var request submitRequest
	if !bindJSON(c, &request) {
		return supplyapp.SubmitInput{}, false
	}
	return supplyapp.SubmitInput{
		SupplierID: supplierID, AdminID: adminID, SpecID: request.SpecID,
		SourceDeclared: request.SourceDeclared, Items: request.Items,
	}, true
}

func bindImport(c *gin.Context, supplierID, adminID uint) (supplyapp.ImportInput, bool) {
	content, ok := readFormFile(c, supplydomain.MaxCSVBytes, supplycontract.ErrCSVTooLarge)
	if !ok {
		return supplyapp.ImportInput{}, false
	}
	specID, err := ginutil.ParseQueryUint(c.PostForm("spec_id"), true)
	if err != nil {
		respondBadRequest(c)
		return supplyapp.ImportInput{}, false
	}
	proofs := map[string]uint{}
	if raw := c.PostForm("proofs"); raw != "" {
		if json.Unmarshal([]byte(raw), &proofs) != nil {
			respondBadRequest(c)
			return supplyapp.ImportInput{}, false
		}
	}
	return supplyapp.ImportInput{
		SupplierID: supplierID, AdminID: adminID, SpecID: specID,
		SourceDeclared: c.PostForm("source_declared") == "true", Content: content, Proofs: proofs,
	}, true
}

func respondSubmit(c *gin.Context, result *supplyapp.SubmitResult, err error) {
	if err != nil {
		respondError(c, err)
		return
	}
	view := submitResponse{Errors: rowErrorViews(c, result.Errors)}
	if result.Batch != nil {
		view.BatchID = result.Batch.ID
	}
	response.Success(c, view)
}

func respondUpdate(c *gin.Context, rowErrors []supplyapp.RowError, err error) {
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"errors": rowErrorViews(c, rowErrors)})
}

func rowErrorViews(c *gin.Context, rowErrors []supplyapp.RowError) []rowErrorView {
	locale := i18n.ResolveLocale(c)
	views := make([]rowErrorView, 0, len(rowErrors))
	for _, rowError := range rowErrors {
		views = append(views, rowErrorView{RowError: rowError, Message: i18n.T(locale, "error.supply_field_"+rowError.Code)})
	}
	return views
}

func respondDone(c *gin.Context, err error) {
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, nil)
}

func uploadProof(c *gin.Context, upload func(content []byte) (uint, error)) {
	content, ok := readFormFile(c, supplydomain.MaxProofBytes, supplycontract.ErrProofTooLarge)
	if !ok {
		return
	}
	id, err := upload(content)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, gin.H{"id": id})
}

// respondProof 直接输出文件；失败时用真实 HTTP 状态码，前端按二进制读取时才能识别。
func respondProof(c *gin.Context, proof *supplycontract.ProofContent, err error) {
	if err != nil {
		code, key := resolveError(err)
		ginutil.RequestLog(c).Errorw("supply_payment_proof_failed", "error", err)
		response.ErrorWithHTTPStatus(c, code, code, i18n.T(i18n.ResolveLocale(c), key))
		return
	}
	noStore(c)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	c.Header("Content-Disposition", "inline")
	c.Data(http.StatusOK, proof.ContentType, proof.Content)
}

func respondTemplate(c *gin.Context, content []byte, err error) {
	if err != nil {
		respondError(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="supply-import-template.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", content)
}

func noStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
}
