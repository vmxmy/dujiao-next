package settingsapp

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

type mockSettingRepo struct {
	store map[string]jsonmap.JSON
}

func newMockSettingRepo() *mockSettingRepo {
	return &mockSettingRepo{store: map[string]jsonmap.JSON{}}
}

func (m *mockSettingRepo) GetByKey(key string) (jsonmap.JSON, bool, error) {
	value, ok := m.store[key]
	if !ok {
		return nil, false, nil
	}
	return value, true, nil
}

func (m *mockSettingRepo) Upsert(key string, value jsonmap.JSON) (jsonmap.JSON, error) {
	m.store[key] = value
	return value, nil
}

func TestNormalizeSMTPSetting(t *testing.T) {
	setting := settingsmessaging.NormalizeSMTPSetting(settingsmessaging.SMTPSetting{})
	if setting.Port != 587 {
		t.Fatalf("expected default port 587, got %d", setting.Port)
	}
	if setting.VerifyCode.Length != 6 {
		t.Fatalf("expected default verify length 6, got %d", setting.VerifyCode.Length)
	}
	if setting.VerifyCode.ExpireMinutes != 10 {
		t.Fatalf("expected default expire minutes 10, got %d", setting.VerifyCode.ExpireMinutes)
	}
}

func TestValidateSMTPSetting(t *testing.T) {
	invalid := settingsmessaging.NormalizeSMTPSetting(settingsmessaging.SMTPSetting{
		Enabled: true,
		Host:    "smtp.example.com",
		From:    "notify@example.com",
		UseTLS:  true,
		UseSSL:  true,
	})
	if err := settingsmessaging.ValidateSMTPSetting(invalid); err == nil {
		t.Fatal("expected tls/ssl conflict validation error")
	}

	valid := settingsmessaging.NormalizeSMTPSetting(settingsmessaging.SMTPSetting{
		Enabled:  true,
		Host:     "smtp.example.com",
		Port:     587,
		From:     "notify@example.com",
		UseTLS:   true,
		UseSSL:   false,
		Password: "secret",
		VerifyCode: settingsmessaging.SMTPVerifyCodeSetting{
			ExpireMinutes:       10,
			SendIntervalSeconds: 60,
			MaxAttempts:         5,
			Length:              6,
		},
	})
	if err := settingsmessaging.ValidateSMTPSetting(valid); err != nil {
		t.Fatalf("expected valid smtp config, got error: %v", err)
	}
}

func TestPatchSMTPSettingKeepsPasswordWhenEmpty(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo).WithSecretKey("fake-secret-key")

	defaultCfg := config.EmailConfig{
		Enabled:  true,
		Host:     "smtp.default.com",
		Port:     587,
		Username: "default-user",
		Password: "default-secret",
		From:     "default@example.com",
		FromName: "Default",
		UseTLS:   true,
		UseSSL:   false,
		VerifyCode: config.VerifyCodeConfig{
			ExpireMinutes:       10,
			SendIntervalSeconds: 60,
			MaxAttempts:         5,
			Length:              6,
		},
	}

	updated, err := svc.PatchSMTPSetting(defaultCfg, settingsmessaging.SMTPSettingPatch{
		Host:     ptrString("smtp.custom.com"),
		Password: ptrString(""),
	})
	if err != nil {
		t.Fatalf("patch smtp setting failed: %v", err)
	}
	if updated.Password != "default-secret" {
		t.Fatalf("expected password keep default-secret, got %q", updated.Password)
	}

	saved, ok := repo.store[constants.SettingKeySMTPConfig]
	if !ok {
		t.Fatalf("smtp setting was not saved")
	}
	if strings.Contains(fmt.Sprint(saved), "default-secret") {
		t.Fatal("smtp password must not be stored in plaintext")
	}
	reloaded, err := svc.GetSMTPSetting(config.EmailConfig{})
	if err != nil || reloaded.Password != "default-secret" || reloaded.Host != "smtp.custom.com" {
		t.Fatalf("saved password must survive a patch of other fields, err=%v host=%q", err, reloaded.Host)
	}
}

func TestSMTPPasswordReadsLegacyPlaintext(t *testing.T) {
	repo := newMockSettingRepo()
	repo.store[constants.SettingKeySMTPConfig] = jsonmap.JSON{"host": "smtp.example.test", "password": "legacy-plain"}
	setting, err := NewService(repo).WithSecretKey("fake-secret-key").GetSMTPSetting(config.EmailConfig{})
	if err != nil || setting.PasswordError != nil || setting.Password != "legacy-plain" {
		t.Fatalf("legacy plaintext must stay readable before migration: %v %v", err, setting.PasswordError)
	}
}

func TestSMTPPasswordDecryptFailureIsExplicit(t *testing.T) {
	repo := newMockSettingRepo()
	original := NewService(repo).WithSecretKey("fake-secret-key")
	if _, err := original.PatchSMTPSetting(config.EmailConfig{}, settingsmessaging.SMTPSettingPatch{Password: ptrString("stored-secret")}); err != nil {
		t.Fatal(err)
	}

	rotated := NewService(repo).WithSecretKey("another-secret-key")
	setting, err := rotated.GetSMTPSetting(config.EmailConfig{Password: "yaml-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if setting.Password != "" || !errors.Is(setting.PasswordError, settingsmessaging.ErrSMTPPasswordUnreadable) {
		t.Fatalf("undecryptable password must be reported instead of used, got error %v", setting.PasswordError)
	}
	if runtime := settingsmessaging.SMTPSettingToConfig(setting); runtime.PasswordError == nil {
		t.Fatal("runtime config must carry the password error so sending is refused")
	}

	if _, err := rotated.PatchSMTPSetting(config.EmailConfig{}, settingsmessaging.SMTPSettingPatch{Host: ptrString("smtp.example.test")}); !errors.Is(err, settingsmessaging.ErrSMTPPasswordUnreadable) {
		t.Fatalf("saving without a new password must not drop the stored one silently, got %v", err)
	}
	repaired, err := rotated.PatchSMTPSetting(config.EmailConfig{}, settingsmessaging.SMTPSettingPatch{Password: ptrString("new-secret")})
	if err != nil || repaired.PasswordError != nil || repaired.Password != "new-secret" {
		t.Fatalf("entering a new password must repair the setting: %v %v", err, repaired.PasswordError)
	}
}

func TestSMTPPasswordIsNotStoredWithoutSecretKey(t *testing.T) {
	repo := newMockSettingRepo()
	if _, err := NewService(repo).PatchSMTPSetting(config.EmailConfig{}, settingsmessaging.SMTPSettingPatch{Password: ptrString("plain")}); err == nil {
		t.Fatal("saving a password without an encryption key must fail")
	}
	if len(repo.store) != 0 {
		t.Fatal("nothing may be stored when encryption fails")
	}
}

func ptrString(value string) *string {
	return &value
}
