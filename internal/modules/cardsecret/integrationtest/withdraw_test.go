package integrationtest

import (
	"reflect"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	cardsecretgormstore "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/gormstore"
)

func TestWithdrawAvailableOnlyTouchesAvailableRows(t *testing.T) {
	db := setupCardSecretServiceTestDB(t)
	store := cardsecretgormstore.New(db)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Hour)

	zovoBatch := &cardsecretdomain.Batch{ProductID: 1, BatchNo: "ZOVO-1", Source: constants.CardSecretSourceZovoCard, TotalCount: 5}
	manualBatch := &cardsecretdomain.Batch{ProductID: 1, BatchNo: "MANUAL-1", Source: "manual", TotalCount: 1}
	for _, batch := range []*cardsecretdomain.Batch{zovoBatch, manualBatch} {
		if err := db.Create(batch).Error; err != nil {
			t.Fatalf("create batch: %v", err)
		}
	}
	orderID := uint(9)
	secrets := []cardsecretdomain.Secret{
		{ProductID: 1, BatchID: &zovoBatch.ID, Secret: "available", Status: cardsecretdomain.StatusAvailable},
		{ProductID: 1, BatchID: &zovoBatch.ID, Secret: "reserved", Status: cardsecretdomain.StatusReserved, OrderID: &orderID},
		{ProductID: 1, BatchID: &zovoBatch.ID, Secret: "used", Status: cardsecretdomain.StatusUsed, OrderID: &orderID},
		{ProductID: 1, BatchID: &zovoBatch.ID, Secret: "already-deleted", Status: cardsecretdomain.StatusAvailable, DeletedAt: &earlier},
		{ProductID: 1, BatchID: &zovoBatch.ID, Secret: "untouched", Status: cardsecretdomain.StatusAvailable},
		{ProductID: 1, BatchID: &manualBatch.ID, Secret: "manual", Status: cardsecretdomain.StatusAvailable},
	}
	if err := store.CreateBatch(secrets); err != nil {
		t.Fatalf("create secrets: %v", err)
	}
	id := func(name string) uint {
		for _, secret := range secrets {
			if secret.Secret == name {
				return secret.ID
			}
		}
		t.Fatalf("unknown secret %s", name)
		return 0
	}

	held, err := store.ListAvailableBySource(constants.CardSecretSourceZovoCard, 0, 10)
	if err != nil || !reflect.DeepEqual(idsOf(held), []uint{id("available"), id("untouched")}) {
		t.Fatalf("held before withdraw = %v err=%v", idsOf(held), err)
	}
	page, err := store.ListAvailableBySource(constants.CardSecretSourceZovoCard, id("available"), 10)
	if err != nil || !reflect.DeepEqual(idsOf(page), []uint{id("untouched")}) {
		t.Fatalf("keyset page = %v err=%v", idsOf(page), err)
	}

	localNow := now.In(time.FixedZone("UTC-8", -8*60*60))
	withdrawn, err := store.WithdrawAvailable([]uint{id("available"), id("reserved"), id("used"), id("already-deleted")}, localNow)
	if err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if !reflect.DeepEqual(withdrawn, []uint{id("available")}) {
		t.Fatalf("withdrawn = %v, want only the available row", withdrawn)
	}

	// 下游增量同步用 UTC 游标比较 updated_at，SQLite 按文本比较，下架时间带本地偏移会被漏掉。
	var changed int64
	if err := db.Model(&cardsecretdomain.Secret{}).
		Where("id = ? AND updated_at > ?", id("available"), now.Add(-time.Minute)).Count(&changed).Error; err != nil {
		t.Fatalf("count changed: %v", err)
	}
	if changed != 1 {
		t.Fatalf("withdrawn row must be visible to a UTC cursor, got %d", changed)
	}

	var rows []cardsecretdomain.Secret
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	for _, row := range rows {
		switch row.Secret {
		case "available":
			if row.DeletedAt == nil || !row.DeletedAt.Equal(now) {
				t.Fatalf("available row must be soft deleted at %v, got %v", now, row.DeletedAt)
			}
		case "already-deleted":
			if row.DeletedAt == nil || !row.DeletedAt.Equal(earlier) {
				t.Fatalf("already deleted row changed: %v", row.DeletedAt)
			}
		case "reserved":
			if row.DeletedAt != nil || row.Status != cardsecretdomain.StatusReserved || row.OrderID == nil {
				t.Fatalf("reserved row changed: %+v", row)
			}
		case "used":
			if row.DeletedAt != nil || row.Status != cardsecretdomain.StatusUsed || row.OrderID == nil {
				t.Fatalf("used row changed: %+v", row)
			}
		default:
			if row.DeletedAt != nil || row.Status != cardsecretdomain.StatusAvailable {
				t.Fatalf("%s row changed: %+v", row.Secret, row)
			}
		}
	}
	held, err = store.ListAvailableBySource(constants.CardSecretSourceZovoCard, 0, 10)
	if err != nil || !reflect.DeepEqual(idsOf(held), []uint{id("untouched")}) {
		t.Fatalf("held after withdraw = %v err=%v", idsOf(held), err)
	}
}

func idsOf(secrets []cardsecretdomain.Secret) []uint {
	ids := make([]uint, 0, len(secrets))
	for _, secret := range secrets {
		ids = append(ids, secret.ID)
	}
	return ids
}
