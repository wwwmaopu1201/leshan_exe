package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"boer-lan-server/internal/model"
	"boer-lan-server/internal/service"
	"github.com/gin-gonic/gin"
)

func TestTransferHistory(t *testing.T) {
	db := customerAPIDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(db.AutoMigrate(&model.Device{}, &model.Pattern{}, &model.DevicePatternFile{}, &model.DownloadTask{}, &model.UploadTask{}))
	check(db.Exec("INSERT INTO devices(id,code,name) VALUES(1,'0001','machine')").Error)
	check(db.Exec("INSERT INTO patterns(id,name,file_name,file_size) VALUES(1,'sample','sample.ntp',44)").Error)
	check(db.Exec("INSERT INTO users(id,username,password,role) VALUES(1,'test','x','admin')").Error)
	old := make([]model.DownloadTask, 112)
	for i := range old {
		old[i] = model.DownloadTask{PatternID: 1, DeviceID: 1, OperatorID: 1, Status: "completed", Progress: 100}
	}
	check(db.CreateInBatches(&old, 50).Error)
	check(service.InstallTransferHistory(db))
	check(db.Delete(&old[0]).Error)
	check(service.BackfillTransferHistory(db))
	check(service.InstallTransferHistory(db))
	check(service.BackfillTransferHistory(db))
	h := NewPatternHandler(db, nil)
	request := func(path string, handler gin.HandlerFunc, user uint, code int) []transferRecord {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", path, nil)
		c.Set("userId", user)
		handler(c)
		if w.Code != code {
			t.Fatalf("%s => %d %s", path, w.Code, w.Body)
		}
		var body struct {
			Data struct {
				List  []transferRecord
				Total int
			}
		}
		check(json.Unmarshal(w.Body.Bytes(), &body))
		if path == "/log" && (body.Data.Total != 112 || len(body.Data.List) != 10) {
			t.Fatal(w.Body)
		}
		return body.Data.List
	}
	request("/log", h.GetDownloadLog, 1, 200)
	request("/queue", h.GetDownloadQueue, 999, 500)
	check(db.Exec("CREATE TRIGGER fail_history BEFORE INSERT ON transfer_history WHEN NEW.task_id=164 BEGIN SELECT RAISE(ABORT,'test full'); END").Error)
	if enqueueTransfers(db, waitingDownloadBatch(100)) == nil {
		t.Fatal("history failure ignored")
	}
	for _, table := range []string{"download_tasks", "transfer_history"} {
		var n int64
		check(db.Table(table).Count(&n).Error)
		if n != 112 {
			t.Fatalf("%s partial write %d", table, n)
		}
	}
	check(db.Exec("DROP TRIGGER fail_history").Error)
	check(enqueueTransfers(db, waitingDownloadBatch(100)))
	check(db.Model(&model.DownloadTask{}).Where("id=113").Updates(map[string]interface{}{"status": "failed", "message": "offline"}).Error)
	check(db.Delete(&model.DownloadTask{}, 114).Error)
	check(enqueueTransfers(db, []model.UploadTask{{DeviceID: 1, DeviceFileID: 99, FileSnapshot: `{"fileName":"original.ntp"}`}}))
	check(db.Model(&model.UploadTask{}).Where("id=1").Updates(map[string]interface{}{"status": "completed", "pattern_id": 1, "progress": 100}).Error)
	request("/clear", h.ClearCompletedDownloads, 1, 200)
	request("/clear", h.ClearCompletedUploads, 1, 200)
	check(db.Exec("DELETE FROM devices").Error)
	check(db.Exec("DELETE FROM patterns").Error)
	for _, tc := range []struct {
		path, status string
		count        int
	}{
		{"/log?status=completed&patternName=sample&deviceName=machine&pageSize=200", "completed", 112},
		{"/log?status=canceled", "canceled", 1}, {"/log?status=failed", "failed", 1}} {
		rows := request(tc.path, h.GetDownloadLog, 1, 200)
		if len(rows) != tc.count || rows[0].Status != tc.status || rows[0].DeviceCode != "0001" || rows[0].OperatorName != "test" {
			t.Fatalf("history %s: %v", tc.path, len(rows))
		}
	}
	rows := request("/queue?history=1", h.GetUploadQueue, 1, 200)
	if len(rows) != 1 || rows[0].FileName != "original.ntp" || rows[0].PatternName != "sample" || rows[0].Status != "completed" {
		t.Fatal(rows)
	}
}

func waitingDownloadBatch(n int) []model.DownloadTask {
	tasks := make([]model.DownloadTask, n)
	for i := range tasks {
		tasks[i] = model.DownloadTask{PatternID: 1, DeviceID: 1, OperatorID: 1, Status: "waiting"}
	}
	return tasks
}
