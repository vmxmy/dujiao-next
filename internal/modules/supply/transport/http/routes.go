package supplyhttp

import "github.com/gin-gonic/gin"

// RegisterAdminRoutes 注册后台供应商、录入、审核与凭据查看路由。
// reveal 是单独的权限点，不要并入其他路由或用通配策略授予。
func RegisterAdminRoutes(admin gin.IRoutes, handler *AdminHandler) {
	admin.GET("/supply/account-types", handler.ListAccountTypes)
	admin.GET("/supply/suppliers", handler.ListSuppliers)
	admin.POST("/supply/suppliers", handler.CreateSupplier)
	admin.PUT("/supply/suppliers/:id", handler.UpdateSupplier)
	admin.POST("/supply/suppliers/:id/disable", handler.DisableSupplier)
	admin.POST("/supply/suppliers/:id/enable", handler.EnableSupplier)
	admin.GET("/supply/specs", handler.ListSpecs)
	admin.POST("/supply/specs", handler.CreateSpec)
	admin.PUT("/supply/specs/:id", handler.UpdateSpec)
	admin.GET("/supply/specs/:id/import-template", handler.ImportTemplate)
	admin.GET("/supply/batches", handler.ListBatches)
	admin.POST("/supply/batches", handler.SubmitSelfBatch)
	admin.POST("/supply/batches/import", handler.ImportSelfBatch)
	admin.POST("/supply/batches/:id/delist", handler.DelistBatch)
	admin.POST("/supply/batches/:id/violation", handler.MarkBatchViolation)
	admin.GET("/supply/items", handler.ListItems)
	admin.POST("/supply/items/publish", handler.PublishItems)
	admin.GET("/supply/items/:id", handler.GetItem)
	admin.PUT("/supply/items/:id", handler.UpdateSelfItem)
	admin.POST("/supply/items/:id/withdraw", handler.WithdrawSelfItem)
	admin.POST("/supply/items/:id/approve", handler.ApproveItem)
	admin.POST("/supply/items/:id/reject", handler.RejectItem)
	admin.POST("/supply/items/:id/delist", handler.DelistItem)
	admin.POST("/supply/items/:id/violation", handler.MarkItemViolation)
	admin.POST("/supply/items/:id/revoke-violation", handler.RevokeViolation)
	admin.POST("/supply/items/:id/dismiss-delist-request", handler.DismissDelistRequest)
	admin.POST("/supply/items/:id/reveal", handler.RevealCredentials)
	admin.POST("/supply/payment-proofs", handler.UploadSelfProof)
	admin.GET("/supply/payment-proofs/:id", handler.GetProof)
	admin.GET("/supply/access-logs", handler.ListAccessLogs)
}

// RegisterAfterSaleRoutes 注册客服处理成品号售后的路由。
func RegisterAfterSaleRoutes(admin gin.IRoutes, handler *AfterSaleHandler) {
	admin.GET("/account-after-sales", handler.List)
	admin.POST("/account-after-sales", handler.Register)
	admin.GET("/account-after-sales/:id", handler.Get)
	admin.GET("/account-after-sales/:id/screenshots/:screenshot_id", handler.GetScreenshot)
	admin.POST("/account-after-sales/:id/replace", handler.Replace)
	admin.POST("/account-after-sales/:id/refund", handler.Refund)
	admin.POST("/account-after-sales/:id/reject", handler.Reject)
	admin.GET("/account-delivery-holds", handler.ListHolds)
	admin.POST("/orders/:id/refund-held-accounts", handler.RefundHeld)
}

// RegisterSettlementRoutes 注册财务结算路由。前缀不放在 /supply 下，避免供货类策略误授付款权限。
func RegisterSettlementRoutes(admin gin.IRoutes, handler *SettlementHandler) {
	admin.GET("/supplier-settlements/balances", handler.ListBalances)
	admin.GET("/supplier-settlements/payables", handler.ListPayables)
	admin.GET("/supplier-settlements/payments", handler.ListPayments)
	admin.POST("/supplier-settlements/payments", handler.Pay)
	admin.POST("/supplier-settlements/payments/:id/reverse", handler.Reverse)
}

// RegisterSupplierRoutes 注册供应商控制台路由。调用方必须传入已挂载用户登录鉴权的 RouterGroup。
func RegisterSupplierRoutes(console gin.IRoutes, handler *SupplierHandler) {
	console.GET("/profile", handler.GetProfile)
	console.GET("/specs", handler.ListSpecs)
	console.GET("/specs/:id/import-template", handler.ImportTemplate)
	console.GET("/batches", handler.ListBatches)
	console.POST("/batches", handler.SubmitBatch)
	console.POST("/batches/import", handler.ImportBatch)
	console.GET("/items", handler.ListItems)
	console.GET("/items/:id", handler.GetItem)
	console.PUT("/items/:id", handler.UpdateItem)
	console.POST("/items/:id/withdraw", handler.WithdrawItem)
	console.POST("/items/:id/delist-request", handler.RequestDelist)
	console.POST("/payment-proofs", handler.UploadProof)
	console.GET("/payment-proofs/:id", handler.GetProof)
	console.GET("/balance", handler.GetBalance)
	console.GET("/payables", handler.ListPayables)
	console.GET("/payments", handler.ListPayments)
}
