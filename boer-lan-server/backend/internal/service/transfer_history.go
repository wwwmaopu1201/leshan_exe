package service

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"
)

// SQLite executes the history write inside the task statement. A missing or
// unwritable history therefore rolls back the enqueue or state transition.
var transferSources = []string{"download", "upload"}

func historyInsert(kind, predicate string) string {
	fileJoin, fileName := "", "p.file_name"
	if kind == "upload" {
		fileJoin = "LEFT JOIN device_pattern_files f ON f.id=t.device_file_id"
		fileName = "coalesce(f.file_name, CASE WHEN json_valid(t.file_snapshot) THEN json_extract(t.file_snapshot,'$.fileName') END,t.target_name)"
	}
	return fmt.Sprintf(`INSERT INTO transfer_history
 (direction,task_id,created_at,updated_at,operator_id,operator_name,device_id,device_name,device_code,
 pattern_id,pattern_name,pattern_type,file_name,file_size,stitches,unit_price,order_no,status,progress,message)
 SELECT '%[1]s',t.id,t.created_at,t.updated_at,t.operator_id,u.username,t.device_id,d.name,d.code,
 t.pattern_id,p.name,p.pattern_type,%[2]s,p.file_size,p.stitches,p.unit_price,p.order_no,
 CASE WHEN t.deleted_at IS NOT NULL AND t.status NOT IN ('completed','failed','canceled') THEN 'canceled' ELSE t.status END,
 t.progress,CASE WHEN t.deleted_at IS NOT NULL AND t.status NOT IN ('completed','failed','canceled') THEN '任务已取消' ELSE t.message END
 FROM %[1]s_tasks t LEFT JOIN devices d ON d.id=t.device_id LEFT JOIN users u ON u.id=t.operator_id
 LEFT JOIN patterns p ON p.id=t.pattern_id %[3]s WHERE %[4]s`, kind, fileName, fileJoin, predicate)
}

func InstallTransferHistory(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, q := range []string{
			`CREATE TABLE IF NOT EXISTS transfer_history (
    direction TEXT NOT NULL,task_id INTEGER NOT NULL,created_at DATETIME,updated_at DATETIME,
    operator_id INTEGER,operator_name TEXT,device_id INTEGER,device_name TEXT,device_code TEXT,
    pattern_id INTEGER,pattern_name TEXT,pattern_type TEXT,file_name TEXT,file_size INTEGER,stitches INTEGER,
    unit_price REAL,order_no TEXT,status TEXT,progress INTEGER,message TEXT,PRIMARY KEY(direction,task_id))`,
			"CREATE INDEX IF NOT EXISTS idx_transfer_recent ON transfer_history(direction,created_at DESC,task_id DESC)",
			"CREATE INDEX IF NOT EXISTS idx_transfer_device ON transfer_history(direction,device_id,created_at DESC)",
			"CREATE TABLE IF NOT EXISTS transfer_migration_v1(direction TEXT PRIMARY KEY,cursor INTEGER,last_id INTEGER)",
		} {
			if err := tx.Exec(q).Error; err != nil {
				return err
			}
		}
		for _, kind := range transferSources {
			for _, q := range []string{
				fmt.Sprintf("INSERT OR IGNORE INTO transfer_migration_v1 SELECT '%s',0,coalesce(max(id),0) FROM %s_tasks", kind, kind),
				fmt.Sprintf("CREATE TRIGGER IF NOT EXISTS %s_history_create AFTER INSERT ON %s_tasks BEGIN %s; END", kind, kind, historyInsert(kind, "t.id=NEW.id")),
				fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %[1]s_history_state AFTER UPDATE OF status,deleted_at ON %[1]s_tasks
      WHEN NEW.status IS NOT OLD.status OR (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL AND NEW.status NOT IN ('completed','failed','canceled'))
      BEGIN %[2]s ON CONFLICT(direction,task_id) DO UPDATE SET
      status=excluded.status,message=excluded.message,progress=excluded.progress,
      updated_at=coalesce(NEW.deleted_at,excluded.updated_at),
      pattern_id=coalesce(transfer_history.pattern_id,excluded.pattern_id),
      pattern_name=coalesce(transfer_history.pattern_name,excluded.pattern_name); END`, kind, historyInsert(kind, "t.id=NEW.id")),
			} {
				if err := tx.Exec(q).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Only rows predating trigger installation need copying. Commit the cursor
// with each batch, leaving newer transitions intact on restart.
func BackfillTransferHistory(db *gorm.DB) error {
	for _, kind := range transferSources {
		for {
			var state struct{ Cursor, LastID int64 }
			if err := db.Raw("SELECT cursor,last_id FROM transfer_migration_v1 WHERE direction=?", kind).Scan(&state).Error; err != nil {
				return err
			}
			if state.Cursor >= state.LastID {
				break
			}
			var ids []int64
			if err := db.Table(kind+"_tasks").Where("id > ? AND id <= ?", state.Cursor, state.LastID).Order("id").Limit(100).Pluck("id", &ids).Error; err != nil {
				return err
			}
			end := state.LastID
			if len(ids) > 0 {
				end = ids[len(ids)-1]
			}
			if err := db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec(historyInsert(kind, "t.id > ? AND t.id <= ?")+" ON CONFLICT(direction,task_id) DO NOTHING", state.Cursor, end).Error; err != nil {
					return err
				}
				return tx.Exec("UPDATE transfer_migration_v1 SET cursor=? WHERE direction=?", end, kind).Error
			}); err != nil {
				return err
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	return nil
}

// Keep file paths and low-level SQL errors out of user-visible history.
func transferFailureReason(err error) string {
	msg := err.Error()
	switch {
	case errors.Is(err, os.ErrNotExist) || strings.Contains(msg, "file path"):
		return "找不到花型文件"
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "等待设备响应超时"
	case strings.Contains(msg, "not connected") || strings.Contains(msg, "session closed"):
		return "设备连接已断开"
	case strings.Contains(msg, "refused") || strings.Contains(msg, "rejected") || strings.Contains(msg, "result="):
		return "设备拒绝传输或返回错误"
	case strings.Contains(msg, "conflict"):
		return "花型名称冲突"
	case strings.Contains(msg, "missing upload frame") || strings.Contains(msg, "did not send"):
		return "设备返回的数据不完整"
	default:
		return "请核对设备及花型文件，详细原因见服务端日志"
	}
}
