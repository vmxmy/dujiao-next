package integrationtest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/app/container"
	settingsbootstrap "github.com/dujiao-next/internal/bootstrap/settingshttp"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingstransport "github.com/dujiao-next/internal/modules/settings/transport/http"
	"github.com/dujiao-next/internal/testkit/memorysettings"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSMTPEndpointsNeverReturnStoredPassword(t *testing.T) {
	const password = "fake-smtp-password"
	gin.SetMode(gin.TestMode)
	store := memorysettings.New()
	router := func(secretKey string) *gin.Engine {
		settings := settingsapp.NewService(store).WithSecretKey(secretKey)
		smtpHandler := settingsbootstrap.NewSMTPHandler(&container.Container{SettingService: settings}, &config.Config{})
		engine := gin.New()
		engine.GET("/smtp", smtpHandler.GetSMTP)
		engine.PUT("/smtp", smtpHandler.UpdateSMTP)
		engine.POST("/smtp/test", smtpHandler.TestSMTP)
		engine.GET("/settings", settingstransport.NewAdminHandler(settings).Get)
		return engine
	}
	call := func(engine *gin.Engine, method, path, body string) string {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusOK, recorder.Code)
		return recorder.Body.String()
	}

	current := router("fake-secret")
	saved := call(current, http.MethodPut, "/smtp", `{"enabled":true,"host":"smtp.example.test","from":"a@example.test","password":"`+password+`"}`)
	ciphertext, _ := store.Values[constants.SettingKeySMTPConfig]["password_encrypted"].(string)
	require.NotEmpty(t, ciphertext)
	generic := call(current, http.MethodGet, "/settings?key="+constants.SettingKeySMTPConfig, "")
	require.Contains(t, generic, "smtp.example.test")
	for _, body := range []string{saved, call(current, http.MethodGet, "/smtp", ""), generic} {
		require.NotContains(t, body, password)
		require.NotContains(t, body, ciphertext)
	}
	require.Contains(t, saved, `"has_password":true`)

	rotated := router("another-secret")
	require.Contains(t, call(rotated, http.MethodGet, "/smtp", ""), `"password_unreadable":true`)
	require.Contains(t, call(rotated, http.MethodPost, "/smtp/test", `{"to_email":"b@example.test"}`), "无法解密")
	require.Contains(t, call(rotated, http.MethodPut, "/smtp", `{"host":"other.example.test"}`), "无法解密")
}
