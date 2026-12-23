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
	admin.GET("/supply/items", handler.ListItems)
	admin.POST("/supply/items/publish", handler.PublishItems)
	admin.GET("/supply/items/:id", handler.GetItem)
	admin.PUT("/supply/items/:id", handler.UpdateSelfItem)
	admin.POST("/supply/items/:id/withdraw", handler.WithdrawSelfItem)
	admin.POST("/supply/items/:id/approve", handler.ApproveItem)
	admin.POST("/supply/items/:id/reject", handler.RejectItem)
	admin.POST("/supply/items/:id/delist", handler.DelistItem)
	admin.POST("/supply/items/:id/dismiss-delist-request", handler.DismissDelistRequest)
	admin.POST("/supply/items/:id/reveal", handler.RevealCredentials)
	admin.POST("/supply/payment-proofs", handler.UploadSelfProof)
	admin.GET("/supply/payment-proofs/:id", handler.GetProof)
	admin.GET("/supply/access-logs", handler.ListAccessLogs)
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
}
