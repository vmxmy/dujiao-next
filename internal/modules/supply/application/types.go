package application

import (
	"time"

	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

type CreateSupplierInput struct {
	UserEmail string `json:"user_email"`
	Name      string `json:"name"`
	Note      string `json:"note"`
	AdminID   uint   `json:"-"`
}

type UpdateSupplierInput struct {
	Name string `json:"name"`
	Note string `json:"note"`
}

type SpecInput struct {
	ProductID       uint   `json:"product_id"`
	SKUID           uint   `json:"sku_id"`
	AccountTypeCode string `json:"account_type_code"`
	Enabled         bool   `json:"enabled"`
	DelistDays      *int   `json:"delist_days"`
}

// UpdateSpecInput 的 DelistDays 为空表示保持原值。
type UpdateSpecInput struct {
	AccountTypeCode string `json:"account_type_code"`
	Enabled         bool   `json:"enabled"`
	DelistDays      *int   `json:"delist_days"`
}

// ItemInput 是一个成品号的录入内容。
type ItemInput struct {
	Values         map[string]string `json:"values"`
	SupplyPrice    string            `json:"supply_price"`
	PaymentProofID uint              `json:"payment_proof_id"`
}

// SubmitInput 是一次供货提交；SupplierID 由服务端确定。
type SubmitInput struct {
	SupplierID     uint
	AdminID        uint
	SpecID         uint
	SourceDeclared bool
	Items          []ItemInput
}

// ImportInput 是一次 CSV 导入；Proofs 把表格里的凭证文件名对应到已上传的凭证。
type ImportInput struct {
	SupplierID     uint
	AdminID        uint
	SpecID         uint
	SourceDeclared bool
	Content        []byte
	Proofs         map[string]uint
}

// RowError 指出第几行的哪个字段有问题。Row 在表单提交时从 1 计数，在导入时是文件行号。
type RowError struct {
	Row   int    `json:"row"`
	Field string `json:"field"`
	Code  string `json:"code"`
}

// SubmitResult 要么给出新批次，要么给出全部错误；有任何错误时不写入任何成品号。
type SubmitResult struct {
	Batch  *supplydomain.Batch
	Errors []RowError
}

// UpdateItemInput 修改一个待审核的成品号。Values 只含要改的字段，空串表示清空选填字段。
type UpdateItemInput struct {
	SupplierID     uint              `json:"-"`
	Revision       int               `json:"revision"`
	Values         map[string]string `json:"values"`
	SupplyPrice    string            `json:"supply_price"`
	PaymentProofID uint              `json:"payment_proof_id"`
}

// ApproveInput 通过一个成品号。Revision 与 SupplyPrice 必须等于审核人看到的内容。
type ApproveInput struct {
	Revision       int      `json:"revision"`
	SupplyPrice    string   `json:"supply_price"`
	HandoverChecks []string `json:"handover_checks"`
}

// ViolationInput 标记违规。Reason 供应商可见，Basis 只给后台看。
type ViolationInput struct {
	Kind    string `json:"kind"`
	Reason  string `json:"reason"`
	Basis   string `json:"basis"`
	AdminID uint   `json:"-"`
}

// ViolationResult 汇总一次违规标记的影响。
type ViolationResult struct {
	Marked int `json:"marked"`
	supplycontract.DelistResult
	Voided int `json:"voided"`
	Owed   int `json:"owed"`
}

// RevealInput 描述谁为什么要查看凭据原文。
type RevealInput struct {
	ItemID        uint
	AdminID       uint
	AdminUsername string
	Reason        string
	ClientIP      string
	RequestID     string
}

type SupplierView struct {
	supplydomain.Supplier
	UserEmail string `json:"user_email"`
	IsSelf    bool   `json:"is_self"`
}

// ProductLabel 是供应商可以看到的全部商品信息。
type ProductLabel struct {
	ProductTitle  jsonmap.JSON `json:"product_title"`
	SKUSpecValues jsonmap.JSON `json:"sku_spec_values"`
}

// SpecView 是后台看到的可供货规格；Available 为 false 表示商品当前不能接受供货。
type SpecView struct {
	supplydomain.Spec
	ProductLabel
	Available   bool                      `json:"available"`
	AccountType *supplydomain.AccountType `json:"account_type"`
}

type OpenSpecView struct {
	ID uint `json:"id"`
	ProductLabel
	AccountType supplydomain.AccountType `json:"account_type"`
}

type BatchView struct {
	ID               uint      `json:"id"`
	Source           string    `json:"source"`
	ItemCount        int       `json:"item_count"`
	SourceDeclaredAt time.Time `json:"source_declared_at"`
	CreatedAt        time.Time `json:"created_at"`
	ProductLabel
	StatusCounts map[string]int `json:"status_counts"`
}

type AdminBatchView struct {
	BatchView
	SupplierID   uint   `json:"supplier_id"`
	SupplierName string `json:"supplier_name"`
}

// ItemView 是成品号的打码视图，供应商与后台共用；它不含凭据原文与任何后台人员信息。
type ItemView struct {
	ID                  uint              `json:"id"`
	BatchID             uint              `json:"batch_id"`
	Status              string            `json:"status"`
	SaleStatus          string            `json:"sale_status"`
	Revision            int               `json:"revision"`
	AccountTypeID       uint              `json:"account_type_id"`
	MaskedFields        map[string]string `json:"masked_fields"`
	SupplyPrice         money.Amount      `json:"supply_price"`
	PaymentProofID      uint              `json:"payment_proof_id"`
	StatusReason        string            `json:"status_reason"`
	DelistRequestedAt   *time.Time        `json:"delist_requested_at"`
	DelistRequestReason string            `json:"delist_request_reason"`
	DelistDismissReason string            `json:"delist_dismiss_reason"`
	PurgedAt            *time.Time        `json:"purged_at"`
	// DeliveryStatus 是已售出的号的售后结果；客情退款不影响供应商，仍为有效。
	DeliveryStatus string    `json:"delivery_status"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	ProductLabel
}

// ItemDetail 附带录入时的字段模板，供表单与详情页渲染。
type ItemDetail struct {
	ItemView
	AccountType supplydomain.AccountType `json:"account_type"`
}

type AdminItemView struct {
	ItemView
	SupplierID   uint       `json:"supplier_id"`
	SupplierName string     `json:"supplier_name"`
	IsSelf       bool       `json:"is_self"`
	ReviewedBy   *uint      `json:"reviewed_by"`
	ReviewedAt   *time.Time `json:"reviewed_at"`
	DelistedBy   *uint      `json:"delisted_by"`
	DelistedAt   *time.Time `json:"delisted_at"`
	// RefundKind 区分质保退款与客情退款，只给后台看。
	RefundKind string                  `json:"refund_kind"`
	Violation  *supplydomain.Violation `json:"violation"`
}

// HistoryEntry 是同一主邮箱过去一次驳回、撤回或下架的记录。
type HistoryEntry struct {
	ItemID       uint      `json:"item_id"`
	SupplierID   uint      `json:"supplier_id"`
	SupplierName string    `json:"supplier_name"`
	Status       string    `json:"status"`
	StatusReason string    `json:"status_reason"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type AdminItemDetail struct {
	AdminItemView
	AccountType    supplydomain.AccountType `json:"account_type"`
	HandoverChecks []string                 `json:"handover_checks"`
	RequiredChecks []string                 `json:"required_checks"`
	History        []HistoryEntry           `json:"history"`
	// ViolationHistory 含已撤销的违规记录。
	ViolationHistory []supplydomain.Violation `json:"violation_history"`
}
