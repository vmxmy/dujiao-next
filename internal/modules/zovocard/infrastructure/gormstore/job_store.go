package gormstore

import (
	"errors"
	"fmt"
	"time"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"

	"gorm.io/gorm"
)

// JobStore 持久化导入任务。
type JobStore struct {
	db *gorm.DB
}

var _ zovocardcontract.JobRepository = (*JobStore)(nil)

func NewJobStore(db *gorm.DB) *JobStore {
	return &JobStore{db: db}
}

// Transaction 为装配层组合跨模块事务提供入口。
func (r *JobStore) Transaction(fn func(tx *gorm.DB) error) error {
	return r.db.Transaction(fn)
}

// BindTx 将任务端口绑定到调用方事务。
func (r *JobStore) BindTx(tx *gorm.DB) zovocardcontract.JobRepository {
	if tx == nil {
		return r
	}
	return &JobStore{db: tx}
}

func (r *JobStore) GetByID(id uint) (*zovocarddomain.Job, error) {
	var job zovocarddomain.Job
	if err := r.db.First(&job, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &job, nil
}

func (r *JobStore) Create(job *zovocarddomain.Job) error {
	return r.db.Create(job).Error
}

func (r *JobStore) Update(job *zovocarddomain.Job) error {
	return r.db.Save(job).Error
}

func (r *JobStore) List(filter zovocardcontract.JobFilter) ([]zovocarddomain.Job, int64, error) {
	query := r.db.Model(&zovocarddomain.Job{})
	if filter.BindingID > 0 {
		query = query.Where("binding_id = ?", filter.BindingID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var jobs []zovocarddomain.Job
	if err := query.Order("id DESC").Offset((filter.Page - 1) * filter.PageSize).Limit(filter.PageSize).Find(&jobs).Error; err != nil {
		return nil, 0, err
	}
	return jobs, total, nil
}

func (r *JobStore) FindOpenByBinding(bindingID uint) (*zovocarddomain.Job, error) {
	return r.first(r.db.Where("binding_id = ? AND status IN ?", bindingID,
		[]string{zovocarddomain.JobStatusPending, zovocarddomain.JobStatusUncertain}).Order("id ASC"))
}

func (r *JobStore) LatestAutoByBinding(bindingID uint) (*zovocarddomain.Job, error) {
	return r.first(r.db.Where("binding_id = ? AND trigger_source = ?", bindingID, zovocarddomain.JobTriggerAuto).Order("id DESC"))
}

// SumIssueRequestedSince 统计窗口内可能已扣费的发码张数（失败任务不计）。
func (r *JobStore) SumIssueRequestedSince(bindingID uint, since time.Time) (int, error) {
	var total int64
	err := r.db.Model(&zovocarddomain.Job{}).
		Where("binding_id = ? AND kind = ? AND status <> ? AND created_at >= ?",
			bindingID, zovocarddomain.JobKindIssue, zovocarddomain.JobStatusFailed, since.UTC()).
		Select("COALESCE(SUM(requested), 0)").Scan(&total).Error
	return int(total), err
}

func (r *JobStore) SumIssueRequestedByPlanSince(since time.Time) (map[string]int, error) {
	var rows []struct {
		Plan  string
		Total int
	}
	err := r.db.Model(&zovocarddomain.Job{}).
		Where("kind = ? AND status <> ? AND created_at >= ?", zovocarddomain.JobKindIssue, zovocarddomain.JobStatusFailed, since.UTC()).
		Select("plan, COALESCE(SUM(requested), 0) AS total").Group("plan").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	byPlan := make(map[string]int, len(rows))
	for _, row := range rows {
		byPlan[row.Plan] = row.Total
	}
	return byPlan, nil
}

func (r *JobStore) first(query *gorm.DB) (*zovocarddomain.Job, error) {
	var job zovocarddomain.Job
	if err := query.First(&job).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &job, nil
}

// ImportedCDKStore 记录已入库的卡台 CDK。
type ImportedCDKStore struct {
	db *gorm.DB
}

var _ zovocardcontract.ImportedCDKRepository = (*ImportedCDKStore)(nil)

func NewImportedCDKStore(db *gorm.DB) *ImportedCDKStore {
	return &ImportedCDKStore{db: db}
}

// BindTx 将导入记录端口绑定到调用方事务。
func (r *ImportedCDKStore) BindTx(tx *gorm.DB) zovocardcontract.ImportedCDKRepository {
	if tx == nil {
		return r
	}
	return &ImportedCDKStore{db: tx}
}

func (r *ImportedCDKStore) ListByProviderIDs(ids []int64) ([]zovocarddomain.ImportedCDK, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var items []zovocarddomain.ImportedCDK
	if err := r.db.Where("provider_cdk_id IN ?", ids).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *ImportedCDKStore) CreateBatch(items []zovocarddomain.ImportedCDK) error {
	if len(items) == 0 {
		return nil
	}
	return r.db.CreateInBatches(&items, 200).Error
}

func (r *ImportedCDKStore) Relink(items []zovocarddomain.ImportedCDK) error {
	for _, item := range items {
		result := r.db.Model(&zovocarddomain.ImportedCDK{}).
			Where("provider_cdk_id = ?", item.ProviderCDKID).
			Updates(map[string]interface{}{
				"job_id":               item.JobID,
				"binding_id":           item.BindingID,
				"product_id":           item.ProductID,
				"sku_id":               item.SKUID,
				"card_secret_batch_id": item.CardSecretBatchID,
				"card_secret_id":       item.CardSecretID,
				"plan":                 item.Plan,
				"fee_minor":            item.FeeMinor,
				"dead_status":          "",
				"dead_at":              nil,
				"withdrawn":            false,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("relink imported cdk %d: %d rows affected", item.ProviderCDKID, result.RowsAffected)
		}
	}
	return nil
}

func (r *ImportedCDKStore) ListByCardSecretIDs(ids []uint) ([]zovocarddomain.ImportedCDK, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var items []zovocarddomain.ImportedCDK
	if err := r.db.Where("card_secret_id IN ?", ids).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *ImportedCDKStore) MarkDead(marks []zovocardcontract.DeadMark, at time.Time) error {
	for _, mark := range marks {
		err := r.db.Model(&zovocarddomain.ImportedCDK{}).
			Where("provider_cdk_id = ?", mark.ProviderCDKID).
			Updates(map[string]interface{}{"dead_status": mark.Status, "dead_at": at, "withdrawn": mark.Withdrawn}).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *ImportedCDKStore) ListDead(after *time.Time, limit int) ([]zovocarddomain.ImportedCDK, error) {
	query := r.db.Where("dead_at IS NOT NULL")
	if after != nil {
		query = query.Where("dead_at > ?", *after)
	}
	query = query.Order("dead_at DESC, id DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	var items []zovocarddomain.ImportedCDK
	if err := query.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}
