package zovoclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
)

func TestDisableCDKsSendsIDsAndTrustsOnlyDisabled(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/gpt-direct/cdks/batch-disable") {
			t.Errorf("request = %s %s, want POST .../gpt-direct/cdks/batch-disable", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-API-Key") != "sk_test" || len(r.Header.Values("Idempotency-Key")) != 0 {
			t.Errorf("want X-API-Key and no Idempotency-Key, got %v", r.Header)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"disabled":[101],"failed":[{"id":102,"reason":"x"}],"disabled_count":1,"failed_count":1}}`))
	}))
	defer server.Close()
	creds := zovocardcontract.Credentials{BaseURL: server.URL, APIKey: "sk_test"}

	disabled, err := New(nil).DisableCDKs(context.Background(), creds, []int64{101, 102})
	if err != nil || !reflect.DeepEqual(disabled, []int64{101}) {
		t.Fatalf("disable: ids=%v err=%v, want [101]", disabled, err)
	}
	if want := map[string]any{"ids": []any{float64(101), float64(102)}}; !reflect.DeepEqual(gotBody, want) {
		t.Fatalf("body = %v, want %v", gotBody, want)
	}

	requests := 0
	empty := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests++ }))
	defer empty.Close()
	none, err := New(nil).DisableCDKs(context.Background(), zovocardcontract.Credentials{BaseURL: empty.URL, APIKey: "sk_test"}, nil)
	if err != nil || len(none) != 0 || requests != 0 {
		t.Fatalf("empty ids: ids=%v err=%v requests=%d, want no request", none, err, requests)
	}
}

func TestDisableCDKsClassifiesFailures(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		body          string
		wantUncertain bool
	}{
		{name: "business rejection", status: http.StatusBadRequest, body: `{"code":40001,"msg":"invalid ids"}`, wantUncertain: false},
		{name: "server error", status: http.StatusBadGateway, body: `{"code":502,"msg":"bad gateway"}`, wantUncertain: true},
		{name: "success body unreadable", status: http.StatusOK, body: `<html>`, wantUncertain: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			_, err := New(nil).DisableCDKs(context.Background(), zovocardcontract.Credentials{BaseURL: server.URL, APIKey: "sk_test"}, []int64{101})
			var providerErr *zovocardcontract.ProviderError
			if !errors.As(err, &providerErr) {
				t.Fatalf("want ProviderError, got %v", err)
			}
			if providerErr.Uncertain != tt.wantUncertain {
				t.Fatalf("uncertain = %v, want %v (err=%v)", providerErr.Uncertain, tt.wantUncertain, err)
			}
		})
	}
}
