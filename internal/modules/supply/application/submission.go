package application

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

var pricePattern = regexp.MustCompile(`^\d{1,9}(\.\d{1,2})?$`)

// errRejectedRows 只用来让事务回滚，逐行错误另外带出。
var errRejectedRows = errors.New("supply: submission has invalid rows")

type submission struct {
	supplierID     uint
	adminID        uint
	specID         uint
	sourceDeclared bool
	source         string
}

// draftRow 是一行待提交的内容；proofError 由导入阶段填写。
type draftRow struct {
	row        int
	input      ItemInput
	proofError string
}

// SubmitBatch 提交一组手工录入的成品号，全部合格才写入。
func (s *Service) SubmitBatch(input SubmitInput) (*SubmitResult, error) {
	rows := make([]draftRow, 0, len(input.Items))
	for i, item := range input.Items {
		rows = append(rows, draftRow{row: i + 1, input: item})
	}
	return s.submit(submission{
		supplierID: input.SupplierID, adminID: input.AdminID, specID: input.SpecID,
		sourceDeclared: input.SourceDeclared, source: supplydomain.BatchSourceManual,
	}, rows)
}

func (s *Service) submit(input submission, rows []draftRow) (*SubmitResult, error) {
	if !input.sourceDeclared {
		return nil, supplycontract.ErrDeclarationRequired
	}
	if len(rows) == 0 {
		return nil, supplycontract.ErrBatchEmpty
	}
	if len(rows) > supplydomain.MaxBatchItems {
		return nil, supplycontract.ErrBatchTooLarge
	}
	spec, accountType, err := s.openSpec(input.specID)
	if err != nil {
		return nil, err
	}
	supplier, err := s.supplierByID(input.supplierID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	items, rowErrors, err := s.buildItems(*accountType, supplier.IsSelf(), rows, now)
	if err != nil {
		return nil, err
	}
	if len(rowErrors) > 0 {
		return &SubmitResult{Errors: rowErrors}, nil
	}

	batch := &supplydomain.Batch{
		SupplierID: input.supplierID, SpecID: spec.ID, ProductID: spec.ProductID, SKUID: spec.SKUID,
		Source: input.source, ItemCount: len(items), SourceDeclaredAt: now,
	}
	if input.adminID > 0 {
		batch.CreatedByAdminID = &input.adminID
	}
	err = s.store.WithinTransaction(func(tx supplycontract.Store) error {
		active, err := tx.LockActiveSupplier(input.supplierID)
		if err != nil {
			return err
		}
		if !active {
			return supplycontract.ErrSupplierDisabled
		}
		if rowErrors, err = findConflicts(tx, *accountType, input.supplierID, rows, items); err != nil {
			return err
		}
		if len(rowErrors) > 0 {
			return errRejectedRows
		}
		return createBatch(tx, *accountType, batch, items)
	})
	if errors.Is(err, supplycontract.ErrDuplicate) {
		// 检查之后被并发提交抢先占用：事务已回滚，重新定位是哪一行。
		if rowErrors, err = findConflicts(s.store, *accountType, input.supplierID, rows, items); err == nil && len(rowErrors) == 0 {
			err = supplycontract.ErrDuplicate
		} else if err == nil {
			err = errRejectedRows
		}
	}
	if errors.Is(err, errRejectedRows) {
		return &SubmitResult{Errors: rowErrors}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("submit supply batch: %w", err)
	}
	return &SubmitResult{Batch: batch}, nil
}

func createBatch(tx supplycontract.Store, accountType supplydomain.AccountType, batch *supplydomain.Batch, items []supplydomain.Item) error {
	if err := tx.CreateBatch(batch); err != nil {
		return err
	}
	claims := make([]supplydomain.Claim, 0, 2*len(items))
	for i := range items {
		item := items[i]
		item.BatchID, item.SupplierID = batch.ID, batch.SupplierID
		item.ProductID, item.SKUID = batch.ProductID, batch.SKUID
		if err := tx.CreateItem(&item); err != nil {
			return err
		}
		claims = append(claims, claimsOf(accountType, item)...)
	}
	return tx.CreateClaims(claims)
}

// buildItems 做不需要查库的检查：格式、价格、凭证是否填写，以及本次提交内部的重复。
func (s *Service) buildItems(accountType supplydomain.AccountType, isSelf bool, rows []draftRow, now time.Time) ([]supplydomain.Item, []RowError, error) {
	items := make([]supplydomain.Item, 0, len(rows))
	var rowErrors []RowError
	seenHashes := make(map[string]struct{}, 2*len(rows))
	seenProofs := make(map[uint]struct{}, len(rows))
	for _, row := range rows {
		report := func(field, code string) {
			rowErrors = append(rowErrors, RowError{Row: row.row, Field: field, Code: code})
		}
		values, fieldErrors := accountType.Normalize(row.input.Values, now)
		for _, fieldError := range fieldErrors {
			report(fieldError.Field, fieldError.Code)
		}
		price, ok := parsePrice(row.input.SupplyPrice, isSelf)
		if !ok {
			report(supplydomain.InputSupplyPrice, supplydomain.FieldErrInvalidPrice)
		}
		_, proofSeen := seenProofs[row.input.PaymentProofID]
		switch {
		case row.proofError != "":
			report(supplydomain.InputPaymentProof, row.proofError)
		case row.input.PaymentProofID == 0:
			report(supplydomain.InputPaymentProof, supplydomain.FieldErrProofRequired)
		case proofSeen:
			report(supplydomain.InputPaymentProof, supplydomain.FieldErrProofReused)
		}
		seenProofs[row.input.PaymentProofID] = struct{}{}

		item := supplydomain.Item{
			AccountTypeID: accountType.ID, Status: supplydomain.ItemStatusPending, Revision: 1,
			SupplyPrice: price, PaymentProofID: row.input.PaymentProofID,
		}
		item, err := s.withCredentials(item, accountType, values)
		if err != nil {
			return nil, nil, err
		}
		for _, identity := range identities(accountType, item, values) {
			if _, duplicated := seenHashes[identity.claim.Hash]; duplicated {
				report(identity.field, supplydomain.FieldErrDuplicate)
			}
			seenHashes[identity.claim.Hash] = struct{}{}
		}
		items = append(items, item)
	}
	return items, rowErrors, nil
}

// withCredentials 返回写入了密文、打码快照、去重哈希与到期日的新副本。
func (s *Service) withCredentials(item supplydomain.Item, accountType supplydomain.AccountType, values map[string]string) (supplydomain.Item, error) {
	ciphertext, err := s.vault.sealCredentials(values)
	if err != nil {
		return supplydomain.Item{}, err
	}
	item.CredentialCipher = ciphertext
	item.MaskedFields = accountType.Mask(values)
	item.LoginAccountHash = s.vault.loginHash(accountType.Code, accountType.ValueByRole(values, supplydomain.FieldRoleLoginAccount))
	item.PrimaryEmailHash = s.vault.emailHash(accountType.ValueByRole(values, supplydomain.FieldRolePrimaryEmail))
	if expiry := roleDate(accountType, values, supplydomain.FieldRoleSubscriptionExpiry); expiry != nil {
		item.SubscriptionExpiresAt = *expiry
	}
	item.ProxyExpiresAt = roleDate(accountType, values, supplydomain.FieldRoleProxyExpiry)
	return item, nil
}

func roleDate(accountType supplydomain.AccountType, values map[string]string, role string) *time.Time {
	date, err := time.Parse(supplydomain.DateLayout, accountType.ValueByRole(values, role))
	if err != nil {
		return nil
	}
	return &date
}

type identity struct {
	field string
	claim supplydomain.Claim
}

// identities 列出已填写的登录账号与主邮箱；没填或格式不对的字段不参与去重。
func identities(accountType supplydomain.AccountType, item supplydomain.Item, values map[string]string) []identity {
	claims := claimsOf(accountType, item)
	result := make([]identity, 0, len(claims))
	for i, field := range identityFields(accountType) {
		if values[field] != "" {
			result = append(result, identity{field: field, claim: claims[i]})
		}
	}
	return result
}

// identityFields 与 claimsOf 的顺序一致。
func identityFields(accountType supplydomain.AccountType) []string {
	return []string{
		accountType.KeyByRole(supplydomain.FieldRoleLoginAccount),
		accountType.KeyByRole(supplydomain.FieldRolePrimaryEmail),
	}
}

func claimsOf(accountType supplydomain.AccountType, item supplydomain.Item) []supplydomain.Claim {
	return []supplydomain.Claim{
		{Kind: supplydomain.ClaimKindLogin, Scope: accountType.Code, Hash: item.LoginAccountHash, ItemID: item.ID},
		{Kind: supplydomain.ClaimKindEmail, Hash: item.PrimaryEmailHash, ItemID: item.ID},
	}
}

// findConflicts 做需要查库的检查：凭证归属、凭证是否用过、账号与邮箱是否已被占用。
func findConflicts(store supplycontract.Store, accountType supplydomain.AccountType, supplierID uint, rows []draftRow, items []supplydomain.Item) ([]RowError, error) {
	proofIDs := make([]uint, 0, len(items))
	claims := make([]supplydomain.Claim, 0, 2*len(items))
	for _, item := range items {
		proofIDs = append(proofIDs, item.PaymentProofID)
		claims = append(claims, claimsOf(accountType, item)...)
	}
	owned, err := store.OwnedProofIDs(supplierID, proofIDs)
	if err != nil {
		return nil, err
	}
	used, err := store.UsedProofIDs(proofIDs)
	if err != nil {
		return nil, err
	}
	existing, err := store.ExistingClaims(claims)
	if err != nil {
		return nil, err
	}
	// 必须在读取占用之后再读禁止名单：标记违规会在同一事务里释放占用，反过来读会两边都看不到。
	hashes := make([]string, 0, len(claims))
	for _, claim := range claims {
		hashes = append(hashes, claim.Hash)
	}
	banned, err := store.BannedIdentities(hashes)
	if err != nil {
		return nil, err
	}
	claimedBy := make(map[string]uint, len(existing))
	for _, claim := range existing {
		claimedBy[claim.Hash] = claim.ItemID
	}

	var rowErrors []RowError
	fields := identityFields(accountType)
	for i, item := range items {
		for index, claim := range claimsOf(accountType, item) {
			if slices.Contains(banned, claim.Hash) {
				rowErrors = append(rowErrors, RowError{Row: rows[i].row, Field: fields[index], Code: supplydomain.FieldErrNotAccepted})
			} else if owner, claimed := claimedBy[claim.Hash]; claimed && owner != item.ID {
				rowErrors = append(rowErrors, RowError{Row: rows[i].row, Field: fields[index], Code: supplydomain.FieldErrDuplicate})
			}
		}
		if !slices.Contains(owned, item.PaymentProofID) {
			rowErrors = append(rowErrors, RowError{Row: rows[i].row, Field: supplydomain.InputPaymentProof, Code: supplydomain.FieldErrProofInvalid})
		} else if slices.Contains(used, item.PaymentProofID) {
			rowErrors = append(rowErrors, RowError{Row: rows[i].row, Field: supplydomain.InputPaymentProof, Code: supplydomain.FieldErrProofReused})
		}
	}
	return rowErrors, nil
}

// parsePrice 解析供货价；自营不产生应结，允许填 0。
func parsePrice(raw string, allowZero bool) (money.Amount, bool) {
	value := strings.TrimSpace(raw)
	if !pricePattern.MatchString(value) {
		return money.Amount{}, false
	}
	price, err := decimal.NewFromString(value)
	if err != nil || (price.IsZero() && !allowZero) {
		return money.Amount{}, false
	}
	return money.FromDecimal(price), true
}
