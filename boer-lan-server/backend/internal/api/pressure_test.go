package api

import (
	"boer-lan-server/internal/model"
	"context"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStatsFailureDoesNotReturnZeroSuccess(t *testing.T) {
	db := customerAPIDB(t)
	router := gin.New()
	router.Use(observeHTTP(db))
	router.GET("/api/system/stats", NewSystemHandler(db, 8088).GetSystemStats)
	router.GET("/api/healthz", func(c *gin.Context) { c.Status(200) })
	for _, cancelled := range []bool{false, true} {
		req := httptest.NewRequest("GET", "/api/system/stats", nil)
		if cancelled {
			ctx, cancel := context.WithCancel(req.Context())
			cancel()
			req = req.WithContext(ctx)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != 503 {
			t.Fatalf("missing table/cancelled: %d %s", w.Code, w.Body)
		}
	}
}
func TestUsageCacheRespectsScopeAndFallback(t *testing.T) {
	db := customerAPIDB(t)
	if err := db.AutoMigrate(&model.Pattern{}, &model.ProductionRecord{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO patterns (id,name,file_name) VALUES (1,'A','a')").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO production_records(device_id,pattern_id,pattern_name) VALUES (1,1,'A'),(1,1,' '),(2,1,'B')").Error; err != nil {
		t.Fatal(err)
	}
	h := NewStatisticsHandler(db)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/statistics/home", nil)
	c.Set("queryTrace", &queryTrace{Interface: db.Logger})
	h.db = requestDB(c, db)
	for _, id := range []uint{1, 2, 1} {
		got := h.cachedPatternUsage([]uint{id})
		if len(got) != 1 || got[0]["name"] != map[uint]string{1: "A", 2: "B"}[id] || got[0]["value"] != 3-int(id) {
			t.Fatalf("scope %d: %v", id, got)
		}
	}
}

func TestDashboardVolumeScopesAndDates(t *testing.T) {
	db := customerAPIDB(t)
	if err := db.AutoMigrate(&model.ProductionRecord{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := db.Exec("INSERT INTO production_records(device_id, pieces, thread_length, record_date,deleted_at) VALUES (1,3,4,?,NULL),(1,2,6,NULL,NULL),(2,5,1,?,NULL),(1,99,99,?,?)", now, now.AddDate(0, 0, -2), now, now).Error; err != nil {
		t.Fatal(err)
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/statistics/dashboard", nil)
	c.Set("queryTrace", &queryTrace{Interface: db.Logger})
	h := NewStatisticsHandler(requestDB(c, db))
	all, today := h.dashboardVolume("", nil)
	if all != (dashboardTotals{10, 11}) || today != (dashboardTotals{3, 4}) {
		t.Fatalf("all=%+v today=%+v", all, today)
	}
	one, _ := h.dashboardVolume("1", nil)
	two, _ := h.dashboardVolume("", []uint{2})
	if one != (dashboardTotals{5, 10}) || two != (dashboardTotals{5, 1}) {
		t.Fatalf("scope leak: %v %v", one, two)
	}
	if err := db.Exec("INSERT INTO production_records(device_id,pieces,thread_length,record_date) VALUES (1,4,8,?)", now).Error; err != nil {
		t.Fatal(err)
	}
	for _, e := range h.today.entries {
		e.at = time.Time{}
	}
	all, today = h.dashboardVolume("", nil)
	if all != (dashboardTotals{14, 19}) || today != (dashboardTotals{7, 12}) {
		t.Fatalf("new production missing: %v %v", all, today)
	}
}

func TestReportSingleFlightAndCanceledLeader(t *testing.T) {
	db := customerAPIDB(t)
	cache := &reportCache[int]{}
	var calls atomic.Int32
	var wg sync.WaitGroup
	load := func(ctx context.Context) int {
		scoped := db.Session(&gorm.Session{Context: ctx, Logger: &queryTrace{Interface: db.Logger}})
		return readReport(cache, scoped, "scope", time.Second, func() int {
			calls.Add(1)
			time.Sleep(20 * time.Millisecond)
			return 42
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	load(ctx)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if load(context.Background()) != 42 {
				t.Error("lost result")
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 2 {
		t.Fatalf("expected canceled load and one shared retry, got %d", calls.Load())
	}
}
