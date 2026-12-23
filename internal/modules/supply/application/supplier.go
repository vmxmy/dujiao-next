package application

import (
	"fmt"
	"strings"
	"unicode/utf8"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

const maxSupplierNameLength = 100

// ResolveSupplier 把登录用户换成供应商身份。供应商端每个请求都从这里取 ID，不接受前端传入。
func (s *Service) ResolveSupplier(userID uint) (*supplydomain.Supplier, error) {
	if userID == 0 {
		return nil, supplycontract.ErrNotSupplier
	}
	supplier, err := s.store.SupplierByUserID(userID)
	if err != nil {
		return nil, err
	}
	if supplier == nil {
		return nil, supplycontract.ErrNotSupplier
	}
	if !supplier.IsActive() {
		return nil, supplycontract.ErrSupplierDisabled
	}
	return supplier, nil
}

// SelfSupplier 返回平台自营供应商，后台代录时使用。
func (s *Service) SelfSupplier() (*supplydomain.Supplier, error) {
	supplier, err := s.store.SelfSupplier()
	if err != nil {
		return nil, err
	}
	if supplier == nil {
		return nil, supplycontract.ErrSupplierNotFound
	}
	return supplier, nil
}

func (s *Service) ListSuppliers(filter supplycontract.SupplierFilter) ([]SupplierView, int64, error) {
	suppliers, total, err := s.store.ListSuppliers(filter)
	if err != nil {
		return nil, 0, err
	}
	userIDs := make([]uint, 0, len(suppliers))
	for _, supplier := range suppliers {
		if supplier.UserID != nil {
			userIDs = append(userIDs, *supplier.UserID)
		}
	}
	users, err := s.users.ListByIDs(unique(userIDs))
	if err != nil {
		return nil, 0, err
	}
	emails := make(map[uint]string, len(users))
	for _, user := range users {
		emails[user.ID] = user.Email
	}
	views := make([]SupplierView, 0, len(suppliers))
	for _, supplier := range suppliers {
		view := SupplierView{Supplier: supplier, IsSelf: supplier.IsSelf()}
		if supplier.UserID != nil {
			view.UserEmail = emails[*supplier.UserID]
		}
		views = append(views, view)
	}
	return views, total, nil
}

// CreateSupplier 为一个已注册的前台用户开通供应商身份。
func (s *Service) CreateSupplier(input CreateSupplierInput) (*supplydomain.Supplier, error) {
	name, err := supplierName(input.Name)
	if err != nil {
		return nil, err
	}
	user, err := s.users.GetByEmail(strings.ToLower(strings.TrimSpace(input.UserEmail)))
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, supplycontract.ErrSupplierUserNotFound
	}
	supplier := &supplydomain.Supplier{
		UserID:    &user.ID,
		Name:      name,
		Status:    supplydomain.SupplierStatusActive,
		Note:      strings.TrimSpace(input.Note),
		CreatedBy: &input.AdminID,
	}
	if err := s.store.CreateSupplier(supplier); err != nil {
		return nil, err
	}
	return supplier, nil
}

func (s *Service) UpdateSupplier(id uint, input UpdateSupplierInput) error {
	name, err := supplierName(input.Name)
	if err != nil {
		return err
	}
	if _, err := s.supplierByID(id); err != nil {
		return err
	}
	return s.store.UpdateSupplierProfile(id, name, strings.TrimSpace(input.Note))
}

// DisableSupplier 停用供应商，并在同一事务内下架其全部未售成品号。返回下架数量。
func (s *Service) DisableSupplier(id, adminID uint, rawReason string) (int64, error) {
	reason, err := requireReason(rawReason)
	if err != nil {
		return 0, err
	}
	supplier, err := s.supplierByID(id)
	if err != nil {
		return 0, err
	}
	if supplier.IsSelf() {
		return 0, supplycontract.ErrSupplierSelfLocked
	}
	now := s.now()
	var delisted int64
	err = s.store.WithinTransaction(func(tx supplycontract.Store) error {
		// 先改状态占住供应商行，之后不会再有新的提交进来。
		if err := tx.SetSupplierStatus(id, supplydomain.SupplierStatusDisabled, &now); err != nil {
			return err
		}
		delisted, err = delistScope(tx, supplycontract.DelistScope{SupplierID: id},
			supplycontract.Delisting{AdminID: adminID, Reason: reason, At: now})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("disable supplier: %w", err)
	}
	return delisted, nil
}

// EnableSupplier 恢复供应商；停用时下架的成品号不会自动恢复。
func (s *Service) EnableSupplier(id uint) error {
	if _, err := s.supplierByID(id); err != nil {
		return err
	}
	return s.store.SetSupplierStatus(id, supplydomain.SupplierStatusActive, nil)
}

func (s *Service) supplierByID(id uint) (*supplydomain.Supplier, error) {
	supplier, err := s.store.SupplierByID(id)
	if err != nil {
		return nil, err
	}
	if supplier == nil {
		return nil, supplycontract.ErrSupplierNotFound
	}
	return supplier, nil
}

func supplierName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxSupplierNameLength {
		return "", supplycontract.ErrSupplierInvalid
	}
	return name, nil
}

func delistScope(tx supplycontract.Store, scope supplycontract.DelistScope, delisting supplycontract.Delisting) (int64, error) {
	count, err := tx.DelistUnsoldItems(scope, delisting)
	if err != nil {
		return 0, err
	}
	return count, tx.ReleaseClosedClaims(scope)
}
