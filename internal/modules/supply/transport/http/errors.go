package supplyhttp

import (
	"errors"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	ginutil "github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

type errorMapping struct {
	target error
	code   int
	key    string
}

var errorMappings = []errorMapping{
	{supplycontract.ErrNotSupplier, response.CodeForbidden, "error.supply_not_supplier"},
	{supplycontract.ErrSupplierDisabled, response.CodeForbidden, "error.supply_supplier_disabled"},
	{supplycontract.ErrSupplierNotFound, response.CodeNotFound, "error.supply_supplier_not_found"},
	{supplycontract.ErrSupplierUserNotFound, response.CodeBadRequest, "error.supply_supplier_user_not_found"},
	{supplycontract.ErrSupplierExists, response.CodeBadRequest, "error.supply_supplier_exists"},
	{supplycontract.ErrSupplierInvalid, response.CodeBadRequest, "error.supply_supplier_invalid"},
	{supplycontract.ErrSupplierSelfLocked, response.CodeBadRequest, "error.supply_supplier_self_locked"},
	{supplycontract.ErrSpecNotFound, response.CodeNotFound, "error.supply_spec_not_found"},
	{supplycontract.ErrSpecExists, response.CodeBadRequest, "error.supply_spec_exists"},
	{supplycontract.ErrSpecTargetInvalid, response.CodeBadRequest, "error.supply_spec_target_invalid"},
	{supplycontract.ErrAccountTypeNotFound, response.CodeBadRequest, "error.supply_account_type_not_found"},
	{supplycontract.ErrDeclarationRequired, response.CodeBadRequest, "error.supply_declaration_required"},
	{supplycontract.ErrBatchEmpty, response.CodeBadRequest, "error.supply_batch_empty"},
	{supplycontract.ErrBatchTooLarge, response.CodeBadRequest, "error.supply_batch_too_large"},
	{supplycontract.ErrBatchNotFound, response.CodeNotFound, "error.supply_batch_not_found"},
	{supplycontract.ErrCSVTooLarge, response.CodeBadRequest, "error.supply_csv_too_large"},
	{supplycontract.ErrCSVEncoding, response.CodeBadRequest, "error.supply_csv_encoding"},
	{supplycontract.ErrProofTooLarge, response.CodeBadRequest, "error.supply_proof_too_large"},
	{supplycontract.ErrProofType, response.CodeBadRequest, "error.supply_proof_type"},
	{supplycontract.ErrProofQuota, response.CodeBadRequest, "error.supply_proof_quota"},
	{supplycontract.ErrProofNotFound, response.CodeNotFound, "error.supply_proof_not_found"},
	{supplycontract.ErrItemNotFound, response.CodeNotFound, "error.supply_item_not_found"},
	{supplycontract.ErrItemState, response.CodeBadRequest, "error.supply_item_state"},
	{supplycontract.ErrItemChanged, response.CodeBadRequest, "error.supply_item_changed"},
	{supplycontract.ErrReasonRequired, response.CodeBadRequest, "error.supply_reason_required"},
	{supplycontract.ErrReasonTooLong, response.CodeBadRequest, "error.supply_reason_too_long"},
	{supplycontract.ErrHandoverIncomplete, response.CodeBadRequest, "error.supply_handover_incomplete"},
	{supplycontract.ErrPriceMismatch, response.CodeBadRequest, "error.supply_price_mismatch"},
	{supplycontract.ErrDelistDaysInvalid, response.CodeBadRequest, "error.supply_delist_days_invalid"},
	{supplycontract.ErrSKUHasCardStock, response.CodeBadRequest, "error.supply_sku_has_card_stock"},
	{supplycontract.ErrSKUHasRestock, response.CodeBadRequest, "error.supply_sku_has_restock"},
	{supplycontract.ErrItemExpiring, response.CodeBadRequest, "error.supply_item_expiring"},
	{supplycontract.ErrItemSold, response.CodeBadRequest, "error.supply_item_sold"},
	{supplycontract.ErrCredentialsPurged, response.CodeBadRequest, "error.supply_credentials_purged"},
	{supplycontract.ErrDuplicate, response.CodeBadRequest, "error.supply_field_duplicate"},
}

func respondError(c *gin.Context, err error) {
	code, key := resolveError(err)
	ginutil.RespondError(c, code, key, err)
}

func resolveError(err error) (int, string) {
	for _, mapping := range errorMappings {
		if errors.Is(err, mapping.target) {
			return mapping.code, mapping.key
		}
	}
	return response.CodeInternal, "error.supply_operation_failed"
}

// respondBadRequest 不记录也不回显解析错误：请求体里有凭据，解析错误可能带出片段。
func respondBadRequest(c *gin.Context) {
	ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
}
