package api

import (
	"log"
	"strings"
	"time"

	"boer-lan-server/internal/model"
	"boer-lan-server/pkg/dbretry"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (h *PatternHandler) transferScope(c *gin.Context) (userGroupScope, bool) {
	if c.GetUint("userId") == 0 {
		return userGroupScope{All: true}, true
	}
	scope, err := loadUserGroupScope(h.db, c.GetUint("userId"), c.GetString("role"))
	if err != nil {
		transferError(c, "读取设备权限失败", err)
		return scope, false
	}
	return scope, true
}

func transferError(c *gin.Context, message string, err error) {
	log.Printf("transfer %s: %s: %v", c.FullPath(), message, err)
	c.JSON(500, gin.H{"code": 500, "message": message})
}

// Retry only rolled-back transactions with transient SQLite lock errors.
// Rebuild the batch because GORM populates IDs even before commit.
func enqueueTransfers[T any](db *gorm.DB, tasks []T) error {
	return dbretry.Do(db.Statement.Context, func() error {
		batch := append([]T(nil), tasks...)
		return db.Transaction(func(tx *gorm.DB) error { return tx.CreateInBatches(&batch, 50).Error })
	})
}

func (h *PatternHandler) enqueueDownloads(c *gin.Context, patterns, devices []uint) {
	tasks := make([]model.DownloadTask, 0)
	for _, pid := range patterns {
		for _, did := range devices {
			tasks = append(tasks, model.DownloadTask{PatternID: pid, DeviceID: did, OperatorID: c.GetUint("userId"), Status: "waiting", Message: "等待下发"})
		}
	}
	if err := enqueueTransfers(h.db, tasks); err != nil {
		transferError(c, "创建下发任务失败", err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": gin.H{"queued": len(tasks)}})
}

type transferRecord struct {
	TaskID, DeviceID, OperatorID, PatternID uint
	DeviceName, DeviceCode, OperatorName    string
	PatternName, PatternType, FileName      string
	OrderNo, Status, Message                string
	FileSize                                int64
	Stitches, Progress                      int
	UnitPrice                               float64
	CreatedAt, UpdatedAt                    time.Time
}

func (h *PatternHandler) transferHistory(c *gin.Context, kind string) {
	scope, ok := h.transferScope(c)
	if !ok {
		return
	}
	q := h.db.Table("transfer_history").Where("direction = ?", kind)
	if !scope.All {
		q = q.Where("device_id IN (?)", h.db.Model(&model.Device{}).Select("id").Where("group_id IN ?", scope.GroupIDs))
	}
	for key, col := range map[string]string{"status": "status", "patternType": "pattern_type", "deviceId": "device_id"} {
		if val := strings.TrimSpace(c.Query(key)); val != "" {
			q = q.Where(col+" = ?", val)
		}
	}
	for key, col := range map[string]string{"patternName": "pattern_name", "deviceName": "device_name", "orderNo": "order_no"} {
		if val := strings.TrimSpace(c.Query(key)); val != "" {
			q = q.Where(col+" LIKE ?", "%"+val+"%")
		}
	}
	for key, op := range map[string]string{"startDate": ">=", "endDate": "<="} {
		date, err := parseDateFilter(c.Query(key), key == "endDate")
		if err != nil {
			c.JSON(400, gin.H{"code": 400, "message": "日期格式错误，应为 yyyy-MM-dd"})
			return
		}
		if date != nil {
			q = q.Where("created_at "+op+" ?", *date)
		}
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		transferError(c, "统计传输历史失败", err)
		return
	}
	page, size := parsePagination(c)
	var rows []transferRecord
	if err := q.Order("created_at DESC,task_id DESC").Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		transferError(c, "读取传输历史失败", err)
		return
	}
	list := make([]gin.H, 0, len(rows))
	const layout = "2006-01-02 15:04:05"
	for _, t := range rows {
		list = append(list, gin.H{"id": t.TaskID, "deviceId": t.DeviceID, "deviceName": t.DeviceName, "deviceCode": t.DeviceCode,
			"operatorId": t.OperatorID, "operatorName": t.OperatorName, "patternId": t.PatternID, "patternName": t.PatternName,
			"patternType": t.PatternType, "fileName": t.FileName, "fileSize": t.FileSize, "size": formatFileSize(t.FileSize),
			"stitches": t.Stitches, "unitPrice": roundTo3(t.UnitPrice), "orderNo": t.OrderNo, "status": t.Status, "progress": t.Progress,
			"message": t.Message, "createTime": t.CreatedAt.Format(layout), "updateTime": t.UpdatedAt.Format(layout)})
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"list": list, "total": total}, "message": "success"})
}
