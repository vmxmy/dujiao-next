package zovoclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	zovocardcontract "github.com/dujiao-next/internal/modules/zovocard/contract"
)

func TestIssueCDKsClassifiesFailures(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		body          string
		delay         time.Duration
		wantUncertain bool
	}{
		{name: "business rejection", status: http.StatusBadRequest, body: `{"code":40001,"msg":"insufficient balance"}`, wantUncertain: false},
		{name: "server error may have charged", status: http.StatusBadGateway, body: `{"code":502,"msg":"bad gateway"}`, wantUncertain: true},
		{name: "idempotency conflict still processing", status: http.StatusConflict, body: `{"code":409,"msg":"in progress"}`, wantUncertain: true},
		{name: "success body unreadable", status: http.StatusOK, body: `<html>`, wantUncertain: true},
		{name: "timeout", status: http.StatusOK, body: `{"code":0,"data":{"issued":[]}}`, delay: 200 * time.Millisecond, wantUncertain: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Idempotency-Key") != "key-1" || r.Header.Get("X-API-Key") != "sk_test" {
					t.Errorf("missing auth or idempotency header")
				}
				time.Sleep(tt.delay)
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			client := New(&http.Client{Timeout: 50 * time.Millisecond})
			_, err := client.IssueCDKs(context.Background(), zovocardcontract.Credentials{BaseURL: server.URL, APIKey: "sk_test"},
				zovocardcontract.IssueRequest{Plan: "plus", Count: 1}, "key-1")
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

func TestListCDKsKeepsOnlyFullCodes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"total":"2","list":[
			{"id":1,"plan":"plus","code":"ZC-ABCD","code_prefix":"ZC-ABCD","status":"unused"},
			{"id":2,"plan":"plus","code":"ZC-ABCD","full_code":"ZC-ABCD-EFGH-IJKL","code_prefix":"ZC-ABCD","status":"unused","payment_country":"ph"}]}}`))
	}))
	defer server.Close()

	page, err := New(nil).ListCDKs(context.Background(), zovocardcontract.Credentials{BaseURL: server.URL, APIKey: "sk_test"},
		zovocardcontract.ListCDKsQuery{Page: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Total != 2 || page.Items[0].Code != "" || page.Items[1].Code != "ZC-ABCD-EFGH-IJKL" || page.Items[1].PaymentCountry != "PH" {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestFindCDKLooksUpByIDWithoutStatusFilter(t *testing.T) {
	var gotQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		_, _ = w.Write([]byte(`{"code":0,"data":{"total":2,"list":[
			{"id":420,"plan":"plus","status":"unused"},
			{"id":42,"plan":"plus","status":"consumed"}]}}`))
	}))
	defer server.Close()
	creds := zovocardcontract.Credentials{BaseURL: server.URL, APIKey: "sk_test"}

	found, err := New(nil).FindCDK(context.Background(), creds, 42)
	if err != nil || found == nil || found.ID != 42 || found.Status != "consumed" {
		t.Fatalf("find 42: cdk=%+v err=%v", found, err)
	}
	if gotQuery.Get("q") != "42" || gotQuery.Has("status") {
		t.Fatalf("query = %v, want q=42 and no status filter", gotQuery)
	}

	missing, err := New(nil).FindCDK(context.Background(), creds, 7)
	if err != nil || missing != nil {
		t.Fatalf("find 7: cdk=%+v err=%v, want nil, nil", missing, err)
	}
}
