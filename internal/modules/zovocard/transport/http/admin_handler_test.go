package zovocardhttp

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/i18n"
	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
	zovocarddomain "github.com/dujiao-next/internal/modules/zovocard/domain"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

func decodeRespondError(t *testing.T, locale string, err error) response.Response {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("PUT", "/api/v1/admin/zovocard/bindings/1", nil)
	c.Request.Header.Set("X-Lang", locale)
	respondError(c, err)

	var body response.Response
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &body); decodeErr != nil {
		t.Fatalf("decode response %s: %v", recorder.Body.String(), decodeErr)
	}
	return body
}

func TestRespondErrorBindingValidationRules(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name     string
		cause    error
		key      string
		contains []string
	}{
		{"plan_required", zovocarddomain.ErrBindingPlanRequired, "error.zovocard_binding_plan_required", nil},
		{"country_invalid", zovocarddomain.ErrBindingCountryInvalid, "error.zovocard_binding_country_invalid", []string{"2"}},
		{"threshold_range", zovocarddomain.ErrBindingThresholdRange, "error.zovocard_binding_threshold_range", []string{"0"}},
		{"target_range", zovocarddomain.ErrBindingTargetRange, "error.zovocard_binding_target_range", []string{"1", "2000"}},
		{"max_per_run_range", zovocarddomain.ErrBindingMaxPerRunRange, "error.zovocard_binding_max_per_run_range", []string{"1", "200"}},
		{"daily_limit_range", zovocarddomain.ErrBindingDailyLimitRange, "error.zovocard_binding_daily_limit_range", []string{"24", "1"}},
	}

	locales := []string{i18n.LocaleZH, i18n.LocaleTW, i18n.LocaleEN}
	for _, locale := range locales {
		t.Run(locale, func(t *testing.T) {
			generic := i18n.T(locale, "error.zovocard_binding_invalid")
			bare := decodeRespondError(t, locale, zovocardcontract.ErrBindingInvalid)
			if bare.StatusCode != response.CodeBadRequest || bare.Msg != generic {
				t.Fatalf("bare ErrBindingInvalid: got status=%d msg=%q, want status=%d msg=%q",
					bare.StatusCode, bare.Msg, response.CodeBadRequest, generic)
			}

			notFound := decodeRespondError(t, locale, zovocardcontract.ErrBindingNotFound)
			if notFound.StatusCode != response.CodeNotFound || notFound.Msg != i18n.T(locale, "error.zovocard_binding_not_found") {
				t.Fatalf("ErrBindingNotFound: got status=%d msg=%q", notFound.StatusCode, notFound.Msg)
			}

			seen := make(map[string]string, len(cases))
			for _, tc := range cases {
				err := errors.Join(zovocardcontract.ErrBindingInvalid, tc.cause)
				got := decodeRespondError(t, locale, err)
				wantMsg := i18n.T(locale, tc.key)

				if got.StatusCode != response.CodeBadRequest {
					t.Fatalf("%s: got status=%d, want %d", tc.name, got.StatusCode, response.CodeBadRequest)
				}
				if got.Msg == "" || got.Msg == generic || strings.HasPrefix(got.Msg, "error.") {
					t.Fatalf("%s: got msg=%q, must be specific localized message (generic=%q)", tc.name, got.Msg, generic)
				}
				if got.Msg != wantMsg {
					t.Fatalf("%s: got msg=%q, want %q", tc.name, got.Msg, wantMsg)
				}
				for _, token := range tc.contains {
					if !strings.Contains(got.Msg, token) {
						t.Fatalf("%s: got msg=%q, expected to contain %q", tc.name, got.Msg, token)
					}
				}
				if locale != i18n.LocaleZH {
					zhMsg := decodeRespondError(t, i18n.LocaleZH, err).Msg
					if got.Msg == zhMsg {
						t.Fatalf("%s: locale %s msg=%q falls back to zh-CN", tc.name, locale, got.Msg)
					}
				}
				if prev, dup := seen[got.Msg]; dup {
					t.Fatalf("%s and %s share msg %q", prev, tc.name, got.Msg)
				}
				seen[got.Msg] = tc.name
			}
		})
	}
}
