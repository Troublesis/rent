package server

import (
	"log"
	"net/http"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/troublesis/rent/config"
	"github.com/troublesis/rent/internal/auth"
	"github.com/troublesis/rent/internal/handler"
	"github.com/troublesis/rent/internal/repository"
	"github.com/troublesis/rent/internal/service"
	"gorm.io/gorm"
)

func NewRouter(cfg config.Config, db *gorm.DB) (*gin.Engine, *service.PushScheduler) {
	if cfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.Default()
	_ = router.SetTrustedProxies([]string{"127.0.0.1"})
	router.MaxMultipartMemory = 10 << 20
	router.Static("/static", "./static")
	router.Static("/uploads", cfg.UploadDir)

	store := cookie.NewStore([]byte(cfg.SessionSecret))
	store.Options(sessions.Options{Path: "/", HttpOnly: true, Secure: cfg.IsProduction(), SameSite: http.SameSiteLaxMode})
	router.Use(sessions.Sessions("rent_session", store))

	renderer := NewTemplateRenderer("templates")
	roomRepo := repository.NewRoomRepository(db)
	tenantRepo := repository.NewTenantRepository(db)
	paymentRepo := repository.NewPaymentRepository(db)
	settingsRepo := repository.NewSettingsRepository(db)
	pushRepo := repository.NewPushRepository(db)

	roomService := service.NewRoomService(roomRepo, tenantRepo)
	tenantService := service.NewTenantService(db, tenantRepo, roomRepo, paymentRepo)
	paymentService := service.NewPaymentService(paymentRepo, tenantRepo)
	if cfg.AppEnv != "test" {
		startPaymentGenerationTicker(paymentService)
	}
	dashboardService := service.NewDashboardService(roomRepo, tenantRepo, paymentRepo)
	statsService := service.NewStatsService(roomRepo, tenantRepo, paymentRepo, dashboardService)
	settingsService := service.NewSettingsService(cfg, settingsRepo, pushRepo)

	publicHandler := handler.NewPublicHandler(renderer, roomService, settingsService)
	authHandler := handler.NewAuthHandler(renderer, cfg)
	dashboardHandler := handler.NewAdminDashboardHandler(renderer, dashboardService)
	roomHandler := handler.NewAdminRoomHandler(renderer, roomService, tenantService)
	tenantHandler := handler.NewAdminTenantHandler(renderer, tenantService, roomService)
	paymentHandler := handler.NewAdminPaymentHandler(renderer, paymentService, tenantService)
	statsHandler := handler.NewAdminStatsHandler(renderer, paymentService, statsService)
	settingsHandler := handler.NewAdminSettingsHandler(renderer, settingsService)
	uploadHandler := handler.NewUploadHandler(cfg.UploadDir, roomService)

	pushService := service.NewPushService(cfg, pushRepo, paymentRepo, paymentService, settingsService)
	pushHandler := handler.NewAdminPushHandler(renderer, pushService)
	pushScheduler := service.NewPushScheduler(pushRepo, pushService)

	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	router.GET("/", publicHandler.Index)
	router.GET("/rooms", publicHandler.Rooms)
	router.GET("/room/:id", publicHandler.RoomDetail)

	router.GET("/admin/login", authHandler.LoginPage)
	router.POST("/admin/login", authHandler.Login)
	router.POST("/admin/logout", authHandler.Logout)

	admin := router.Group("/admin")
	admin.Use(auth.RequireLogin())
	admin.GET("/dashboard", dashboardHandler.Dashboard)
	admin.GET("/rooms", roomHandler.List)
	admin.GET("/rooms/new", roomHandler.New)
	admin.POST("/rooms", roomHandler.Create)
	admin.GET("/rooms/:id", roomHandler.Detail)
	admin.GET("/rooms/:id/edit", roomHandler.Edit)
	admin.POST("/rooms/:id", roomHandler.Update)
	admin.POST("/rooms/:id/delete", roomHandler.Delete)
	admin.POST("/rooms/:id/video-link", roomHandler.AddVideoLink)
	admin.GET("/tenants", tenantHandler.List)
	admin.GET("/tenants/new", tenantHandler.New)
	admin.POST("/tenants/checkin", tenantHandler.CheckIn)
	admin.GET("/tenants/:id/edit", tenantHandler.Edit)
	admin.GET("/tenants/:id", tenantHandler.Detail)
	admin.POST("/tenants/:id", tenantHandler.Update)
	admin.POST("/tenants/:id/checkout", tenantHandler.CheckOut)
	admin.GET("/payments", paymentHandler.List)
	admin.POST("/payments", paymentHandler.Create)
	admin.POST("/payments/:id/toggle", paymentHandler.Toggle)
	admin.GET("/payments/:id/edit", paymentHandler.Edit)
	admin.POST("/payments/:id", paymentHandler.Update)
	admin.POST("/payments/:id/exclusion", paymentHandler.UpdateExclusion)
	admin.PATCH("/payments/:id/exclude", paymentHandler.Exclude)
	admin.GET("/stats", statsHandler.Page)
	admin.GET("/settings", settingsHandler.Page)
	admin.POST("/settings", settingsHandler.Update)
	admin.POST("/settings/push", pushHandler.UpdatePushSettings)
	admin.POST("/settings/push/test", pushHandler.TestPush)

	api := router.Group("/api")
	api.Use(auth.RequireLogin())
	api.POST("/upload", uploadHandler.UploadRoomMedia)
	api.GET("/rooms", roomHandler.APIList)
	api.GET("/tenants", tenantHandler.APIList)
	api.GET("/tenants/active", tenantHandler.APIActive)
	api.GET("/payments", paymentHandler.APIList)
	api.GET("/stats/summary", dashboardHandler.APISummary)
	api.GET("/stats/projection", dashboardHandler.APIProjection)
	api.GET("/stats/overview", statsHandler.Overview)
	api.GET("/stats/income/monthly", statsHandler.MonthlyIncome)
	api.GET("/stats/occupancy/monthly", statsHandler.MonthlyOccupancy)
	api.GET("/stats/projection/detail", statsHandler.Projection)
	api.GET("/dashboard/stats", statsHandler.DashboardStats)

	return router, pushScheduler
}

// startPaymentGenerationTicker creates due rent bills once at startup and then
// every hour. Generation is idempotent, so a frequent tick is cheap and keeps
// bills from depending on when the process happened to start (a 24h ticker
// anchored to startup produced bills at a different time of day after every
// deploy).
func startPaymentGenerationTicker(paymentService *service.PaymentService) {
	generate := func() {
		created, err := paymentService.GenerateDueRecordsForActiveTenants(time.Now())
		if err != nil {
			log.Printf("[payment-generation] failed: %v", err)
			return
		}
		if created > 0 {
			log.Printf("[payment-generation] created %d due bill(s)", created)
		}
	}
	generate()
	ticker := time.NewTicker(time.Hour)
	go func() {
		for range ticker.C {
			generate()
		}
	}()
}
