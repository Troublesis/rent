package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/troublesis/rent/config"
	"github.com/troublesis/rent/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestProtectedAdminRouteRedirectsToLogin(t *testing.T) {
	withProjectRoot(t)
	router := newTestRouter(t)

	request := httptest.NewRequest(http.MethodGet, "/admin/dashboard", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusSeeOther)
	}
	if location := response.Header().Get("Location"); location != "/admin/login" {
		t.Fatalf("Location = %q, want /admin/login", location)
	}
}

func TestProtectedPaymentPatchRouteRedirectsToLogin(t *testing.T) {
	withProjectRoot(t)
	router := newTestRouter(t)

	request := httptest.NewRequest(http.MethodPatch, "/admin/payments/1/exclude", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusSeeOther)
	}
	if location := response.Header().Get("Location"); location != "/admin/login" {
		t.Fatalf("Location = %q, want /admin/login", location)
	}
}

func TestLoginPageReturnsOK(t *testing.T) {
	withProjectRoot(t)
	router := newTestRouter(t)

	request := httptest.NewRequest(http.MethodGet, "/admin/login", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	body := response.Body.String()
	if !strings.Contains(body, "房东登录") {
		t.Fatal("login page should contain Chinese title")
	}
	if !strings.Contains(body, "记住密码") {
		t.Fatal("login page should use updated remember wording")
	}
	if strings.Contains(body, "记住我 30 天") {
		t.Fatal("login page should not mention day-based remember duration")
	}
}

func TestPublicPageDoesNotExposeAdminLogin(t *testing.T) {
	withProjectRoot(t)
	router := newTestRouter(t)

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	body := response.Body.String()
	if strings.Contains(body, "房东登录") || strings.Contains(body, "/admin/login") {
		t.Fatal("public page should not expose admin login")
	}
}

func newTestRouter(t *testing.T) http.Handler {
	t.Helper()
	return newTestRouterWithConfig(t, nil)
}

func newTestRouterWithConfig(t *testing.T, customize func(*config.Config)) http.Handler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	if err := db.AutoMigrate(&model.Room{}, &model.RoomMedia{}, &model.Tenant{}, &model.Payment{}, &model.AppSetting{}, &model.PushConfig{}, &model.PushTemplate{}, &model.PushLog{}); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	cfg := config.Config{
		AppPort:       "8080",
		AppEnv:        "test",
		SessionSecret: "test-session-secret",
		DBPath:        ":memory:",
		AdminUsername: "admin",
		AdminPassword: "password",
		UploadDir:     "./data/uploads",
		LandlordName:  "房东",
		LandlordPhone: "13800000000",
	}
	if customize != nil {
		customize(&cfg)
	}
	router, _ := NewRouter(cfg, db)
	return router
}

func withProjectRoot(t *testing.T) {
	t.Helper()
	original, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	if err := os.Chdir("../.."); err != nil {
		t.Fatalf("change to project root: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(original)
	})
}

func TestPublicPageShowsFilingPlaceholderWhenNoICPNumber(t *testing.T) {
	withProjectRoot(t)
	router := newTestRouter(t)

	body := getPublicPage(t, router, "/", "")

	for _, want := range []string{"网站备案办理中", "网站主办者：", "联系电话："} {
		if !strings.Contains(body, want) {
			t.Fatalf("public page should contain %q", want)
		}
	}
	if strings.Contains(body, "beian.miit.gov.cn") {
		t.Fatal("public page should not link to MIIT before an ICP number is configured")
	}
}

func TestPublicPageShowsICPAndPoliceNumbersWhenConfigured(t *testing.T) {
	withProjectRoot(t)
	router := newTestRouterWithConfig(t, func(cfg *config.Config) {
		cfg.ICPNumber = "京ICP备12345678号-1"
		cfg.PoliceNumber = "京公网安备11010502030143号"
	})

	body := getPublicPage(t, router, "/", "")

	for _, want := range []string{
		`href="https://beian.miit.gov.cn/"`,
		"京ICP备12345678号-1",
		`href="https://beian.mps.gov.cn/#/query/webSearch?code=11010502030143"`,
		"京公网安备11010502030143号",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("public page should contain %q", want)
		}
	}
	if strings.Contains(body, "网站备案办理中") {
		t.Fatal("public page should not show the pending notice once an ICP number is set")
	}
}

// Filing takes time, so the site must stay reachable by raw IP and port with
// no host-based redirect.
func TestPublicPageServedForIPAndPortHost(t *testing.T) {
	withProjectRoot(t)
	router := newTestRouter(t)

	for _, host := range []string{"203.0.113.10:8080", "example.com", "localhost:8080"} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Host = host
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("host %q: status = %d, want %d", host, response.Code, http.StatusOK)
		}
		if location := response.Header().Get("Location"); location != "" {
			t.Fatalf("host %q: unexpected redirect to %q", host, location)
		}
	}
}

func getPublicPage(t *testing.T, router http.Handler, path string, host string) string {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	if host != "" {
		request.Host = host
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	return response.Body.String()
}
