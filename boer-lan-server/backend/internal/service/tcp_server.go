package service

import (
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"boer-lan-server/internal/model"

	"gorm.io/gorm"
)

const (
	TCPPort               = 38400
	ConnectionIdleTimeout = 2 * time.Minute
	OfflineCheckInterval  = 15 * time.Second
	OfflineProbeGrace     = 15 * time.Second
	ReconnectGracePeriod  = 5 * time.Second
	RealtimeQueryInterval = 10 * time.Second
)

// ConnectionManager 管理所有设备TCP连接
type ConnectionManager struct {
	mu    sync.RWMutex
	conns map[string]*DeviceConnection // key: deviceCode
}

func NewConnectionManager() *ConnectionManager {
	return &ConnectionManager{
		conns: make(map[string]*DeviceConnection),
	}
}

func (cm *ConnectionManager) Register(code string, dc *DeviceConnection) {
	cm.mu.Lock()
	old := cm.conns[code]
	cm.conns[code] = dc
	cm.mu.Unlock()

	// 如果已有旧连接，关闭它。跳过当前连接本身，避免误伤。
	if old != nil && old != dc {
		old.conn.Close()
	}
}

func (cm *ConnectionManager) Unregister(code string, dc *DeviceConnection) bool {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	current, ok := cm.conns[code]
	if !ok || current != dc {
		return false
	}
	delete(cm.conns, code)
	return true
}

func (cm *ConnectionManager) GetAll() []*DeviceConnection {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	list := make([]*DeviceConnection, 0, len(cm.conns))
	for _, dc := range cm.conns {
		list = append(list, dc)
	}
	return list
}

func (cm *ConnectionManager) Get(code string) *DeviceConnection {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.conns[code]
}

func (cm *ConnectionManager) HasBoundDevice(deviceID uint, code, mainboardSN string, exclude *DeviceConnection) bool {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	trimmedCode := strings.TrimSpace(code)
	trimmedMainboardSN := strings.TrimSpace(mainboardSN)
	for _, dc := range cm.conns {
		if dc == nil || dc == exclude {
			continue
		}
		if deviceID > 0 && dc.deviceID == deviceID {
			return true
		}
		if trimmedMainboardSN != "" && strings.TrimSpace(dc.deviceFlag) == trimmedMainboardSN {
			return true
		}
		if trimmedCode != "" && strings.TrimSpace(dc.deviceCode) == trimmedCode {
			return true
		}
	}
	return false
}

func (s *TCPServer) ConnectionManager() *ConnectionManager {
	return s.connMgr
}

// TCPServer TCP协议服务器
type TCPServer struct {
	db       *gorm.DB
	listener net.Listener
	connMgr  *ConnectionManager
	stopCh   chan struct{}
	once     sync.Once
}

func NewTCPServer(db *gorm.DB) *TCPServer {
	return &TCPServer{
		db:      db,
		connMgr: NewConnectionManager(),
		stopCh:  make(chan struct{}),
	}
}

// Start 启动TCP服务器
func (s *TCPServer) Start() {
	s.StartWithListener(nil)
}

// StartWithListener 使用启动早期已占用的监听端口；listener 为 nil 时自行监听。
func (s *TCPServer) StartWithListener(listener net.Listener) {
	s.listener = listener
	if err := s.ResetStaleDeviceStatuses(); err != nil {
		log.Printf("reset stale device statuses failed: %v", err)
	}
	go s.serve()
	go s.offlineChecker()
	go s.realtimeStatusQuerier()
}

// Stop 优雅关闭
func (s *TCPServer) Stop() {
	s.once.Do(func() {
		close(s.stopCh)
		if s.listener != nil {
			s.listener.Close()
		}
	})
}

func (s *TCPServer) serve() {
	if s.listener == nil {
		listener, err := net.Listen("tcp", fmt.Sprintf(":%d", TCPPort))
		if err != nil {
			emitTCPLog(s.db, "error", true, "[TCP] Failed to listen on port %d: %v", TCPPort, err)
			return
		}
		s.listener = listener
	}
	emitTCPLog(s.db, "info", true, "[TCP] Server listening on port %d", TCPPort)

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-s.stopCh:
				return
			default:
				emitTCPLog(s.db, "error", true, "[TCP] Accept error: %v", err)
				continue
			}
		}
		dc := NewDeviceConnection(conn, s.db, s.connMgr)
		go dc.Handle()
	}
}

// ResetStaleDeviceStatuses clears persisted powered-on states from a previous
// server process. Real devices will move back to idle/working as soon as they reconnect.
func (s *TCPServer) ResetStaleDeviceStatuses() error {
	closeDeviceRuntimeSessions(s.db, 0, time.Now(), "server-reset")
	return s.db.Model(&model.Device{}).
		Where("status <> ?", "offline").
		Update("status", "offline").Error
}

// offlineChecker 定时检查连接空闲超时的设备
func (s *TCPServer) offlineChecker() {
	ticker := time.NewTicker(OfflineCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			if err := s.reconcileOfflineStatuses(now); err != nil {
				log.Printf("[TCP] Offline reconciliation failed: %v", err)
			}
			for _, dc := range s.connMgr.GetAll() {
				if now.Sub(dc.lastHeartbeat) > ConnectionIdleTimeout {
					if dc.shouldCloseAfterIdleProbe(now) {
						emitTCPLog(s.db, "warn", true, "[TCP] Device %s connection idle timeout after probe, closing connection", dc.deviceCode)
						dc.conn.Close()
						continue
					}
					emitTCPLog(s.db, "warn", true, "[TCP] Device %s connection idle timeout, sending probe before close", dc.deviceCode)
					if err := dc.sendIdleProbe(); err != nil {
						emitTCPLog(s.db, "warn", true, "[TCP] Device %s idle probe failed, closing connection: %v", dc.deviceCode, err)
						dc.conn.Close()
					}
				}
			}
		}
	}
}

func (s *TCPServer) realtimeStatusQuerier() {
	ticker := time.NewTicker(RealtimeQueryInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			for _, dc := range s.connMgr.GetAll() {
				if err := dc.queryRealtimeStatus(); err != nil {
					emitTCPLog(s.db, "warn", false, "[TCP] Realtime status query failed: device=%s err=%v", dc.deviceCode, err)
				}
			}
		}
	}
}

// DisconnectCodes releases removed device sessions so re-registration does not
// continue writing to soft-deleted device rows until the server restarts.
func (cm *ConnectionManager) DisconnectCodes(codes []string) {
	var connections []*DeviceConnection
	cm.mu.Lock()
	for _, code := range codes {
		if dc := cm.conns[code]; dc != nil {
			connections = append(connections, dc)
			delete(cm.conns, code)
		}
	}
	cm.mu.Unlock()
	for _, dc := range connections {
		if dc.conn != nil {
			_ = dc.conn.Close()
		}
	}
}

// Revisit persisted states even after their socket has been removed. A recent
// protocol timestamp protects registration and reconnect grace periods.
func (s *TCPServer) reconcileOfflineStatuses(now time.Time) error {
	var devices []model.Device
	cutoff := now.Add(-ConnectionIdleTimeout - OfflineProbeGrace - ReconnectGracePeriod)
	if err := s.db.Select("id", "code", "mainboard_sn").Where("status <> ? AND updated_at < ? AND (last_protocol_at < ? OR last_protocol_at IS NULL)", "offline", cutoff, cutoff).Find(&devices).Error; err != nil {
		return err
	}
	for _, device := range devices {
		if s.connMgr.HasBoundDevice(device.ID, device.Code, device.MainboardSN, nil) {
			continue
		}
		if err := s.db.Model(&model.Device{}).Where("id = ? AND status <> ? AND updated_at < ? AND (last_protocol_at < ? OR last_protocol_at IS NULL)", device.ID, "offline", cutoff, cutoff).Update("status", "offline").Error; err != nil {
			return err
		}
		closeDeviceRuntimeSessions(s.db, device.ID, now, "offline-reconcile")
	}
	return nil
}
