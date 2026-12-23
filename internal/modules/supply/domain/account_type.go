package domain

import (
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// 字段类型决定格式检查方式。
const (
	FieldTypeText     = "text"
	FieldTypeEmail    = "email"
	FieldTypePassword = "password"
	FieldTypeURL      = "url"
	FieldTypeProxy    = "proxy"
	FieldTypeDate     = "date"
)

// 字段角色把模板字段对应到成品号的公共列；没有角色的字段是平台差异字段。
const (
	FieldRoleLoginAccount       = "login_account"
	FieldRolePrimaryEmail       = "primary_email"
	FieldRoleSubscriptionExpiry = "subscription_expires_at"
	FieldRoleProxyExpiry        = "proxy_expires_at"
)

// 打码方式。MaskNone 只允许用在不含凭据的字段上。
const (
	MaskNone  = "none"
	MaskFull  = "full"
	MaskText  = "text"
	MaskEmail = "email"
	MaskURL   = "url"
)

const (
	maskPlaceholder = "******"
	// DateLayout 是日期字段归一化后的格式。
	DateLayout = "2006-01-02"
)

// 字段错误码；文案由 transport 按语言生成。错误码与字段键都不含供应商填写的内容。
const (
	FieldErrRequired     = "required"
	FieldErrTooLong      = "too_long"
	FieldErrInvalidText  = "invalid_text"
	FieldErrInvalidEmail = "invalid_email"
	FieldErrInvalidURL   = "invalid_url"
	FieldErrInvalidProxy = "invalid_proxy"
	FieldErrInvalidDate  = "invalid_date"
	FieldErrExpired      = "expired"
	FieldErrUnknownField = "unknown_field"
	FieldErrDuplicate    = "duplicate"
	// FieldErrNotAccepted 用于因违规被永久禁止的登录账号或主邮箱；代码与文案都不说明原因。
	FieldErrNotAccepted    = "not_accepted"
	FieldErrInvalidPrice   = "invalid_price"
	FieldErrProofRequired  = "proof_required"
	FieldErrProofInvalid   = "proof_invalid"
	FieldErrProofReused    = "proof_reused"
	FieldErrMissingColumn  = "missing_column"
	FieldErrRepeatedColumn = "repeated_column"
	FieldErrMalformedRow   = "malformed_row"
)

// 不属于字段模板、但每个号都要填的输入。
const (
	InputSupplyPrice  = "supply_price"
	InputPaymentProof = "payment_proof"
)

// Field 描述一个录入字段；表单、导入表头、格式检查和打码都由它驱动。
type Field struct {
	Key          string            `json:"key"`
	Type         string            `json:"type"`
	Role         string            `json:"role,omitempty"`
	Required     bool              `json:"required"`
	RequiredWith string            `json:"required_with,omitempty"`
	MaxLength    int               `json:"max_length"`
	Mask         string            `json:"mask"`
	Labels       map[string]string `json:"labels"`
}

// AccountType 是一个账号类型的某一版字段模板。版本发布后不再修改，成品号引用录入时的那一版。
type AccountType struct {
	ID        uint              `gorm:"primarykey" json:"id"`
	Code      string            `gorm:"type:varchar(32);not null;uniqueIndex:idx_account_type_version" json:"code"`
	Version   int               `gorm:"not null;uniqueIndex:idx_account_type_version" json:"version"`
	Name      map[string]string `gorm:"type:text;not null;serializer:json" json:"name"`
	Fields    []Field           `gorm:"type:text;not null;serializer:json" json:"fields"`
	CreatedAt time.Time         `json:"created_at"`
}

func (AccountType) TableName() string { return "account_types" }

// FieldError 指出哪个字段有什么问题，不携带字段内容。
type FieldError struct {
	Field string
	Code  string
}

// Normalize 按模板归一化并检查一组字段值，返回可入库的新值与全部错误。
func (t AccountType) Normalize(values map[string]string, now time.Time) (map[string]string, []FieldError) {
	normalized := make(map[string]string, len(t.Fields))
	var fieldErrors []FieldError
	known := make(map[string]struct{}, len(t.Fields))
	for _, field := range t.Fields {
		known[field.Key] = struct{}{}
		value, code := field.normalize(values[field.Key], now)
		if code != "" {
			fieldErrors = append(fieldErrors, FieldError{Field: field.Key, Code: code})
			continue
		}
		if value != "" {
			normalized[field.Key] = value
			continue
		}
		requiredByOther := field.RequiredWith != "" && strings.TrimSpace(values[field.RequiredWith]) != ""
		if field.Required || requiredByOther {
			fieldErrors = append(fieldErrors, FieldError{Field: field.Key, Code: FieldErrRequired})
		}
	}
	for key := range values {
		if _, ok := known[key]; !ok {
			fieldErrors = append(fieldErrors, FieldError{Code: FieldErrUnknownField})
			break
		}
	}
	return normalized, fieldErrors
}

// Mask 返回可以落库和展示的打码快照。
func (t AccountType) Mask(values map[string]string) map[string]string {
	masked := make(map[string]string, len(values))
	for _, field := range t.Fields {
		if value := values[field.Key]; value != "" {
			masked[field.Key] = maskValue(field.Mask, value)
		}
	}
	return masked
}

// ValueByRole 取某个公共列对应的字段值；模板没有该角色或未填写时返回空串。
func (t AccountType) ValueByRole(values map[string]string, role string) string {
	return values[t.KeyByRole(role)]
}

// KeyByRole 返回承担某个角色的字段键。
func (t AccountType) KeyByRole(role string) string {
	for _, field := range t.Fields {
		if field.Role == role {
			return field.Key
		}
	}
	return ""
}

func (f Field) normalize(raw string, now time.Time) (string, string) {
	value := raw
	if f.Type != FieldTypePassword {
		value = strings.TrimSpace(raw)
	}
	if strings.TrimSpace(value) == "" {
		return "", ""
	}
	if f.MaxLength > 0 && utf8.RuneCountInString(value) > f.MaxLength {
		return "", FieldErrTooLong
	}
	if !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n\x00") {
		return "", FieldErrInvalidText
	}
	switch f.Type {
	case FieldTypeEmail:
		if !isEmail(value) {
			return "", FieldErrInvalidEmail
		}
	case FieldTypeURL:
		if !isHTTPURL(value) {
			return "", FieldErrInvalidURL
		}
	case FieldTypeProxy:
		if !isProxy(value) {
			return "", FieldErrInvalidProxy
		}
	case FieldTypeDate:
		date, ok := parseDate(value)
		if !ok {
			return "", FieldErrInvalidDate
		}
		if !date.After(now.UTC()) {
			return "", FieldErrExpired
		}
		return date.Format(DateLayout), ""
	}
	return value, ""
}

// CanonicalIdentity 统一登录账号与邮箱的大小写和首尾空格，供去重哈希使用。
func CanonicalIdentity(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// parseDate 接受表格软件常见的 2027-01-31、2027-1-31、2027/1/31。
func parseDate(value string) (time.Time, bool) {
	date, err := time.Parse("2006-1-2", strings.ReplaceAll(value, "/", "-"))
	return date, err == nil
}

func isEmail(value string) bool {
	address, err := mail.ParseAddress(value)
	if err != nil || address.Address != value {
		return false
	}
	domain := value[strings.LastIndex(value, "@")+1:]
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

func isHTTPURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != ""
}

var proxyHostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

// isProxy 接受带协议的 URL，或 host:port、host:port:user:password。
func isProxy(value string) bool {
	host, port := "", ""
	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil {
			return false
		}
		switch parsed.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return false
		}
		host, port = parsed.Hostname(), parsed.Port()
	} else {
		parts := strings.SplitN(value, ":", 4)
		if len(parts) != 2 && len(parts) != 4 {
			return false
		}
		host, port = parts[0], parts[1]
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return false
	}
	return net.ParseIP(host) != nil || proxyHostPattern.MatchString(host)
}

func maskValue(mode, value string) string {
	switch mode {
	case MaskNone:
		return value
	case MaskText:
		return firstRune(value) + maskPlaceholder
	case MaskEmail:
		at := strings.LastIndex(value, "@")
		if at < 0 {
			return maskPlaceholder
		}
		return firstRune(value[:at]) + maskPlaceholder + value[at:]
	case MaskURL:
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host == "" {
			return maskPlaceholder
		}
		return parsed.Scheme + "://" + firstRune(parsed.Hostname()) + maskPlaceholder
	default:
		return maskPlaceholder
	}
}

func firstRune(value string) string {
	r, size := utf8.DecodeRuneInString(value)
	if size == 0 || r == utf8.RuneError {
		return ""
	}
	return string(r)
}
