package service

import (
	"boer-lan-server/pkg/sqlitequeue"
	"gorm.io/gorm"
	"sync/atomic"
	"time"
)

var slowRequestAt, productionInFlight atomic.Int64
var repairPaused atomic.Bool

func ProductionInFlight() int64 { return productionInFlight.Load() }
func RepairPaused() bool        { return repairPaused.Load() }

func NoteSlowRequest() { slowRequestAt.Store(time.Now().UnixMilli()) }
func yieldToLiveTraffic(db *gorm.DB) bool {
	defer repairPaused.Store(false)
	for {
		s := sqlitequeue.Inspect(db)
		if s.Queued < 4 && (s.ReaderLimit == 0 || s.Readers < s.ReaderLimit-1) && time.Now().UnixMilli()-slowRequestAt.Load() > 3000 {
			return db.Statement.Context.Err() == nil
		}
		repairPaused.Store(true)
		select {
		case <-db.Statement.Context.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
}
