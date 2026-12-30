package service

import (
	"boer-lan-server/internal/model"
	"errors"
	"net"
	"testing"
	"time"
)

func TestStalledWriteFailsAndSuppressesRetries(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	defer a.Close()
	cm := NewConnectionManager()
	dc := NewDeviceConnection(a, nil, cm)
	start := time.Now()
	if err := dc.writeRawPacket([]byte{1}); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("stalled write %v", err)
	}
	if err := dc.writeRawPacket([]byte{1}); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("retry %v", err)
	}
}
func TestBatchedTelemetryAndHandoff(t *testing.T) {
	db := contentionDB(t)
	if err := db.AutoMigrate(&model.DeviceRuntimeSession{}); err != nil {
		t.Fatal(err)
	}
	dev := model.Device{Code: "sample", Name: "test"}
	if err := db.Create(&dev).Error; err != nil {
		t.Fatal(err)
	}
	cm := NewConnectionManager()
	a, b := net.Pipe()
	defer b.Close()
	defer a.Close()
	dc := NewDeviceConnection(a, db, cm)
	dc.deviceCode, dc.deviceID, dc.batchTelemetry = dev.Code, dev.ID, true
	cm.Register(dev.Code, dc)
	check := func(want uint) {
		var d model.Device
		if err := db.First(&d, dev.ID).Error; err != nil || d.NeedleCountValue != want {
			t.Fatalf("count=%d expected=%d err=%v", d.NeedleCountValue, want, err)
		}
	}
	for i := 1; i <= 50; i++ {
		dc.updateDeviceRuntime(map[string]interface{}{"needle_count_value": uint(i)})
	}
	check(0)
	dc.flushTelemetry()
	check(50)
	dc.updateDeviceRuntime(map[string]interface{}{"needle_count_value": uint(90)})
	cm.Register(dev.Code, NewDeviceConnection(b, db, cm))
	dc.flushTelemetry()
	check(50)
}

func TestBackfillFastPathOnlySkipsCompleteMatches(t *testing.T) {
	db := contentionDB(t)
	record := model.ProductionRecord{DeviceID: 1, EmployeeID: 1, PatternID: 1, PatternName: "test", OrderNo: "order", Pieces: 2, UnitPrice: 3, RecordDate: time.Now()}
	if err := db.Create(&record).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := upsertSalaryRecordFromProduction(db, &record, false); err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		done, err := completeProductionRows(db, []model.ProductionRecord{record})
		if err != nil || done[record.ID] != want {
			t.Fatalf("expected complete=%v got %v err=%v", want, done, err)
		}
	}
	check(true)
	record.Pieces++
	check(false)
	record.Pieces--
	record.PatternID = 0
	check(false)
}
