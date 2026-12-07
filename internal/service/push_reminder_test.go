package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/troublesis/rent/config"
	"github.com/troublesis/rent/internal/model"
	"github.com/troublesis/rent/internal/repository"
)

type reminderFixture struct {
	pushService    *PushService
	pushRepo       *repository.PushRepository
	paymentService *PaymentService
	paymentRepo    *repository.PaymentRepository
	tenantID       uint
	sendCount      *int32
}

// newReminderFixture wires a PushService against a fake PushPlus server. When
// withTenant is true, an active tenant whose first rent is due today (and has
// no bill row yet) is created.
func newReminderFixture(t *testing.T, withTenant bool) reminderFixture {
	t.Helper()
	db := newTestDB(t)
	if err := db.AutoMigrate(&model.PushConfig{}, &model.PushTemplate{}, &model.PushLog{}); err != nil {
		t.Fatalf("migrate push models: %v", err)
	}
	roomRepo := repository.NewRoomRepository(db)
	tenantRepo := repository.NewTenantRepository(db)
	paymentRepo := repository.NewPaymentRepository(db)
	pushRepo := repository.NewPushRepository(db)
	paymentService := NewPaymentService(paymentRepo, tenantRepo)
	settingsSvc := NewSettingsService(config.Config{}, repository.NewSettingsRepository(db), pushRepo)

	var sends int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sends, 1)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "msg": "ok", "data": "fake-id"})
	}))
	t.Cleanup(server.Close)

	pushService := NewPushService(config.Config{PushPlusToken: "test-token"}, pushRepo, paymentRepo, paymentService, settingsSvc)
	pushService.sendURL = server.URL

	fixture := reminderFixture{
		pushService:    pushService,
		pushRepo:       pushRepo,
		paymentService: paymentService,
		paymentRepo:    paymentRepo,
		sendCount:      &sends,
	}
	if withTenant {
		room, err := NewRoomService(roomRepo, tenantRepo).CreateRoom(validRoomInput("R801", "当天到期房", "1000"))
		if err != nil {
			t.Fatalf("CreateRoom returned error: %v", err)
		}
		tenant, err := NewTenantService(db, tenantRepo, roomRepo, paymentRepo).CheckInTenant(TenantInput{
			Name:          "当天到期租客",
			Phone:         "13800008001",
			RoomID:        room.ID,
			RentPriceYuan: "1000",
			DepositYuan:   "0",
			CheckinDate:   time.Now(),
		})
		if err != nil {
			t.Fatalf("CheckInTenant returned error: %v", err)
		}
		fixture.tenantID = tenant.ID
	}
	return fixture
}

func (f reminderFixture) configure(t *testing.T, mutate func(*model.PushConfig)) {
	t.Helper()
	cfg, err := f.pushRepo.GetConfigOrCreate()
	if err != nil {
		t.Fatalf("GetConfigOrCreate: %v", err)
	}
	cfg.Enabled = true
	cfg.AdvanceDays = 0
	mutate(cfg)
	if err := f.pushRepo.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
}

func (f reminderFixture) logs(t *testing.T) []model.PushLog {
	t.Helper()
	logs, err := f.pushRepo.ListLogs(50)
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	return logs
}

// Regression: with AdvanceDays=0 a bill due today did not exist yet at push
// time (generation ran on a startup-anchored 24h ticker), so the reminder
// fired a day late. SendReminder must materialize today's bills first.
func TestSendReminderGeneratesTodaysBillWithZeroAdvance(t *testing.T) {
	f := newReminderFixture(t, true)
	f.configure(t, func(c *model.PushConfig) { c.AdvanceDays = 0 })

	if err := f.pushService.SendReminder(); err != nil {
		t.Fatalf("SendReminder returned error: %v", err)
	}

	if got := atomic.LoadInt32(f.sendCount); got != 1 {
		t.Fatalf("PushPlus calls = %d, want 1 (today's bill must be pushed the same day)", got)
	}
	logs := f.logs(t)
	if len(logs) != 1 || logs[0].Status != model.PushStatusSuccess {
		t.Fatalf("logs = %+v, want exactly one success log", logs)
	}
	if logs[0].PaymentIDs == "" || logs[0].PaymentIDs == "[]" {
		t.Fatalf("PaymentIDs = %q, want the pushed bill id recorded", logs[0].PaymentIDs)
	}
}

// Delay mode (negative offset) must still materialize bills through today so
// the rows exist when the delay window later reaches them.
func TestSendReminderGeneratesTodaysBillWithNegativeAdvance(t *testing.T) {
	f := newReminderFixture(t, true)
	f.configure(t, func(c *model.PushConfig) { c.AdvanceDays = -2 })

	if err := f.pushService.SendReminder(); err != nil {
		t.Fatalf("SendReminder returned error: %v", err)
	}

	payments, err := f.paymentRepo.ListPayments(repository.PaymentFilter{})
	if err != nil {
		t.Fatalf("ListPayments: %v", err)
	}
	if len(payments) != 1 {
		t.Fatalf("payments = %d, want today's bill generated even in delay mode", len(payments))
	}
}

func TestSendReminderLogsSkippedWhenNothingDue(t *testing.T) {
	f := newReminderFixture(t, false)
	f.configure(t, func(c *model.PushConfig) {})

	if err := f.pushService.SendReminder(); err != nil {
		t.Fatalf("SendReminder returned error: %v", err)
	}

	if got := atomic.LoadInt32(f.sendCount); got != 0 {
		t.Fatalf("PushPlus calls = %d, want 0", got)
	}
	logs := f.logs(t)
	if len(logs) != 1 || logs[0].Status != model.PushStatusSkipped {
		t.Fatalf("logs = %+v, want exactly one skipped log", logs)
	}
	if !strings.Contains(logs[0].ErrorMsg, "没有待收账单") {
		t.Fatalf("skip reason = %q, want it to say nothing was due", logs[0].ErrorMsg)
	}
}

func TestSendReminderLogsSkippedWhenDisabled(t *testing.T) {
	f := newReminderFixture(t, true)
	f.configure(t, func(c *model.PushConfig) { c.Enabled = false })

	if err := f.pushService.SendReminder(); err != nil {
		t.Fatalf("SendReminder returned error: %v", err)
	}

	if got := atomic.LoadInt32(f.sendCount); got != 0 {
		t.Fatalf("PushPlus calls = %d, want 0 while disabled", got)
	}
	logs := f.logs(t)
	if len(logs) != 1 || logs[0].Status != model.PushStatusSkipped || !strings.Contains(logs[0].ErrorMsg, "推送已关闭") {
		t.Fatalf("logs = %+v, want one skipped log mentioning 推送已关闭", logs)
	}
}

// A failed PushPlus response must be logged as failed with the reason.
func TestSendReminderLogsFailureReason(t *testing.T) {
	f := newReminderFixture(t, true)
	f.configure(t, func(c *model.PushConfig) {})
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 903, "msg": "用户令牌错误"})
	}))
	t.Cleanup(failing.Close)
	f.pushService.sendURL = failing.URL

	if err := f.pushService.SendReminder(); err != nil {
		t.Fatalf("SendReminder returned error: %v", err)
	}

	logs := f.logs(t)
	if len(logs) != 1 || logs[0].Status != model.PushStatusFailed || logs[0].ErrorMsg != "用户令牌错误" {
		t.Fatalf("logs = %+v, want one failed log carrying the PushPlus message", logs)
	}
}
