package supplyhttp

import (
	"errors"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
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
	{supplycontract.ErrDeliveryNotFound, response.CodeNotFound, "error.supply_delivery_not_found"},
	{supplycontract.ErrDeliveryClosed, response.CodeBadRequest, "error.supply_delivery_closed"},
	{supplycontract.ErrAfterSaleNotFound, response.CodeNotFound, "error.supply_after_sale_not_found"},
	{supplycontract.ErrAfterSaleOpen, response.CodeBadRequest, "error.supply_after_sale_open"},
	{supplycontract.ErrAfterSaleClosed, response.CodeBadRequest, "error.supply_after_sale_closed"},
	{supplycontract.ErrContactTimeInvalid, response.CodeBadRequest, "error.supply_contact_time_invalid"},
	{supplycontract.ErrScreenshotRequired, response.CodeBadRequest, "error.supply_screenshot_required"},
	{supplycontract.ErrScreenshotTooMany, response.CodeBadRequest, "error.supply_screenshot_too_many"},
	{supplycontract.ErrScreenshotNotFound, response.CodeNotFound, "error.supply_screenshot_not_found"},
	{supplycontract.ErrReplaceOutOfWarranty, response.CodeBadRequest, "error.supply_replace_out_of_warranty"},
	{supplycontract.ErrReplaceLimit, response.CodeBadRequest, "error.supply_replace_limit"},
	{supplycontract.ErrReplaceOutOfStock, response.CodeBadRequest, "error.supply_replace_out_of_stock"},
	{supplycontract.ErrRefundKindMismatch, response.CodeBadRequest, "error.supply_refund_kind_mismatch"},
	{supplycontract.ErrViolationKindInvalid, response.CodeBadRequest, "error.supply_violation_kind_invalid"},
	{supplycontract.ErrViolationExists, response.CodeBadRequest, "error.supply_violation_exists"},
	{supplycontract.ErrViolationNotFound, response.CodeBadRequest, "error.supply_violation_not_found"},
	{supplycontract.ErrIdentityBanned, response.CodeBadRequest, "error.supply_identity_banned"},
	{supplycontract.ErrNoReplaceReason, response.CodeBadRequest, "error.supply_no_replace_reason"},
	{supplycontract.ErrHoldNotFound, response.CodeBadRequest, "error.supply_hold_not_found"},
	{supplycontract.ErrPayableNotPayable, response.CodeBadRequest, "error.supply_payable_not_payable"},
	{supplycontract.ErrPaymentAmountMismatch, response.CodeBadRequest, "error.supply_payment_amount_mismatch"},
	{supplycontract.ErrPaymentMethodInvalid, response.CodeBadRequest, "error.supply_payment_method_invalid"},
	{supplycontract.ErrPaymentReference, response.CodeBadRequest, "error.supply_payment_reference"},
	{supplycontract.ErrPaymentTimeInvalid, response.CodeBadRequest, "error.supply_payment_time_invalid"},
	{supplycontract.ErrPaymentNotFound, response.CodeNotFound, "error.supply_payment_not_found"},
	{supplycontract.ErrPaymentReversed, response.CodeBadRequest, "error.supply_payment_reversed"},
	{supplycontract.ErrCredentialsUnavailable, response.CodeInternal, "error.supply_replacement_unreadable"},
	{ordercontract.ErrRefundExpired, response.CodeBadRequest, "error.order_refund_expired"},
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
