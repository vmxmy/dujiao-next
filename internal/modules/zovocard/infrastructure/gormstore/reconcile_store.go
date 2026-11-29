package gormstore

import (
	"errors"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"

	"gorm.io/gorm"
)

const reconcileStateID = 1

type ReconcileStateStore struct {
	db *gorm.DB
}

var _ zovocardcontract.ReconcileStateRepository = (*ReconcileStateStore)(nil)

func NewReconcileStateStore(db *gorm.DB) *ReconcileStateStore {
	return &ReconcileStateStore{db: db}
}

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

func (r *ReconcileStateStore) Save(state *zovocarddomain.ReconcileState) error {
	state.ID = reconcileStateID
	return r.db.Save(state).Error
}
