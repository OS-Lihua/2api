package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

func SetDashboardRouter(router *gin.Engine) {
	apiRouter := router.Group("/")
	apiRouter.Use(middleware.RouteTag("old_api"))
	apiRouter.Use(gzip.Gzip(gzip.DefaultCompression))
	apiRouter.Use(middleware.GlobalAPIRateLimit())
	apiRouter.Use(middleware.CORS())
	apiRouter.Use(middleware.TokenAuth())
	{
		apiRouter.GET("/dashboard/billing/subscription", controller.GetSubscription)
		apiRouter.GET("/v1/dashboard/billing/subscription", controller.GetSubscription)
		apiRouter.GET("/dashboard/billing/usage", controller.GetUsage)
		apiRouter.GET("/v1/dashboard/billing/usage", controller.GetUsage)
	}

	usageReceiptsRouter := router.Group("/v1/usage")
	usageReceiptsRouter.Use(middleware.RouteTag("relay"))
	usageReceiptsRouter.Use(gzip.Gzip(gzip.DefaultCompression))
	usageReceiptsRouter.Use(middleware.GlobalAPIRateLimit())
	usageReceiptsRouter.Use(middleware.CORS())
	usageReceiptsRouter.Use(middleware.TokenAuthReadOnly())
	{
		usageReceiptsRouter.GET("/receipts", controller.GetV1UsageReceipts)
		usageReceiptsRouter.GET("/summary", controller.GetV1UsageSummary)
		usageReceiptsRouter.GET("/receipts/export", controller.ExportV1UsageReceipts)
	}
}
