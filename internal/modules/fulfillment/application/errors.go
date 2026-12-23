package application

import (
	"errors"

	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
)

var (
	ErrFulfillmentInvalid      = productcontract.ErrFulfillmentInvalid
	ErrFulfillmentExists       = errors.New("fulfillment exists")
	ErrFulfillmentCreateFailed = errors.New("fulfillment create failed")
	ErrFulfillmentNotAuto      = errors.New("fulfillment not auto")
	ErrOrderNotFound           = orderapp.ErrOrderNotFound
	ErrOrderFetchFailed        = orderapp.ErrOrderFetchFailed
	ErrOrderStatusInvalid      = orderapp.ErrOrderStatusInvalid
	ErrOrderUpdateFailed       = orderapp.ErrOrderUpdateFailed
	ErrCardSecretInsufficient  = orderapp.ErrCardSecretInsufficient
	// ErrReservedAccountsLost 表示下单时占用的成品号已不在该订单名下，重新交付不能改发别的号。
	ErrReservedAccountsLost = errors.New("fulfillment: reserved accounts are no longer held by the order")
	// ErrSubstituteOutOfStock 表示订单占用的号已标为违规，同规格库存不够整单换齐；订单保持已支付、等待后台处理。
	ErrSubstituteOutOfStock = supplycontract.ErrSubstituteOutOfStock
	// ErrCredentialsUnavailable 表示成品号凭据无法读取，订单保持已支付、不交付。
	ErrCredentialsUnavailable = supplycontract.ErrCredentialsUnavailable
)
