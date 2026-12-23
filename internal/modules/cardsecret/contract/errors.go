package contract

import "errors"

var (
	// ErrAccountSKU 表示目标 SKU 由成品号独占，不能放入普通卡密。
	ErrAccountSKU = errors.New("card secret: sku is reserved for supplied accounts")
	// ErrAccountManaged 表示操作对象包含成品号行，只能在供货管理里处理。
	ErrAccountManaged = errors.New("card secret: supplied accounts cannot be changed here")
)
