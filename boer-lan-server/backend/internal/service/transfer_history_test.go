package service

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"boer-lan-server/internal/model"
)

func TestConcurrentTransferHistory(t *testing.T) {
	db := customerServiceDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sqlDB, err := db.DB()
	check(err)
	sqlDB.SetMaxOpenConns(1)
	check(db.AutoMigrate(&model.Device{}, &model.User{}, &model.DevicePatternFile{}))
	check(InstallTransferHistory(db))
	path := filepath.Join(t.TempDir(), "sample.ntp")
	check(os.WriteFile(path, []byte{1, 2, 3}, 0600))
	pattern := model.Pattern{Name: "sample", FileName: "sample.ntp", FilePath: path, FileSize: 3}
	check(db.Create(&pattern).Error)
	manager := NewConnectionManager()
	worker := NewDownloadTaskWorker(db, NewPatternTransferService(db, manager))
	var group sync.WaitGroup
	for i := 1; i <= 100; i++ {
		device := model.Device{Code: fmt.Sprintf("test-%d", i), Name: "machine", Status: "idle"}
		check(db.Create(&device).Error)
		task := model.DownloadTask{DeviceID: device.ID, PatternID: pattern.ID, Status: "downloading"}
		check(db.Create(&task).Error)
		local, remote := net.Pipe()
		dc := NewDeviceConnection(local, db, manager)
		dc.deviceID = device.ID
		dc.deviceCode = device.Code
		manager.Register(device.Code, dc)
		group.Add(2)
		go func() { defer group.Done(); defer local.Close(); worker.runTask(task.ID, device.ID) }()
		go func(id int) {
			defer group.Done()
			defer remote.Close()
			remote.SetDeadline(time.Now().Add(15 * time.Second))
			packet, e := ParsePacket(remote)
			if e != nil || packet.ParamNo != PNDownloadPatternCommand {
				t.Errorf("command %d: %v", id, e)
				return
			}
			dc.routePatternPacket(buildPatternResult(PNDownloadPatternCommand, 0, 1, 1))
			if id%10 == 0 {
				return
			}
			pkt, e := ParsePacket(remote)
			if e != nil || pkt.ParamNo != PNDownloadPatternData {
				t.Errorf("frame %d: %v", id, e)
				return
			}
			dc.routePatternPacket(buildPatternResult(PNCommunicationError, 0, 1, 1))
			result := byte(0)
			if id%10 == 1 {
				result = 1
			}
			dc.routePatternPacket(buildPatternResult(PNDownloadPatternData, result, 1, 1))
		}(i)
	}
	group.Wait()
	check(db.Create(&model.DownloadTask{DeviceID: 1, PatternID: pattern.ID, Status: "downloading"}).Error)
	check(worker.recoverInterrupted())
	for state, want := range map[string]int64{"completed": 80, "failed": 20, "paused": 1} {
		var count int64
		check(db.Table("transfer_history").Where("status=?", state).Count(&count).Error)
		if count != want {
			t.Errorf("%s: got %d want %d", state, count, want)
		}
	}
}
