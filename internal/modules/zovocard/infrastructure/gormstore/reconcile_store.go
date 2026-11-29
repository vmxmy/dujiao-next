package gormstore

import (
	"errors"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"

	"gorm.io/gorm"
)

const reconcileStateID = 1

// ReconcileStateStore 持久化唯一一行对账状态。
type ReconcileStateStore struct {
	db *gorm.DB
}

var _ zovocardcontract.ReconcileStateRepository = (*ReconcileStateStore)(nil)

func NewReconcileStateStore(db *gorm.DB) *ReconcileStateStore {
	return &ReconcileStateStore{db: db}
}

// Get 返回对账状态；从未对账时返回 nil, nil。
func (r *ReconcileStateStore) Get() (*zovocarddomain.ReconcileState, error) {
	var state zovocarddomain.ReconcileState
	if err := r.db.First(&state, reconcileStateID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &state, nil
}

// Save 新建或覆盖唯一一行状态。
func (r *ReconcileStateStore) Save(state *zovocarddomain.ReconcileState) error {
	state.ID = reconcileStateID
	return r.db.Save(state).Error
}
