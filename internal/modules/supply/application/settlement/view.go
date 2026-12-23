package settlement

import (
	"time"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
)

// BalanceView 是一个供应商的账务汇总。Debt 为负表示平台曾多扣，会在下次付款时补付。
type BalanceView struct {
	Payable money.Amount `json:"payable"`
	Debt    money.Amount `json:"debt"`
	Paid    money.Amount `json:"paid"`
}

// SupplierBalance 是后台结算页的一行供应商。
type SupplierBalance struct {
	BalanceView
	SupplierID   uint   `json:"supplier_id"`
	SupplierName string `json:"supplier_name"`
	Status       string `json:"status"`
	IsSelf       bool   `json:"is_self"`
}

// PayableView 是一条应结。它同时给供应商看，因此不含买家、订单号、售价和售后详情。
type PayableView struct {
	ID            uint              `json:"id"`
	ItemID        uint              `json:"item_id"`
	LoginAccount  string            `json:"login_account"`
	ProductTitle  jsonmap.JSON      `json:"product_title"`
	SKUSpecValues jsonmap.JSON      `json:"sku_spec_values"`
	Amount        money.Amount      `json:"amount"`
	Status        string            `json:"status"`
	Cause         string            `json:"cause"`
	Reason        string            `json:"reason"`
	WithdrawnAt   *time.Time        `json:"withdrawn_at"`
	CreatedAt     time.Time         `json:"created_at"`
	AccountType   map[string]string `json:"account_type"`
}

// PaymentView 是供应商看到的一笔付款或冲正。
type PaymentView struct {
	ID           uint         `json:"id"`
	ReversesID   *uint        `json:"reverses_id"`
	Reversed     bool         `json:"reversed"`
	GrossAmount  money.Amount `json:"gross_amount"`
	OffsetAmount money.Amount `json:"offset_amount"`
	PaidAmount   money.Amount `json:"paid_amount"`
	Method       string       `json:"method"`
	Reference    string       `json:"reference"`
	PaidAt       time.Time    `json:"paid_at"`
	PayableIDs   []uint       `json:"payable_ids"`
}

// AdminPaymentView 附带只给后台看的备注与操作人。
type AdminPaymentView struct {
	PaymentView
	Note      string    `json:"note"`
	AdminID   uint      `json:"admin_id"`
	CreatedAt time.Time `json:"created_at"`
}

// ListBalances 返回供应商及其账务汇总。
func (s *Service) ListBalances(filter supplycontract.SupplierFilter) ([]SupplierBalance, int64, error) {
	suppliers, total, err := s.store.ListSuppliers(filter)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]uint, 0, len(suppliers))
	for _, supplier := range suppliers {
		ids = append(ids, supplier.ID)
	}
	rows, err := s.store.Balances(ids)
	if err != nil {
		return nil, 0, err
	}
	balances := make(map[uint]supplydomain.Balance, len(rows))
	for _, row := range rows {
		balances[row.SupplierID] = row
	}
	views := make([]SupplierBalance, 0, len(suppliers))
	for _, supplier := range suppliers {
		balance, ok := balances[supplier.ID]
		if !ok {
			balance = supplydomain.Balance{Payable: zero(), Debt: zero(), Paid: zero()}
		}
		views = append(views, SupplierBalance{
			BalanceView: balanceView(balance), SupplierID: supplier.ID, SupplierName: supplier.Name, Status: supplier.Status, IsSelf: supplier.IsSelf(),
		})
	}
	return views, total, nil
}

// Balance 返回一个供应商的账务汇总。
func (s *Service) Balance(supplierID uint) (BalanceView, error) {
	balance, err := balanceOf(s.store, supplierID)
	return balanceView(balance), err
}

// ListPayables 返回应结及由流水推导的状态。
func (s *Service) ListPayables(filter supplycontract.PayableFilter) ([]PayableView, int64, error) {
	payables, total, err := s.store.ListPayables(filter)
	if err != nil {
		return nil, 0, err
	}
	states, err := deriveStates(s.store, payables)
	if err != nil {
		return nil, 0, err
	}
	itemIDs := make([]uint, 0, len(payables))
	for _, payable := range payables {
		itemIDs = append(itemIDs, payable.ItemID)
	}
	summaries, err := s.items.ItemSummaries(itemIDs)
	if err != nil {
		return nil, 0, err
	}
	views := make([]PayableView, 0, len(states))
	for _, state := range states {
		summary := summaries[state.ItemID]
		view := PayableView{
			ID: state.ID, ItemID: state.ItemID, LoginAccount: summary.LoginAccount, AccountType: summary.AccountType,
			ProductTitle: summary.ProductTitle, SKUSpecValues: summary.SKUSpecValues, Amount: state.Amount,
			Status: state.Status(), Cause: state.Cause, WithdrawnAt: state.WithdrawnAt, CreatedAt: state.CreatedAt,
		}
		// 售后原因由客服填写，可能带买家信息，只给出类别；违规原因在登记时已注明供应商可见。
		if state.Cause == supplydomain.CauseViolation {
			view.Reason = state.Reason
		}
		views = append(views, view)
	}
	return views, total, nil
}

// ListAdminPayments 返回付款登记与冲正。
func (s *Service) ListAdminPayments(filter supplycontract.LedgerFilter) ([]AdminPaymentView, int64, error) {
	payments, total, err := s.store.ListPayments(filter)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]uint, 0, len(payments))
	for _, payment := range payments {
		ids = append(ids, payment.ID)
	}
	items, err := s.store.PaymentItemsByPaymentIDs(ids)
	if err != nil {
		return nil, 0, err
	}
	payableIDs := make(map[uint][]uint, len(payments))
	for _, item := range items {
		payableIDs[item.PaymentID] = append(payableIDs[item.PaymentID], item.PayableID)
	}
	reversed, err := s.store.ReversedPaymentIDs(ids)
	if err != nil {
		return nil, 0, err
	}
	isReversed := make(map[uint]bool, len(reversed))
	for _, id := range reversed {
		isReversed[id] = true
	}
	views := make([]AdminPaymentView, 0, len(payments))
	for _, payment := range payments {
		views = append(views, AdminPaymentView{
			PaymentView: PaymentView{
				ID: payment.ID, ReversesID: payment.ReversesID, Reversed: isReversed[payment.ID],
				GrossAmount: payment.GrossAmount, OffsetAmount: payment.OffsetAmount, PaidAmount: payment.PaidAmount,
				Method: payment.Method, Reference: payment.Reference, PaidAt: payment.PaidAt, PayableIDs: payableIDs[payment.ID],
			},
			Note: payment.Reason, AdminID: payment.AdminID, CreatedAt: payment.CreatedAt,
		})
	}
	return views, total, nil
}

// ListPayments 返回一个供应商自己的付款与冲正，不含后台备注。
func (s *Service) ListPayments(supplierID uint, page, pageSize int) ([]PaymentView, int64, error) {
	views, total, err := s.ListAdminPayments(supplycontract.LedgerFilter{SupplierID: supplierID, Page: page, PageSize: pageSize})
	if err != nil {
		return nil, 0, err
	}
	own := make([]PaymentView, 0, len(views))
	for _, view := range views {
		own = append(own, view.PaymentView)
	}
	return own, total, nil
}

func balanceView(balance supplydomain.Balance) BalanceView {
	return BalanceView{Payable: balance.Payable, Debt: balance.Debt, Paid: balance.Paid}
}
