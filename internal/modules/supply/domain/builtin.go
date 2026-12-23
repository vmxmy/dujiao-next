package domain

// AccountTypeClaude 是第一期唯一启用的账号类型。
const AccountTypeClaude = "claude"

// BuiltinAccountTypes 是启动时写入的字段模板。已发布的版本不能改内容，调整字段时递增 Version 追加一版。
func BuiltinAccountTypes() []AccountType {
	return []AccountType{{
		Code:    AccountTypeClaude,
		Version: 1,
		Name:    map[string]string{"zh-CN": "Claude", "zh-TW": "Claude", "en-US": "Claude"},
		Fields: []Field{
			{
				Key: "login_account", Type: FieldTypeEmail, Role: FieldRoleLoginAccount, Required: true, MaxLength: 254, Mask: MaskEmail,
				Labels: map[string]string{"zh-CN": "登录账号", "zh-TW": "登入帳號", "en-US": "Login account"},
			},
			{
				Key: "primary_email", Type: FieldTypeEmail, Role: FieldRolePrimaryEmail, Required: true, MaxLength: 254, Mask: MaskEmail,
				Labels: map[string]string{"zh-CN": "主邮箱", "zh-TW": "主信箱", "en-US": "Primary email"},
			},
			{
				Key: "primary_email_password", Type: FieldTypePassword, Required: true, MaxLength: 256, Mask: MaskFull,
				Labels: map[string]string{"zh-CN": "主邮箱密码", "zh-TW": "主信箱密碼", "en-US": "Primary email password"},
			},
			{
				Key: "primary_email_url", Type: FieldTypeURL, Required: true, MaxLength: 500, Mask: MaskURL,
				Labels: map[string]string{"zh-CN": "主邮箱登录地址", "zh-TW": "主信箱登入網址", "en-US": "Primary email sign-in URL"},
			},
			{
				Key: "subscription_expires_at", Type: FieldTypeDate, Role: FieldRoleSubscriptionExpiry, Required: true, MaxLength: 10, Mask: MaskNone,
				Labels: map[string]string{"zh-CN": "订阅到期日", "zh-TW": "訂閱到期日", "en-US": "Subscription expiry date"},
			},
			{
				Key: "full_name", Type: FieldTypeText, MaxLength: 100, Mask: MaskText,
				Labels: map[string]string{"zh-CN": "姓名", "zh-TW": "姓名", "en-US": "Full name"},
			},
			{
				Key: "auxiliary_email", Type: FieldTypeEmail, MaxLength: 254, Mask: MaskEmail,
				Labels: map[string]string{"zh-CN": "辅助邮箱", "zh-TW": "輔助信箱", "en-US": "Auxiliary email"},
			},
			{
				Key: "auxiliary_email_url", Type: FieldTypeURL, MaxLength: 500, Mask: MaskURL,
				Labels: map[string]string{"zh-CN": "辅助邮箱登录地址", "zh-TW": "輔助信箱登入網址", "en-US": "Auxiliary email sign-in URL"},
			},
			{
				Key: "verification_code_url", Type: FieldTypeURL, MaxLength: 1000, Mask: MaskURL,
				Labels: map[string]string{"zh-CN": "取码链接", "zh-TW": "取碼連結", "en-US": "Verification code URL"},
			},
			{
				Key: "proxy", Type: FieldTypeProxy, MaxLength: 500, Mask: MaskFull,
				Labels: map[string]string{"zh-CN": "IP 代理", "zh-TW": "IP 代理", "en-US": "IP proxy"},
			},
			{
				Key: "proxy_expires_at", Type: FieldTypeDate, Role: FieldRoleProxyExpiry, RequiredWith: "proxy", MaxLength: 10, Mask: MaskNone,
				Labels: map[string]string{"zh-CN": "代理到期日", "zh-TW": "代理到期日", "en-US": "Proxy expiry date"},
			},
		},
	}}
}
