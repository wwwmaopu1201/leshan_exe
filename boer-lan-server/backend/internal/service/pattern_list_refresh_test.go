package service

import (
	"net"
	"testing"
	"time"

	"boer-lan-server/internal/model"
)

func TestPatternListLastSuccessfulUpdate(t *testing.T) {
	db := openTCPConnectionTestDB(t, "pattern_list_last_update")
	if err := db.AutoMigrate(&model.DevicePatternFile{}); err != nil {
		t.Fatal(err)
	}
	device := model.Device{Code: "on-demand", Name: "Device"}
	if err := db.Create(&device).Error; err != nil {
		t.Fatal(err)
	}
	local, remote := net.Pipe()
	defer local.Close()
	defer remote.Close()
	manager := NewConnectionManager()
	dc := NewDeviceConnection(local, db, manager)
	dc.deviceID, dc.deviceCode = device.ID, device.Code
	manager.Register(device.Code, dc)
	transfer := NewPatternTransferService(db, manager)

	for _, entries := range [][]PatternListEntry{{{PatternNo: 7, FileName: "sample.ntp"}}, {}} {
		done := make(chan error, 1)
		go func() { _, err := transfer.RefreshDevicePatternFiles(device); done <- err }()
		remote.SetReadDeadline(time.Now().Add(time.Second))
		packet, err := ParsePacket(remote)
		if err != nil || packet.ParamNo != PNReadPatternList {
			t.Fatalf("read list command: %v", err)
		}
		for _, reply := range buildPatternListResponse(PNReadPatternList, entries, true) {
			dc.routePatternPacket(reply)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("refresh did not complete")
		}
		if err := db.First(&device, device.ID).Error; err != nil {
			t.Fatal(err)
		}
		if device.PatternListUpdatedAt == nil {
			t.Fatal("successful refresh must persist time, including empty lists")
		}
		var count int64
		db.Model(&model.DevicePatternFile{}).Where("device_id = ?", device.ID).Count(&count)
		if count != int64(len(entries)) {
			t.Fatalf("snapshot count: got %d want %d", count, len(entries))
		}
	}
	// A user-requested upload still reads a fresh list before requesting the file.
	uploaded := make(chan error, 1)
	go func() {
		_, err := transfer.UploadPatternFromDevice(device, model.DevicePatternFile{PatternNo: 7, FileName: "sample.ntp"}, 1)
		uploaded <- err
	}()
	remote.SetReadDeadline(time.Now().Add(time.Second))
	packet, err := ParsePacket(remote)
	if err != nil || packet.ParamNo != PNReadPatternList {
		t.Fatalf("upload must refresh list first: %v", err)
	}
	for _, reply := range buildPatternListResponse(PNReadPatternList, []PatternListEntry{{PatternNo: 7, FileName: "sample.ntp"}}, true) {
		dc.routePatternPacket(reply)
	}
	packet, err = ParsePacket(remote)
	if err != nil || packet.ParamNo != PNUploadPatternCommand {
		t.Fatalf("missing upload command: %v", err)
	}
	dc.routePatternPacket(buildPatternCommand(PNUploadPatternCommand, []byte{1}))
	select {
	case err := <-uploaded:
		if err == nil {
			t.Fatal("expected device refusal")
		}
	case <-time.After(time.Second):
		t.Fatal("upload did not handle refusal")
	}
	db.First(&device, device.ID)
	last := *device.PatternListUpdatedAt
	remote.Close()
	if _, err := transfer.RefreshDevicePatternFiles(device); err == nil {
		t.Fatal("expected failed request")
	}
	db.First(&device, device.ID)
	if !device.PatternListUpdatedAt.Equal(last) {
		t.Fatal("failed refresh changed last successful time")
	}
}
