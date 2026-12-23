package integrationtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
	zovocardgormstore "github.com/dujiao-next/internal/modules/zovocard/infrastructure/gormstore"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// created_at 按 UTC 写入，窗口起点带服务器本地偏移；SQLite 按文本比较，两者必须归一，否则会少算并超发。
func TestIssuedSumsIgnoreServerTimezone(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		assertIssueWindow(t, sqlite.Open(filepath.Join(t.TempDir(), "zovocard.db")))
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN not set")
		}
		admin := openDB(t, postgres.Open(dsn))
		schema := fmt.Sprintf("zovocard_test_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
		t.Cleanup(func() {
			if err := admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
				t.Errorf("drop schema: %v", err)
			}
		})
		assertIssueWindow(t, postgres.Open(dsn+" search_path="+schema))
	})
}

func assertIssueWindow(t *testing.T, dialector gorm.Dialector) {
	db := openDB(t, dialector)
	if err := db.AutoMigrate(&zovocarddomain.Job{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	for age, requested := range map[time.Duration]int{time.Hour: 1, 23 * time.Hour: 10, 25 * time.Hour: 100} {
		job := &zovocarddomain.Job{
			BindingID: 1, ProductID: 1, Plan: "plus", Requested: requested, CreatedAt: now.Add(-age),
			Kind: zovocarddomain.JobKindIssue, Trigger: zovocarddomain.JobTriggerAuto, Status: zovocarddomain.JobStatusSucceeded,
		}
		if err := db.Create(job).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
	}
	for _, offsetHours := range []int{0, 8, -8} {
		zone := time.FixedZone(fmt.Sprintf("UTC%+d", offsetHours), offsetHours*60*60)
		since := now.In(zone).Add(-24 * time.Hour)
		got, err := zovocardgormstore.NewJobStore(db).SumIssueRequestedSince(1, since)
		if err != nil {
			t.Fatalf("sum: %v", err)
		}
		if got != 11 {
			t.Errorf("%s: issued in 24h = %d, want 11", zone, got)
		}
		byPlan, err := zovocardgormstore.NewJobStore(db).SumIssueRequestedByPlanSince(since)
		if err != nil {
			t.Fatalf("sum by plan: %v", err)
		}
		if byPlan["plus"] != 11 {
			t.Errorf("%s: issued by plan = %v, want plus=11", zone, byPlan)
		}
	}
}

func openDB(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}
