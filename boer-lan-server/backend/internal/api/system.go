package api

import (
	"boer-lan-server/internal/model"
	"boer-lan-server/internal/service"
	"boer-lan-server/pkg/firewall"
	appversion "boer-lan-server/pkg/version"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/driver/sqlserver"
	"gorm.io/gorm"
)

type SystemHandler struct {
	db         *gorm.DB
	serverPort int
	firewallMu sync.Mutex
}

type ExternalDBConfig struct {
	DBType              string `json:"dbType"` // mysql, mssql
	Host                string `json:"host"`
	Port                int    `json:"port"`
	Username            string `json:"username"`
	Password            string `json:"password"`
	Database            string `json:"database"`
	Charset             string `json:"charset"`
	SyncIntervalMinutes int    `json:"syncIntervalMinutes"`
	Enabled             bool   `json:"enabled"`
	UpdatedAt           int64  `json:"updatedAt"`
}

const externalDBConfigKey = "external_db_config"
const externalDBLastSyncAtKey = "external_db_last_sync_at"
const debugOutputEnabledConfigKey = "debug_output_enabled"

func NewSystemHandler(db *gorm.DB, serverPort int) *SystemHandler {
	return &SystemHandler{
		db:         db,
		serverPort: serverPort,
	}
}

func requestIsLoopback(c *gin.Context) bool {
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		host = c.Request.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func requestIsLocalConsole(c *gin.Context) bool {
	if !requestIsLoopback(c) {
		return false
	}
	origin := strings.TrimSpace(c.GetHeader("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || host == "tauri.localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// GetFirewallStatus reports only the dedicated Boer LAN rules. It never disables
// or weakens the Windows firewall and is intentionally limited to the server PC.
func (h *SystemHandler) GetFirewallStatus(c *gin.Context) {
	if !requestIsLoopback(c) {
		c.JSON(http.StatusForbidden, gin.H{"code": 1, "message": "仅允许在服务端电脑上检查防火墙"})
		return
	}

	status := firewall.Inspect(h.serverPort, service.TCPPort)
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": status})
}

// RepairFirewall requests UAC elevation and recreates the two inbound TCP rules.
// The rules are restricted to LocalSubnet and do not expose the ports to Internet hosts.
func (h *SystemHandler) RepairFirewall(c *gin.Context) {
	if !requestIsLocalConsole(c) {
		c.JSON(http.StatusForbidden, gin.H{"code": 1, "message": "仅允许在服务端电脑上修复防火墙"})
		return
	}

	h.firewallMu.Lock()
	defer h.firewallMu.Unlock()

	status, err := firewall.Repair(h.serverPort, service.TCPPort)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"code":    1,
			"message": fmt.Sprintf("防火墙修复未完成：%v", err),
			"data":    status,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "防火墙规则修复成功",
		"data":    status,
	})
}

// GetServerInfo 获取服务器信息
func (h *SystemHandler) GetServerInfo(c *gin.Context) {
	primaryIP := pickPrimaryIPv4()
	var ips []string
	if primaryIP != "" {
		ips = []string{primaryIP}
	}

	// 获取工作目录
	workDir, _ := os.Getwd()

	// 获取数据目录
	dataDir := "./data"

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"ips":     ips,
			"port":    h.serverPort,
			"tcpPort": service.TCPPort,
			"workDir": workDir,
			"dataDir": dataDir,
			"os":      runtime.GOOS,
			"arch":    runtime.GOARCH,
			"version": appversion.Resolve(),
			"uptime":  time.Now().Unix(),
		},
	})
}

func pickPrimaryIPv4() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return ""
	}

	bestIP := ""
	bestScore := -1

	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		penalty := virtualInterfacePenalty(iface.Name)

		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok || ipnet.IP == nil {
				continue
			}

			ipv4 := ipnet.IP.To4()
			if ipv4 == nil || ipv4.IsLoopback() {
				continue
			}

			if isLinkLocalIPv4(ipv4) {
				continue
			}

			score := scoreIPv4(ipv4) - penalty
			if score > bestScore {
				bestScore = score
				bestIP = ipv4.String()
			}
		}
	}

	return bestIP
}

func isLinkLocalIPv4(ip net.IP) bool {
	ipv4 := ip.To4()
	return ipv4 != nil && ipv4[0] == 169 && ipv4[1] == 254
}

func scoreIPv4(ip net.IP) int {
	ipv4 := ip.To4()
	if ipv4 == nil {
		return 0
	}

	if ipv4[0] == 192 && ipv4[1] == 168 {
		return 300
	}
	if ipv4[0] == 10 {
		return 260
	}
	if ipv4[0] == 172 && ipv4[1] >= 16 && ipv4[1] <= 31 {
		return 240
	}
	if ip.IsPrivate() {
		return 220
	}
	if ip.IsGlobalUnicast() {
		return 120
	}

	return 0
}

func virtualInterfacePenalty(name string) int {
	lowered := strings.ToLower(strings.TrimSpace(name))
	if lowered == "" {
		return 0
	}

	keywords := []string{"virtual", "vmware", "vbox", "docker", "veth", "vethernet", "hyper-v", "tailscale", "tap", "tun", "utun", "hamachi", "zerotier", "wireguard"}
	for _, keyword := range keywords {
		if strings.Contains(lowered, keyword) {
			return 120
		}
	}

	return 0
}

// GetDebugLogs 获取调试日志
func (h *SystemHandler) GetDebugLogs(c *gin.Context) {
	h = NewSystemHandler(requestDB(c, h.db), h.serverPort)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit < 1 || limit > 1000 {
		limit = 1000
	}
	level := c.Query("level")

	var logs []model.DebugLog
	query := h.db.Order("created_at DESC").Limit(limit)

	if level != "" {
		query = query.Where("level = ?", level)
	}

	if err := query.Find(&logs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if queryFailed(c, nil) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": logs,
	})
}

// AddDebugLog 添加调试日志
func (h *SystemHandler) AddDebugLog(c *gin.Context) {
	var req struct {
		Level   string `json:"level" binding:"required"`
		Message string `json:"message" binding:"required"`
		Source  string `json:"source"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !h.isDebugOutputEnabled() {
		c.JSON(http.StatusOK, gin.H{
			"code":    0,
			"message": "调试输出已关闭",
		})
		return
	}

	log := model.DebugLog{
		Level:   req.Level,
		Message: req.Message,
		Source:  req.Source,
	}

	if err := h.db.Create(&log).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": log,
	})
}

func (h *SystemHandler) isDebugOutputEnabled() bool {
	var config model.ServerConfig
	if err := h.db.Where("key = ?", debugOutputEnabledConfigKey).First(&config).Error; err != nil {
		// 默认开启调试输出
		return true
	}

	value := strings.ToLower(strings.TrimSpace(config.Value))
	if value == "" {
		return true
	}
	switch value {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// ClearDebugLogs 清空调试日志
func (h *SystemHandler) ClearDebugLogs(c *gin.Context) {
	if err := h.db.Exec("DELETE FROM debug_logs").Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"msg":  "日志已清空",
	})
}

// GetServerConfig 获取服务器配置
func (h *SystemHandler) GetServerConfig(c *gin.Context) {
	key := c.Query("key")

	if key != "" {
		var config model.ServerConfig
		if err := h.db.Where("key = ?", key).First(&config).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				c.JSON(http.StatusNotFound, gin.H{"error": "配置项不存在"})
			} else {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			}
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"code": 0,
			"data": config,
		})
		return
	}

	var configs []model.ServerConfig
	if err := h.db.Find(&configs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": configs,
	})
}

// SetServerConfig 设置服务器配置
func (h *SystemHandler) SetServerConfig(c *gin.Context) {
	var req struct {
		Key   string `json:"key" binding:"required"`
		Value string `json:"value"`
		Desc  string `json:"desc"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Key == "shared_folder" && strings.TrimSpace(req.Value) != "" {
		req.Value = strings.TrimSpace(req.Value)
		if !filepath.IsAbs(req.Value) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请输入绝对路径"})
			return
		}
		if strings.ContainsAny(req.Value, "<>\"|?*\x00") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "路径包含非法字符"})
			return
		}
	}
	config := model.ServerConfig{
		Key:   req.Key,
		Value: req.Value,
		Desc:  req.Desc,
	}

	// 如果配置已存在则更新，否则创建
	var existing model.ServerConfig
	err := h.db.Where("key = ?", req.Key).First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		// 创建
		if err := h.db.Create(&config).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	} else if err == nil {
		// 更新
		if err := h.db.Model(&existing).Updates(map[string]interface{}{"value": req.Value, "desc": req.Desc}).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	} else {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if req.Key == debugOutputEnabledConfigKey {
		service.InvalidateDebugOutput(h.db)
	}
	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"msg":  "配置已保存",
	})
}

// ExecuteCommand 执行系统命令（用于辅助工具）
func (h *SystemHandler) ExecuteCommand(c *gin.Context) {
	var req struct {
		Command string   `json:"command" binding:"required"`
		Args    []string `json:"args"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 安全检查：只允许特定的命令
	allowedCommands := map[string]bool{
		"ipconfig": true,
		"ifconfig": true,
		"arp":      true,
		"ping":     true,
		"netstat":  true,
		"hostname": true,
		"control":  true,
		"tasklist": true,
	}

	if !allowedCommands[req.Command] {
		c.JSON(http.StatusForbidden, gin.H{"error": "不允许执行该命令"})
		return
	}

	cmd := exec.Command(req.Command, req.Args...)
	output, err := cmd.CombinedOutput()

	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"code": 1,
			"data": gin.H{
				"output": decodeCommandOutput(output),
				"error":  err.Error(),
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"output": decodeCommandOutput(output),
		},
	})
}

// GetNetworkInfo 获取网络信息
func (h *SystemHandler) GetNetworkInfo(c *gin.Context) {
	interfaces, err := net.Interfaces()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var networkInfo []gin.H
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		var ips []string
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok {
				ips = append(ips, ipnet.String())
			}
		}

		networkInfo = append(networkInfo, gin.H{
			"name":      iface.Name,
			"mac":       iface.HardwareAddr.String(),
			"flags":     iface.Flags.String(),
			"mtu":       iface.MTU,
			"addresses": ips,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": networkInfo,
	})
}

// PingDevice 测试设备连通性
func (h *SystemHandler) PingDevice(c *gin.Context) {
	ip := c.Query("ip")
	if ip == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "IP地址不能为空"})
		return
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("ping", "-n", "4", ip)
	} else {
		cmd = exec.Command("ping", "-c", "4", ip)
	}

	output, err := cmd.CombinedOutput()

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"output":  decodeCommandOutput(output),
			"success": err == nil,
		},
	})
}

// GetSystemStats 获取系统统计信息
func (h *SystemHandler) GetSystemStats(c *gin.Context) {
	h = NewSystemHandler(requestDB(c, h.db), h.serverPort)
	var deviceCount, userCount, operatorCount, employeeCount, groupCount int64
	if queryFailed(c, h.db.Model(&model.Device{}).Count(&deviceCount).Error) {
		return
	}
	if queryFailed(c, h.db.Model(&model.User{}).Count(&userCount).Error) {
		return
	}
	if queryFailed(c, h.db.Model(&model.Operator{}).Count(&operatorCount).Error) {
		return
	}
	if queryFailed(c, h.db.Model(&model.Employee{}).Count(&employeeCount).Error) {
		return
	}
	if queryFailed(c, h.db.Model(&model.Group{}).Count(&groupCount).Error) {
		return
	}

	var onlineDeviceCount int64
	if queryFailed(c, h.db.Model(&model.Device{}).Where("status IN ?", []string{"working", "idle"}).Count(&onlineDeviceCount).Error) {
		return
	}

	if queryFailed(c, nil) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"deviceCount":       deviceCount,
			"onlineDeviceCount": onlineDeviceCount,
			"userCount":         userCount,
			"employeeCount":     employeeCount,
			"operatorCount":     operatorCount,
			"groupCount":        groupCount,
		},
	})
}

func defaultExternalDBConfig() ExternalDBConfig {
	return ExternalDBConfig{
		DBType:              "mysql",
		Host:                "127.0.0.1",
		Port:                3306,
		Username:            "",
		Password:            "",
		Database:            "",
		Charset:             "utf8mb4",
		SyncIntervalMinutes: 30,
		Enabled:             false,
		UpdatedAt:           0,
	}
}

func normalizeExternalDBConfig(cfg *ExternalDBConfig) {
	cfg.DBType = strings.ToLower(strings.TrimSpace(cfg.DBType))
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.Username = strings.TrimSpace(cfg.Username)
	cfg.Database = strings.TrimSpace(cfg.Database)
	cfg.Charset = strings.TrimSpace(cfg.Charset)

	if cfg.DBType == "" {
		cfg.DBType = "mysql"
	}
	if cfg.Port <= 0 {
		if cfg.DBType == "mssql" {
			cfg.Port = 1433
		} else {
			cfg.Port = 3306
		}
	}
	if cfg.Charset == "" {
		cfg.Charset = "utf8mb4"
	}
	if cfg.SyncIntervalMinutes <= 0 {
		cfg.SyncIntervalMinutes = 30
	}
}

func validateExternalDBConfig(cfg ExternalDBConfig, requireCredential bool) error {
	if cfg.DBType != "mysql" && cfg.DBType != "mssql" {
		return errors.New("数据库类型仅支持 mysql 或 mssql")
	}
	if cfg.Host == "" || strings.ContainsAny(cfg.Host, " /\\?#@\t\n") {
		return errors.New("数据库地址不能为空且不能包含空格或URL路径")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return errors.New("数据库端口不合法")
	}
	if requireCredential {
		if cfg.Username == "" {
			return errors.New("登录名不能为空")
		}
		if cfg.Database == "" {
			return errors.New("数据库名不能为空")
		}
	}
	return nil
}

func (h *SystemHandler) loadExternalDBConfig() (ExternalDBConfig, error) {
	cfg := defaultExternalDBConfig()

	var record model.ServerConfig
	if err := h.db.Where("key = ?", externalDBConfigKey).First(&record).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return cfg, nil
		}
		return cfg, err
	}

	if err := json.Unmarshal([]byte(record.Value), &cfg); err != nil {
		return defaultExternalDBConfig(), err
	}
	normalizeExternalDBConfig(&cfg)
	return cfg, nil
}

func (h *SystemHandler) saveExternalDBConfig(cfg ExternalDBConfig) error {
	payload, err := json.Marshal(cfg)
	if err != nil {
		return err
	}

	record := model.ServerConfig{
		Key:   externalDBConfigKey,
		Value: string(payload),
		Desc:  "外部数据库连接配置",
	}

	var existing model.ServerConfig
	err = h.db.Where("key = ?", externalDBConfigKey).First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		return h.db.Create(&record).Error
	}
	if err != nil {
		return err
	}
	return h.db.Model(&existing).Updates(record).Error
}

// GetExternalDBConfig 获取外部数据库配置
func (h *SystemHandler) GetExternalDBConfig(c *gin.Context) {
	cfg, err := h.loadExternalDBConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取数据库配置失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": cfg,
	})
}

// GetExternalDBSyncStatus 获取外部数据库同步状态
func (h *SystemHandler) GetExternalDBSyncStatus(c *gin.Context) {
	cfg, err := h.loadExternalDBConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取数据库配置失败",
		})
		return
	}

	lastSyncUnix := int64(0)
	nextSyncUnix := int64(0)

	var record model.ServerConfig
	if err := h.db.Where("key = ?", externalDBLastSyncAtKey).First(&record).Error; err == nil {
		raw := strings.TrimSpace(record.Value)
		if raw != "" {
			if parsed, parseErr := time.Parse(time.RFC3339, raw); parseErr == nil {
				lastSyncUnix = parsed.Unix()
			} else {
				var ts int64
				if _, scanErr := fmt.Sscanf(raw, "%d", &ts); scanErr == nil && ts > 0 {
					lastSyncUnix = ts
				}
			}
		}
	}

	if cfg.SyncIntervalMinutes <= 0 {
		cfg.SyncIntervalMinutes = 30
	}
	if lastSyncUnix > 0 {
		nextSyncUnix = lastSyncUnix + int64(cfg.SyncIntervalMinutes*60)
	}

	status := "disabled"
	if cfg.Enabled {
		status = "waiting_first_sync"
		if lastSyncUnix > 0 {
			if time.Now().Unix() >= nextSyncUnix {
				status = "due"
			} else {
				status = "scheduled"
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"enabled":             cfg.Enabled,
			"dbType":              cfg.DBType,
			"syncIntervalMinutes": cfg.SyncIntervalMinutes,
			"lastSyncAt":          lastSyncUnix,
			"nextSyncAt":          nextSyncUnix,
			"status":              status,
		},
	})
}

func buildMSSQLDSN(cfg ExternalDBConfig) string {
	u := &url.URL{
		Scheme: "sqlserver",
		User:   url.UserPassword(cfg.Username, cfg.Password),
		Host:   fmt.Sprintf("%s:%d", cfg.Host, cfg.Port),
	}
	q := url.Values{}
	q.Set("database", cfg.Database)
	u.RawQuery = q.Encode()
	return u.String()
}

// SetExternalDBConfig 设置外部数据库配置
func (h *SystemHandler) SetExternalDBConfig(c *gin.Context) {
	var req ExternalDBConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	normalizeExternalDBConfig(&req)
	if err := validateExternalDBConfig(req, req.Enabled); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": err.Error(),
		})
		return
	}

	req.UpdatedAt = time.Now().Unix()
	if err := h.saveExternalDBConfig(req); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "保存数据库配置失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "配置已保存",
		"data":    req,
	})
}

// SyncExternalDBNow 手动触发一次外部数据库同步
func (h *SystemHandler) SyncExternalDBNow(c *gin.Context) {
	if err := service.RunExternalDBSyncOnce(h.db); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"code":    1,
			"message": "同步失败: " + err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "同步任务已执行",
	})
}

// TestExternalDBConnection 测试外部数据库连接
func (h *SystemHandler) TestExternalDBConnection(c *gin.Context) {
	var req ExternalDBConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	normalizeExternalDBConfig(&req)
	if err := validateExternalDBConfig(req, true); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": err.Error(),
		})
		return
	}

	switch req.DBType {
	case "mysql":
		dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=True&loc=Local",
			req.Username,
			req.Password,
			req.Host,
			req.Port,
			req.Database,
			req.Charset,
		)
		db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"code":    1,
				"message": "MySQL连接失败: " + err.Error(),
				"data": gin.H{
					"success": false,
				},
			})
			return
		}

		sqlDB, err := db.DB()
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"code":    1,
				"message": "获取MySQL连接失败: " + err.Error(),
				"data": gin.H{
					"success": false,
				},
			})
			return
		}
		defer sqlDB.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := sqlDB.PingContext(ctx); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"code":    1,
				"message": "MySQL连通性验证失败: " + err.Error(),
				"data": gin.H{
					"success": false,
				},
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"code":    0,
			"message": "MySQL连接成功",
			"data": gin.H{
				"success": true,
			},
		})
		return

	case "mssql":
		dsn := buildMSSQLDSN(req)
		db, err := gorm.Open(sqlserver.Open(dsn), &gorm.Config{})
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"code":    1,
				"message": "MSSQL连接失败: " + err.Error(),
				"data": gin.H{
					"success": false,
				},
			})
			return
		}

		sqlDB, err := db.DB()
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"code":    1,
				"message": "获取MSSQL连接失败: " + err.Error(),
				"data": gin.H{
					"success": false,
				},
			})
			return
		}
		defer sqlDB.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := sqlDB.PingContext(ctx); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"code":    1,
				"message": "MSSQL连通性验证失败: " + err.Error(),
				"data": gin.H{
					"success": false,
				},
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"code":    0,
			"message": "MSSQL连接成功",
			"data": gin.H{
				"success": true,
			},
		})
		return
	default:
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "不支持的数据库类型",
		})
	}
}

func decodeCommandOutput(output []byte) string {
	if utf8.Valid(output) {
		return string(output)
	}
	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(output)
	if err == nil {
		return string(decoded)
	}
	return strings.ToValidUTF8(string(output), "�")
}
