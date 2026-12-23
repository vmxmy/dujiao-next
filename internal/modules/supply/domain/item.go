package domain

import (
	"time"

	"github.com/dujiao-next/internal/shared/money"
)

const (
	BatchSourceManual = "manual"
	BatchSourceCSV    = "csv"
)

const (
	// MaxBatchItems 是一次提交最多包含的成品号数量。
	MaxBatchItems = 200
	// MaxCSVBytes 是导入表格的大小上限。
	MaxCSVBytes = 1 << 20
	// MaxProofBytes 是单张付款凭证的大小上限。
	MaxProofBytes = 5 << 20
	// MaxUnusedProofs 限制单个供应商已上传但还没有被成品号引用的凭证数量。
	MaxUnusedProofs = 2 * MaxBatchItems
	// UnusedProofTTL 之后仍未被引用的凭证会被清理。
	UnusedProofTTL = 24 * time.Hour
	// MaxReasonLength 是驳回、下架、查看原因的字数上限。
	MaxReasonLength = 500
)

// Batch 是供应商一次提交的一组成品号。
type Batch struct {
	ID               uint      `gorm:"primarykey" json:"id"`
	SupplierID       uint      `gorm:"not null;index" json:"supplier_id"`
	SpecID           uint      `gorm:"not null;index" json:"spec_id"`
	ProductID        uint      `gorm:"not null" json:"product_id"`
	SKUID            uint      `gorm:"column:sku_id;not null" json:"sku_id"`
	Source           string    `gorm:"type:varchar(16);not null" json:"source"`
	ItemCount        int       `gorm:"not null" json:"item_count"`
	SourceDeclaredAt time.Time `gorm:"not null" json:"source_declared_at"`
	CreatedByAdminID *uint     `json:"created_by_admin_id,omitempty"`
	CreatedAt        time.Time `gorm:"index" json:"created_at"`
}

func (Batch) TableName() string { return "supply_batches" }

const (
	ItemStatusPending = "pending"
	// ItemStatusApproved 表示已通过审核且没有下架；是否在售、已售以关联的卡密行为准，见 SaleStatusOf。
	ItemStatusApproved  = "approved"
	ItemStatusRejected  = "rejected"
	ItemStatusWithdrawn = "withdrawn"
	ItemStatusDelisted  = "delisted"
)

// ClosedItemStatuses 是不再占用登录账号与主邮箱的状态。
func ClosedItemStatuses() []string {
	return []string{ItemStatusRejected, ItemStatusWithdrawn, ItemStatusDelisted}
}

// UnsoldItemStatuses 是整批下架与停用供应商时要处理的状态。
func UnsoldItemStatuses() []string {
	return []string{ItemStatusPending, ItemStatusApproved}
}

// 控制权移交核对项；通过审核时必须全部确认。
const (
	HandoverPrimaryEmail      = "primary_email"
	HandoverAuxiliaryEmail    = "auxiliary_email"
	HandoverForwardingAliases = "forwarding_aliases"
)

// HandoverChecks 返回通过审核必须确认的全部核对项。
func HandoverChecks() []string {
	return []string{HandoverPrimaryEmail, HandoverAuxiliaryEmail, HandoverForwardingAliases}
}

// HandoverComplete 判断核对项是否全部确认。
func HandoverComplete(checked []string) bool {
	confirmed := make(map[string]struct{}, len(checked))
	for _, check := range checked {
		confirmed[check] = struct{}{}
	}
	for _, check := range HandoverChecks() {
		if _, ok := confirmed[check]; !ok {
			return false
		}
	}
	return true
}

// Item 是一个成品号。凭据原文只存在于 CredentialCipher；MaskedFields 是写入时生成的打码快照。
type Item struct {
	ID                    uint              `gorm:"primarykey"`
	BatchID               uint              `gorm:"not null;index"`
	SupplierID            uint              `gorm:"not null;index"`
	ProductID             uint              `gorm:"not null"`
	SKUID                 uint              `gorm:"column:sku_id;not null;index"`
	AccountTypeID         uint              `gorm:"not null"`
	Status                string            `gorm:"type:varchar(16);not null;index"`
	Revision              int               `gorm:"not null;default:1"`
	LoginAccountHash      string            `gorm:"type:varchar(64);not null"`
	PrimaryEmailHash      string            `gorm:"type:varchar(64);not null;index"`
	MaskedFields          map[string]string `gorm:"type:text;not null;serializer:json"`
	CredentialCipher      string            `gorm:"type:text;not null"`
	SubscriptionExpiresAt time.Time         `gorm:"not null;index"`
	ProxyExpiresAt        *time.Time        `gorm:"index"`
	SupplyPrice           money.Amount      `gorm:"type:decimal(20,2);not null"`
	PaymentProofID        uint              `gorm:"not null;uniqueIndex"`
	HandoverChecks        []string          `gorm:"type:text;serializer:json"`
	StatusReason          string            `gorm:"type:text"`
	ReviewedBy            *uint
	ReviewedAt            *time.Time
	DelistedBy            *uint
	DelistedAt            *time.Time
	// CardSecretID 关联上架时生成的卡密行；为空表示还没有上架。
	CardSecretID *uint `gorm:"uniqueIndex"`
	// ClosedAt 是进入驳回、撤回或下架状态的时间，凭据保留期从这里起算。
	ClosedAt *time.Time `gorm:"index"`
	// PurgedAt 之后凭据密文与付款凭证已清除，只剩审核记录与去重信息。
	PurgedAt            *time.Time
	DelistRequestedAt   *time.Time `gorm:"index"`
	DelistRequestReason string     `gorm:"type:text"`
	DelistDismissReason string     `gorm:"type:text"`
	CreatedAt           time.Time  `gorm:"index"`
	UpdatedAt           time.Time
}

func (Item) TableName() string { return "account_items" }

const (
	ClaimKindLogin = "login_account"
	ClaimKindEmail = "primary_email"
)

// Claim 是成品号对登录账号或主邮箱的占用，唯一索引保证并发提交只有一个成功。
// 登录账号的 Scope 是账号类型；主邮箱不分平台，Scope 为空串。
type Claim struct {
	ID        uint      `gorm:"primarykey"`
	Kind      string    `gorm:"type:varchar(16);not null;uniqueIndex:idx_account_claim"`
	Scope     string    `gorm:"type:varchar(32);not null;uniqueIndex:idx_account_claim"`
	Hash      string    `gorm:"type:varchar(64);not null;uniqueIndex:idx_account_claim"`
	ItemID    uint      `gorm:"not null;index"`
	CreatedAt time.Time `gorm:"not null"`
}

func (Claim) TableName() string { return "account_claims" }

// PaymentProof 是一张加密保存的付款凭证。不记录原始文件名，避免文件名里带账号。
type PaymentProof struct {
	ID            uint      `gorm:"primarykey"`
	SupplierID    uint      `gorm:"not null;index"`
	ContentType   string    `gorm:"type:varchar(64);not null"`
	Size          int       `gorm:"not null"`
	ContentCipher []byte    `gorm:"not null"`
	CreatedAt     time.Time `gorm:"not null;index"`
}

func (PaymentProof) TableName() string { return "supply_payment_proofs" }

// CredentialAccessLog 记录一次查看凭据原文，只追加不修改。
type CredentialAccessLog struct {
	ID            uint      `gorm:"primarykey" json:"id"`
	ItemID        uint      `gorm:"not null;index" json:"item_id"`
	SupplierID    uint      `gorm:"not null;index" json:"supplier_id"`
	AdminID       uint      `gorm:"not null;index" json:"admin_id"`
	AdminUsername string    `gorm:"type:varchar(100);not null" json:"admin_username"`
	Reason        string    `gorm:"type:text;not null" json:"reason"`
	ClientIP      string    `gorm:"type:varchar(64);not null" json:"client_ip"`
	RequestID     string    `gorm:"type:varchar(64);not null" json:"request_id"`
	CreatedAt     time.Time `gorm:"not null;index" json:"created_at"`
}

func (CredentialAccessLog) TableName() string { return "credential_access_logs" }
