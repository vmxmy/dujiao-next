package zovocardhttp

import "github.com/gin-gonic/gin"

// RegisterAdminRoutes 注册后台卡台 CDK 导入与自动补货路由。
func RegisterAdminRoutes(admin gin.IRoutes, handler *AdminHandler) {
	admin.GET("/zovocard/config", handler.GetConfig)
	admin.PUT("/zovocard/config", handler.SaveConfig)
	admin.POST("/zovocard/config/test", handler.TestConnection)
	admin.GET("/zovocard/plans", handler.ListPlans)
	admin.GET("/zovocard/bindings", handler.ListBindings)
	admin.POST("/zovocard/bindings", handler.CreateBinding)
	admin.PUT("/zovocard/bindings/:id", handler.UpdateBinding)
	admin.DELETE("/zovocard/bindings/:id", handler.DeleteBinding)
	admin.POST("/zovocard/bindings/:id/sync", handler.SyncExisting)
	admin.POST("/zovocard/bindings/:id/issue", handler.IssueNew)
	admin.POST("/zovocard/bindings/:id/disable", handler.DisableStock)
	admin.GET("/zovocard/jobs", handler.ListJobs)
	admin.POST("/zovocard/jobs/:id/retry", handler.RetryJob)
	admin.GET("/zovocard/reconcile", handler.GetReconcile)
	admin.POST("/zovocard/reconcile/run", handler.RunReconcile)
}
