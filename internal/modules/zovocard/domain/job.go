package domain

import "time"

const (
	JobKindSync  = "sync"
	JobKindIssue = "issue"
)

const (
	JobTriggerManual = "manual"
	JobTriggerAuto   = "auto"
)

const (
	JobStatusPending   = "pending"
	JobStatusSucceeded = "succeeded"
	JobStatusFailed    = "failed"
	// JobStatusUncertain 表示发码请求已发出但结果不明，只能用原幂等键重试。
	JobStatusUncertain = "uncertain"
)

// Job 记录一次从卡台导入卡密的动作（同步已有码或新发码）。
type Job struct {
	ID                uint       `gorm:"primarykey" json:"id"`
	BindingID         uint       `gorm:"not null;index" json:"binding_id"`
	ProductID         uint       `gorm:"not null;index" json:"product_id"`
	SKUID             uint       `gorm:"column:sku_id;not null;default:0" json:"sku_id"`
	Plan              string     `gorm:"type:varchar(64);not null" json:"plan"`
	PaymentCountry    string     `gorm:"type:varchar(8);not null;default:''" json:"payment_country"`
	Kind              string     `gorm:"type:varchar(16);not null" json:"kind"`
	Trigger           string     `gorm:"column:trigger_source;type:varchar(16);not null" json:"trigger"`
	Status            string     `gorm:"type:varchar(16);not null;index" json:"status"`
	IdempotencyKey    *string    `gorm:"type:varchar(64);uniqueIndex" json:"-"`
	Requested         int        `gorm:"not null;default:0" json:"requested"`
	Imported          int        `gorm:"not null;default:0" json:"imported"`
	Skipped           int        `gorm:"not null;default:0" json:"skipped"`
	FeeMinor          int64      `gorm:"not null;default:0" json:"fee_minor"`
	CardSecretBatchID *uint      `gorm:"index" json:"card_secret_batch_id,omitempty"`
	ErrorMessage      string     `gorm:"type:text" json:"error_message"`
	AdminID           *uint      `gorm:"index" json:"admin_id,omitempty"`
	FinishedAt        *time.Time `json:"finished_at,omitempty"`
	CreatedAt         time.Time  `gorm:"index" json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

func (Job) TableName() string {
	return "zovocard_import_jobs"
}

// IsOpen 表示任务尚未得到确定结果，同一绑定不能再发起新的发码。
func (j *Job) IsOpen() bool {
	return j.Status == JobStatusPending || j.Status == JobStatusUncertain
}

// Retryable 只有结果不明的发码任务可以用原幂等键重试。
func (j *Job) Retryable() bool {
	return j.Kind == JobKindIssue && j.Status == JobStatusUncertain && j.IdempotencyKey != nil
}

// ImportedCDK 记录已写入卡密库存的卡台 CDK，卡台 CDK ID 全局唯一，防止重复入库。
type ImportedCDK struct {
	ID                uint       `gorm:"primarykey" json:"id"`
	ProviderCDKID     int64      `gorm:"not null;uniqueIndex" json:"provider_cdk_id"`
	JobID             uint       `gorm:"not null;index" json:"job_id"`
	BindingID         uint       `gorm:"not null;index" json:"binding_id"`
	ProductID         uint       `gorm:"not null" json:"product_id"`
	SKUID             uint       `gorm:"column:sku_id;not null;default:0" json:"sku_id"`
	CardSecretBatchID uint       `gorm:"not null;index" json:"card_secret_batch_id"`
	Plan              string     `gorm:"type:varchar(64);not null" json:"plan"`
	FeeMinor          int64      `gorm:"not null;default:0" json:"fee_minor"`
	CardSecretID      uint       `gorm:"not null;default:0;index" json:"card_secret_id"`          // 0 = 对账上线前入库的旧数据，无法逐张对账
	DeadStatus        string     `gorm:"type:varchar(16);not null;default:''" json:"dead_status"` // 卡台报告的非 unused 状态
	DeadAt            *time.Time `gorm:"index" json:"dead_at,omitempty"`
	Withdrawn         bool       `gorm:"not null;default:false" json:"withdrawn"` // false 且 DeadStatus 非空 = 已被订单占用，需要人工售后
	CreatedAt         time.Time  `json:"created_at"`
}

func (ImportedCDK) TableName() string {
	return "zovocard_imported_cdks"
}
