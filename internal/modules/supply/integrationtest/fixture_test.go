package integrationtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/app/httpserver"
	"github.com/dujiao-next/internal/bootstrap/database/migrations"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	admindomain "github.com/dujiao-next/internal/modules/identity/admin/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// proofMarker 夹在测试凭证里，用来确认凭证内容没有以明文落库。
const proofMarker = "PROOF-PLAINTEXT-MARKER"

// mainHost 是主站域名；分销子站测试使用其他域名。
const mainHost = "main.example.test"

// salePrice 是测试商品的售价，与供货价不同，用来确认供应商看不到售价。
const salePrice = 777

type fixture struct {
	db      *gorm.DB
	c       *container.Container
	handler http.Handler
	product productdomain.Product
	sku     productdomain.ProductSKU
	specID  uint
	proofNo atomic.Int64
}

// forEachDatabase 总是跑 SQLite；设置 TEST_POSTGRES_DSN 时在独立 schema 里再跑一遍 PostgreSQL。
func forEachDatabase(t *testing.T, run func(t *testing.T, f *fixture)) {
	t.Run("sqlite", func(t *testing.T) {
		run(t, newFixture(t, "sqlite", filepath.Join(t.TempDir(), "supply.db"), 1))
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN not set")
		}
		schema := fmt.Sprintf("supply_test_%d", time.Now().UnixNano())
		require.NoError(t, gormdb.InitDB("postgres", dsn, gormdb.DBPoolConfig{MaxOpenConns: 2}, "release"))
		admin := gormdb.DB
		require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() {
			require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
			closeDB(t, admin)
		})
		run(t, newFixture(t, "postgres", dsn+" search_path="+schema, 10))
	})
}

func newFixture(t *testing.T, driver, dsn string, maxOpenConns int) *fixture {
	t.Helper()
	originalDB, originalLog := gormdb.DB, logger.L
	logger.L = zap.NewNop()
	require.NoError(t, gormdb.InitDB(driver, dsn, gormdb.DBPoolConfig{MaxOpenConns: maxOpenConns, MaxIdleConns: maxOpenConns}, "release"))
	db := gormdb.DB
	t.Cleanup(func() {
		closeDB(t, db)
		gormdb.DB, logger.L = originalDB, originalLog
	})
	require.NoError(t, migrations.AutoMigrate())

	cfg := &config.Config{}
	cfg.App.SecretKey = "fixture-app-secret"
	cfg.JWT = config.JWTConfig{SecretKey: "fixture-admin-jwt", ExpireHours: 1}
	cfg.UserJWT = config.JWTConfig{SecretKey: "fixture-user-jwt", ExpireHours: 1}
	cfg.Web.AdminPath = "/admin"
	cfg.Reseller = config.ResellerConfig{Enabled: true, MainHosts: []string{mainHost}}
	c, err := container.NewContainer(cfg)
	require.NoError(t, err)
	useInMemoryOrderQueue(c)
	f := &fixture{db: db, c: c, handler: httpserver.SetupRouter(cfg, c)}

	category := categorydomain.Category{Slug: "accounts", NameJSON: jsonmap.JSON{"zh-CN": "成品号"}, IsActive: true}
	require.NoError(t, db.Create(&category).Error)
	f.product = productdomain.Product{
		CategoryID: category.ID, Slug: "claude-account", TitleJSON: jsonmap.JSON{"zh-CN": "Claude 成品号"},
		PriceAmount: money.FromDecimal(decimal.NewFromInt(salePrice)), FulfillmentType: constants.FulfillmentTypeAuto, IsActive: true,
		PurchaseType: constants.ProductPurchaseGuest,
	}
	require.NoError(t, db.Create(&f.product).Error)
	f.sku = productdomain.ProductSKU{
		ProductID: f.product.ID, SKUCode: "INTERNAL-CODE", SpecValuesJSON: jsonmap.JSON{"zh-CN": "Pro 月付"},
		PriceAmount: money.FromDecimal(decimal.NewFromInt(salePrice)), IsActive: true,
	}
	require.NoError(t, db.Create(&f.sku).Error)

	created := f.call(t, f.superAdmin(t, "root"), http.MethodPost, "/admin/supply/specs", map[string]any{
		"product_id": f.product.ID, "sku_id": f.sku.ID, "account_type_code": "claude", "enabled": true,
	}).ok(t)
	f.specID = uint(created["id"].(float64))
	return f
}

func closeDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
}

func (f *fixture) superAdmin(t *testing.T, username string) string {
	return f.admin(t, username, true)
}

// admin 创建管理员并返回登录令牌；roles 只对非超级管理员有意义。
func (f *fixture) admin(t *testing.T, username string, super bool, roles ...string) string {
	t.Helper()
	admin := admindomain.Admin{Username: username, PasswordHash: "unused", IsSuper: super}
	require.NoError(t, f.db.Create(&admin).Error)
	if len(roles) > 0 {
		require.NoError(t, f.c.AuthzService.SetAdminRoles(admin.ID, roles))
	}
	token, _, err := f.c.AuthService.GenerateJWT(&admin)
	require.NoError(t, err)
	return token
}

func (f *fixture) user(t *testing.T, email string) string {
	t.Helper()
	user := userdomain.User{Email: email, PasswordHash: "unused", Status: constants.UserStatusActive}
	require.NoError(t, f.db.Create(&user).Error)
	token, _, err := f.c.UserAuthService.GenerateUserJWT(&user, 1)
	require.NoError(t, err)
	return token
}

type supplierLogin struct {
	id    uint
	token string
}

// supplier 注册前台用户，再由后台开通供应商。
func (f *fixture) supplier(t *testing.T, adminToken, name string) supplierLogin {
	t.Helper()
	email := name + "@supplier.example.com"
	token := f.user(t, email)
	created := f.call(t, adminToken, http.MethodPost, "/admin/supply/suppliers", map[string]any{"user_email": email, "name": name}).ok(t)
	return supplierLogin{id: uint(created["id"].(float64)), token: token}
}

type reply struct {
	StatusCode int             `json:"status_code"`
	Msg        string          `json:"msg"`
	Data       json.RawMessage `json:"data"`
	raw        string
	http       *httptest.ResponseRecorder
}

func (r reply) ok(t *testing.T) map[string]any {
	t.Helper()
	require.Equal(t, 0, r.StatusCode, r.raw)
	var data map[string]any
	require.NoError(t, json.Unmarshal(r.Data, &data), r.raw)
	return data
}

func (r reply) list(t *testing.T) []map[string]any {
	t.Helper()
	require.Equal(t, 0, r.StatusCode, r.raw)
	var data []map[string]any
	require.NoError(t, json.Unmarshal(r.Data, &data), r.raw)
	return data
}

type rowError struct {
	Row     int    `json:"row"`
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (r reply) submitted(t *testing.T) (uint, []rowError) {
	t.Helper()
	require.Equal(t, 0, r.StatusCode, r.raw)
	var data struct {
		BatchID uint       `json:"batch_id"`
		Errors  []rowError `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(r.Data, &data), r.raw)
	return data.BatchID, data.Errors
}

func (f *fixture) call(t *testing.T, token, method, path string, body any) reply {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		require.NoError(t, err)
	}
	return f.send(token, method, path, "application/json", payload)
}

func (f *fixture) send(token, method, path, contentType string, payload []byte) reply {
	request := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(payload))
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+token)
	return f.do(request)
}

func (f *fixture) do(request *http.Request) reply {
	if request.Host == "example.com" {
		request.Host = mainHost
	}
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	result := reply{raw: recorder.Body.String(), http: recorder}
	_ = json.Unmarshal(recorder.Body.Bytes(), &result)
	return result
}

// proof 上传一张内容各不相同的虚构付款凭证。prefix 是 /supplier 或 /admin/supply。
func (f *fixture) proof(t *testing.T, token, prefix string) uint {
	t.Helper()
	content := fmt.Sprintf("\x89PNG\r\n\x1a\n%s-%d", proofMarker, f.proofNo.Add(1))
	body, contentType := multipartBody(t, nil, "proof.png", []byte(content))
	created := f.send(token, http.MethodPost, prefix+"/payment-proofs", contentType, body).ok(t)
	return uint(created["id"].(float64))
}

func multipartBody(t *testing.T, fields map[string]string, filename string, content []byte) ([]byte, string) {
	t.Helper()
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	for key, value := range fields {
		require.NoError(t, writer.WriteField(key, value))
	}
	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buffer.Bytes(), writer.FormDataContentType()
}

// credentials 返回一组虚构凭据；name 区分不同的号。
func credentials(name string) map[string]string {
	return map[string]string{
		"login_account":           name + "-login@example.com",
		"primary_email":           name + "-mail@example.com",
		"primary_email_password":  name + "-Secret-Pa55",
		"primary_email_url":       "https://webmail.example.com/" + name,
		"subscription_expires_at": time.Now().UTC().AddDate(0, 2, 0).Format("2006-01-02"),
		"full_name":               name + " Fictional",
		"auxiliary_email":         name + "-aux@example.net",
		"auxiliary_email_url":     "https://aux.example.net/" + name,
		"verification_code_url":   "https://code.example.org/" + name + "?token=code-token",
		"proxy":                   "203.0.113.7:1080:" + name + ":proxy-Pa55",
		"proxy_expires_at":        time.Now().UTC().AddDate(0, 1, 0).Format("2006-01-02"),
	}
}

func (f *fixture) submitBody(proofID uint, values map[string]string) map[string]any {
	return map[string]any{"spec_id": f.specID, "source_declared": true, "items": []map[string]any{
		{"values": values, "supply_price": "12.50", "payment_proof_id": proofID},
	}}
}

// submitted 让供应商提交一个号并返回它的列表视图。
func (f *fixture) submitted(t *testing.T, supplier supplierLogin, name string) map[string]any {
	t.Helper()
	batchID, rowErrors := f.call(t, supplier.token, http.MethodPost, "/supplier/batches",
		f.submitBody(f.proof(t, supplier.token, "/supplier"), credentials(name))).submitted(t)
	require.Empty(t, rowErrors)
	items := f.call(t, supplier.token, http.MethodGet, "/supplier/items?batch_id="+strconv.Itoa(int(batchID)), nil).list(t)
	require.Len(t, items, 1)
	return items[0]
}

func itemPath(prefix string, item map[string]any, action string) string {
	return fmt.Sprintf("%s/items/%.0f%s", prefix, item["id"], action)
}

func approval(item map[string]any) map[string]any {
	return map[string]any{
		"revision": item["revision"], "supply_price": item["supply_price"],
		"handover_checks": []string{"primary_email", "auxiliary_email", "forwarding_aliases"},
	}
}

func (f *fixture) count(t *testing.T, table string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, f.db.Table(table).Count(&count).Error)
	return count
}

func (f *fixture) migrate() error {
	original := gormdb.DB
	gormdb.DB = f.db
	defer func() { gormdb.DB = original }()
	return migrations.AutoMigrate()
}

// requireNoSalePrice 逐个字段检查响应：供货价以外不能有价格字段，任何字段的值也不能等于售价。
// 按值比较而不是搜索整段文本，时间戳里碰巧出现的数字不会误报。
func requireNoSalePrice(t *testing.T, raw string) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var body any
	require.NoError(t, decoder.Decode(&body), raw)
	require.Empty(t, salePriceFields("", body), raw)
}

func salePriceFields(path string, value any) []string {
	var found []string
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if strings.Contains(key, "price") && key != "supply_price" {
				found = append(found, path+"."+key)
			}
			found = append(found, salePriceFields(path+"."+key, child)...)
		}
	case []any:
		for i, child := range typed {
			found = append(found, salePriceFields(fmt.Sprintf("%s[%d]", path, i), child)...)
		}
	case string, json.Number, float64:
		if amount, err := decimal.NewFromString(fmt.Sprint(typed)); err == nil && amount.Equal(decimal.NewFromInt(salePrice)) {
			found = append(found, path)
		}
	}
	return found
}
