package gormstore

import (
	"errors"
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
			bindingID, zovocarddomain.JobKindIssue, zovocarddomain.JobStatusFailed, since).
		Select("COALESCE(SUM(requested), 0)").Scan(&total).Error
	return int(total), err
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

func (r *ImportedCDKStore) ExistingProviderIDs(ids []int64) (map[int64]bool, error) {
	existing := make(map[int64]bool, len(ids))
	if len(ids) == 0 {
		return existing, nil
	}
	var found []int64
	if err := r.db.Model(&zovocarddomain.ImportedCDK{}).Where("provider_cdk_id IN ?", ids).Pluck("provider_cdk_id", &found).Error; err != nil {
		return nil, err
	}
	for _, id := range found {
		existing[id] = true
	}
	return existing, nil
}

func (r *ImportedCDKStore) CreateBatch(items []zovocarddomain.ImportedCDK) error {
	if len(items) == 0 {
		return nil
	}
	return r.db.CreateInBatches(&items, 200).Error
}
