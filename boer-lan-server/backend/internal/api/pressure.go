package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"boer-lan-server/internal/service"
	"boer-lan-server/pkg/sqlitequeue"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/utils"
)

var activeHTTP, slowHTTP, timeoutHTTP atomic.Int64

type queryTrace struct {
	logger.Interface
	elapsed atomic.Int64
	failed  atomic.Bool
}

func (t *queryTrace) Trace(ctx context.Context, start time.Time, sql func() (string, int64), err error) {
	d := time.Since(start)
	t.elapsed.Add(int64(d))
	if d >= 250*time.Millisecond {
		log.Printf("[slow SQL] source=%s elapsed=%s", utils.FileWithLineNum(), d)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		t.failed.Store(true)
	}
	t.Interface.Trace(ctx, start, sql, err)
}

func requestBudget(c *gin.Context) time.Duration {
	switch c.FullPath() {
	case "/api/auth/login", "/api/device/list", "/api/device/groups", "/api/system/stats", "/api/group/tree":
		return 5 * time.Second
	case "/api/system/logs":
		if c.Request.Method == "GET" {
			return 5 * time.Second
		}
	case "/api/statistics/salary", "/api/statistics/process", "/api/statistics/duration", "/api/statistics/alarm":
		return 13 * time.Second
	case "/api/statistics/home", "/api/statistics/production-trend", "/api/statistics/dashboard":
		return 10 * time.Second
	}
	return 0
}
func observeHTTP(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		activeHTTP.Add(1)
		defer activeHTTP.Add(-1)
		trace := &queryTrace{Interface: db.Logger}
		if budget := requestBudget(c); budget > 0 {
			ctx, cancel := context.WithTimeout(c.Request.Context(), budget)
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
			c.Set("queryTrace", trace)
		}
		defer func() {
			elapsed := time.Since(start)
			timedOut := errors.Is(c.Request.Context().Err(), context.DeadlineExceeded)
			if timedOut {
				timeoutHTTP.Add(1)
			}
			if elapsed >= time.Second || timedOut || c.Writer.Status() >= 400 {
				if elapsed >= time.Second {
					slowHTTP.Add(1)
					if requestBudget(c) > 0 {
						service.NoteSlowRequest()
					}
				}
				log.Printf("[HTTP] %s %s status=%d canceled=%t elapsed=%s sql_including_wait=%s timeout=%t pool=%+v", c.Request.Method, c.FullPath(), c.Writer.Status(), errors.Is(c.Request.Context().Err(), context.Canceled), elapsed, time.Duration(trace.elapsed.Load()), timedOut, sqlitequeue.Inspect(db))
			}
		}()
		c.Next()
	}
}
func requestDB(c *gin.Context, db *gorm.DB) *gorm.DB {
	v, ok := c.Get("queryTrace")
	if !ok {
		return db
	}
	return db.Session(&gorm.Session{Context: c.Request.Context(), Logger: v.(*queryTrace)})
}
func queryFailed(c *gin.Context, err error) bool {
	v, ok := c.Get("queryTrace")
	if err == nil && (!ok || !v.(*queryTrace).failed.Load()) && c.Request.Context().Err() == nil {
		return false
	}
	c.AbortWithStatusJSON(503, gin.H{"code": 503, "message": "数据查询失败，请稍后重试"})
	return true
}

// Reserve reader capacity for login, device lists and live traffic.
func limitReports() gin.HandlerFunc {
	slots := make(chan struct{}, 3)
	live := make(chan struct{}, 2)
	return func(c *gin.Context) {
		if !strings.HasPrefix(c.FullPath(), "/api/statistics/") {
			return
		}
		gate := slots
		if c.FullPath() == "/api/statistics/dashboard" || c.FullPath() == "/api/statistics/home" {
			gate = live
		}
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
			c.Next()
		case <-c.Request.Context().Done():
			queryFailed(c, c.Request.Context().Err())
		case <-time.After(2 * time.Second):
			c.AbortWithStatusJSON(503, gin.H{"code": 503, "message": "统计查询繁忙，请稍后重试"})
		}
	}
}

func Monitor(ctx context.Context, db *gorm.DB, cm *service.ConnectionManager) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			log.Printf("[runtime] tcp=%d bound=%d http=%d slow_total=%d timeout_total=%d goroutines=%d heap_mb=%d production_inflight=%d repair_paused=%t pool=%+v", cm.Active(), len(cm.GetAll()), activeHTTP.Load(), slowHTTP.Load(), timeoutHTTP.Load(), runtime.NumGoroutine(), m.Alloc>>20, service.ProductionInFlight(), service.RepairPaused(), sqlitequeue.Inspect(db))
		}
	}
}

func readiness(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 750*time.Millisecond)
		defer cancel()
		var one int
		if db.WithContext(ctx).Raw("SELECT EXISTS(SELECT 1 FROM server_configs LIMIT 1)").Scan(&one).Error != nil || sqlitequeue.Inspect(db).Queued >= 64 {
			c.JSON(503, gin.H{"code": 503})
			return
		}
		c.JSON(200, gin.H{"code": 0})
	}
}

// Per-router cache. The key is the resolved device scope, never a client-supplied role.
// Never share a result across device scopes or retain failed or canceled reads.
type reportEntry[T any] struct {
	done chan struct{}
	at   time.Time
	rows T
}
type reportCache[T any] struct {
	sync.Mutex
	entries map[string]*reportEntry[T]
}

func (h *StatisticsHandler) cachedPatternUsage(ids []uint) []gin.H {
	return readReport(h.usage, h.db, fmt.Sprint(ids), 30*time.Second, func() []gin.H { return h.getPatternUsage(ids) })
}

func readReport[T any](cache *reportCache[T], db *gorm.DB, key string, ttl time.Duration, load func() T) T {
	trace, tracked := db.Logger.(*queryTrace)
	if cache == nil || !tracked {
		return load()
	}
	ctx := db.Statement.Context
	var zero T
	if ctx.Err() != nil || trace.failed.Load() {
		return zero
	}
	for {
		cache.Lock()
		if cache.entries == nil {
			cache.entries = make(map[string]*reportEntry[T])
		}
		if item := cache.entries[key]; item != nil {
			if item.done != nil {
				done := item.done
				cache.Unlock()
				select {
				case <-done:
					continue
				case <-ctx.Done():
					return zero
				}
			}
			if time.Since(item.at) < ttl {
				cache.Unlock()
				return item.rows
			}
			delete(cache.entries, key)
		}
		if len(cache.entries) >= 64 {
			for k, v := range cache.entries {
				if v.done == nil {
					delete(cache.entries, k)
					break
				}
			}
		}
		item := &reportEntry[T]{done: make(chan struct{})}
		cache.entries[key] = item
		cache.Unlock()
		success := false
		defer func() {
			cache.Lock()
			close(item.done)
			item.done = nil
			if !success || trace.failed.Load() || ctx.Err() != nil {
				delete(cache.entries, key)
			} else {
				item.at = time.Now()
			}
			cache.Unlock()
		}()
		item.rows = load()
		success = true
		return item.rows
	}
}
