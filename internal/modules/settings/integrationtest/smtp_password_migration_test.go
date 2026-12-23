package integrationtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/bootstrap/database/migrations"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestEncryptStoredSMTPPassword(t *testing.T) {
	const (
		appSecret = "fake-app-secret"
		password  = "fake-smtp-password"
	)
	dialectors := map[string]gorm.Dialector{
		"sqlite": sqlite.Open(fmt.Sprintf("file:smtp_password_%d?mode=memory&cache=shared", time.Now().UnixNano())),
	}
	if dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")); dsn != "" {
		dialectors["postgres"] = postgres.Open(dsn)
	}
	for name, dialector := range dialectors {
		t.Run(name, func(t *testing.T) {
			var sqlLog bytes.Buffer
			db, err := gorm.Open(dialector, &gorm.Config{Logger: gormlogger.Discard})
			require.NoError(t, err)
			raw, err := db.DB()
			require.NoError(t, err)
			raw.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = raw.Close() })
			require.NoError(t, db.Migrator().DropTable(&settingsstore.SettingRecord{}))
			require.NoError(t, db.AutoMigrate(&settingsstore.SettingRecord{}))

			previous := gormdb.DB
			t.Cleanup(func() { gormdb.DB = previous })
			gormdb.DB = db.Session(&gorm.Session{Logger: gormlogger.New(log.New(&sqlLog, "", 0), gormlogger.Config{LogLevel: gormlogger.Info})})

			require.NoError(t, migrations.EncryptStoredSMTPPassword(appSecret), "没有保存过 SMTP 设置时也能启动")
			require.NoError(t, db.Create(&settingsstore.SettingRecord{Key: constants.SettingKeySMTPConfig, ValueJSON: jsonmap.JSON{
				"enabled": true, "host": "smtp.example.test", "port": 465, "username": "user", "password": password, "from": "alerts@example.test", "use_ssl": true,
			}}).Error)

			require.NoError(t, migrations.EncryptStoredSMTPPassword(appSecret))
			first := storedSMTPSetting(t, db)
			require.NotContains(t, first, password)
			require.NoError(t, migrations.EncryptStoredSMTPPassword(appSecret))
			require.Equal(t, first, storedSMTPSetting(t, db), "重复执行不得再次改写")

			service := settingsapp.NewService(settingsstore.New(gormdb.DB)).WithSecretKey(appSecret)
			setting, err := service.GetSMTPSetting(config.EmailConfig{})
			require.NoError(t, err)
			require.NoError(t, setting.PasswordError)
			require.Equal(t, password, setting.Password)
			require.Equal(t, "smtp.example.test", setting.Host)
			require.Equal(t, 465, setting.Port)
			require.True(t, setting.UseSSL)

			replacement := "fake-replacement-password"
			_, err = service.PatchSMTPSetting(config.EmailConfig{}, settingsmessaging.SMTPSettingPatch{Password: &replacement})
			require.NoError(t, err)
			require.Contains(t, sqlLog.String(), "password_encrypted", "日志必须真实捕获到写入语句")
			require.NotContains(t, sqlLog.String(), password)
			require.NotContains(t, sqlLog.String(), replacement)
		})
	}
}

func storedSMTPSetting(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var record settingsstore.SettingRecord
	require.NoError(t, db.Where("key = ?", constants.SettingKeySMTPConfig).Take(&record).Error)
	encoded, err := json.Marshal(record.ValueJSON)
	require.NoError(t, err)
	return string(encoded)
}
