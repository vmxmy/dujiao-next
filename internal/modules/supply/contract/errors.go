package contract

import "errors"

var (
	ErrSecretKeyMissing     = errors.New("supply: app.secret_key is required to protect credentials")
	ErrNotSupplier          = errors.New("supply: user is not a supplier")
	ErrSupplierDisabled     = errors.New("supply: supplier is disabled")
	ErrSupplierNotFound     = errors.New("supply: supplier not found")
	ErrSupplierUserNotFound = errors.New("supply: no storefront user has this email")
	ErrSupplierExists       = errors.New("supply: user is already a supplier")
	ErrSupplierInvalid      = errors.New("supply: supplier name is invalid")
	ErrSupplierSelfLocked   = errors.New("supply: the self-operated supplier cannot be disabled")
	ErrSpecNotFound         = errors.New("supply: spec not found")
	ErrSpecExists           = errors.New("supply: spec already exists for this sku")
	ErrSpecTargetInvalid    = errors.New("supply: sku cannot accept supply")
	ErrAccountTypeNotFound  = errors.New("supply: account type not found")
	ErrDeclarationRequired  = errors.New("supply: source declaration is required")
	ErrBatchEmpty           = errors.New("supply: batch has no items")
	ErrBatchTooLarge        = errors.New("supply: batch has too many items")
	ErrBatchNotFound        = errors.New("supply: batch not found")
	ErrCSVTooLarge          = errors.New("supply: csv file is too large")
	ErrCSVEncoding          = errors.New("supply: csv file is not utf-8")
	ErrProofTooLarge        = errors.New("supply: payment proof is too large")
	ErrProofType            = errors.New("supply: payment proof type is not allowed")
	ErrProofQuota           = errors.New("supply: too many unused payment proofs")
	ErrProofNotFound        = errors.New("supply: payment proof not found")
	ErrItemNotFound         = errors.New("supply: item not found")
	ErrItemState            = errors.New("supply: item status does not allow this action")
	ErrItemChanged          = errors.New("supply: item was changed by someone else")
	ErrReasonRequired       = errors.New("supply: reason is required")
	ErrReasonTooLong        = errors.New("supply: reason is too long")
	ErrHandoverIncomplete   = errors.New("supply: handover checks are incomplete")
	ErrPriceMismatch        = errors.New("supply: confirmed price differs from the supply price")
	// ErrDuplicate 表示占用写入时撞上唯一约束，调用方据此回滚并逐行定位重复项。
	ErrDuplicate = errors.New("supply: login account or primary email is already claimed")
	// ErrProofReused 表示付款凭证已经被另一个成品号引用。
	ErrProofReused = errors.New("supply: payment proof is already used")
)
