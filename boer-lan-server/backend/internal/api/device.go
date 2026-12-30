package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"boer-lan-server/internal/model"
	"boer-lan-server/internal/service"
	"boer-lan-server/pkg/dbretry"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type DeviceHandler struct {
	db      *gorm.DB
	connMgr *service.ConnectionManager
}

func NewDeviceHandler(db *gorm.DB, connMgr ...*service.ConnectionManager) *DeviceHandler {
	handler := &DeviceHandler{db: db}
	if len(connMgr) > 0 {
		handler.connMgr = connMgr[0]
	}
	return handler
}

func normalizeDeviceType(value string) string {
	return strings.TrimSpace(value)
}

func normalizeElectricControlType(value string) string {
	return strings.TrimSpace(value)
}

func normalizeDeviceStatus(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "working":
		return "working"
	case "offline":
		return "offline"
	case "idle", "online", "alarm", "":
		return "idle"
	default:
		return "idle"
	}
}

func isAllowedDeviceStatus(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "idle", "working", "offline":
		return true
	default:
		return false
	}
}

func (h *DeviceHandler) upsertDeviceTypeCatalog(value string) error {
	value = normalizeDeviceType(value)
	if value == "" {
		return nil
	}
	return saveCatalogEntry(h.db, "device_type_catalogs", value, 50, false)
}

func (h *DeviceHandler) loadDeviceTypeCatalogValues() ([]string, error) {
	values := make([]string, 0)
	if err := h.db.Model(&model.DeviceTypeCatalog{}).Order("value ASC").Pluck("value", &values).Error; err != nil {
		return nil, err
	}
	return values, nil
}

func sortDeviceTypes(values []string) []string {
	unique := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = normalizeDeviceType(value)
		if value != "" {
			unique[value] = struct{}{}
		}
	}

	result := make([]string, 0, len(unique))
	for value := range unique {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func (h *DeviceHandler) upsertElectricControlTypeCatalog(value string) error {
	value = normalizeElectricControlType(value)
	if value == "" {
		return nil
	}
	return saveCatalogEntry(h.db, "electric_control_type_catalogs", value, 100, false)
}

func (h *DeviceHandler) loadElectricControlTypeCatalogValues() ([]string, error) {
	values := make([]string, 0)
	if err := h.db.Model(&model.ElectricControlTypeCatalog{}).Order("value ASC").Pluck("value", &values).Error; err != nil {
		return nil, err
	}
	return values, nil
}

func sortElectricControlTypes(values []string) []string {
	unique := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = normalizeElectricControlType(value)
		if value != "" {
			unique[value] = struct{}{}
		}
	}

	result := make([]string, 0, len(unique))
	for value := range unique {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func findTotalGroup(db *gorm.DB) (*model.Group, error) {
	var group model.Group
	if err := db.Where("name = ?", "总分组").Order("id ASC").First(&group).Error; err != nil {
		return nil, err
	}
	return &group, nil
}

func ensureGroupsUnderTotalIfExists(db *gorm.DB) (*model.Group, error) {
	root, err := findTotalGroup(db)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if root.ParentID != nil {
		if err := db.Model(&model.Group{}).Where("id = ?", root.ID).Update("parent_id", nil).Error; err != nil {
			return nil, err
		}
		root.ParentID = nil
	}
	// This helper is used by polling GET endpoints. A zero-row UPDATE still
	// starts a write transaction, so check before acquiring the writer.
	var pending int64
	if err := db.Model(&model.Group{}).Where("parent_id IS NULL AND id <> ?", root.ID).Count(&pending).Error; err != nil {
		return nil, err
	}
	if pending > 0 {
		if err := db.Model(&model.Group{}).
			Where("parent_id IS NULL AND id <> ?", root.ID).
			Update("parent_id", root.ID).Error; err != nil {
			return nil, err
		}
	}
	return root, nil
}

func requireTotalGroup(db *gorm.DB) (*model.Group, error) {
	root, err := ensureGroupsUnderTotalIfExists(db)
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return root, nil
}

func applyDeviceGroupParentScope(query *gorm.DB, parentID *uint) *gorm.DB {
	if parentID == nil {
		return query.Where("parent_id IS NULL")
	}
	return query.Where("parent_id = ?", *parentID)
}

func (h *DeviceHandler) isDescendantGroup(groupID uint, potentialDescendantID uint) bool {
	var groups []model.Group
	if err := h.db.Select("id", "parent_id").Find(&groups).Error; err != nil {
		return false
	}

	childMap := make(map[uint][]uint)
	for _, group := range groups {
		if group.ParentID == nil {
			continue
		}
		childMap[*group.ParentID] = append(childMap[*group.ParentID], group.ID)
	}

	queue := []uint{groupID}
	visited := map[uint]bool{groupID: true}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, child := range childMap[current] {
			if child == potentialDescendantID {
				return true
			}
			if !visited[child] {
				visited[child] = true
				queue = append(queue, child)
			}
		}
	}
	return false
}

func (h *DeviceHandler) getCurrentUserScope(c *gin.Context) userGroupScope {
	userID := c.GetUint("userId")
	if userID == 0 {
		return userGroupScope{All: true}
	}

	scope, err := loadUserGroupScope(h.db, userID, c.GetString("role"))
	if err != nil {
		return userGroupScope{All: false, GroupIDs: nil}
	}
	return scope
}

func (h *DeviceHandler) canAccessGroup(scope userGroupScope, groupID *uint) bool {
	if scope.All {
		return true
	}
	if groupID == nil {
		return false
	}
	return containsGroupID(scope.GroupIDs, *groupID)
}

func (h *DeviceHandler) canAccessDevice(scope userGroupScope, device model.Device) bool {
	return h.canAccessGroup(scope, device.GroupID)
}

func buildVisibleGroupSet(groups []model.Group, allowedGroupIDs []uint) map[uint]struct{} {
	groupMap := make(map[uint]model.Group, len(groups))
	for _, group := range groups {
		groupMap[group.ID] = group
	}

	visibleSet := make(map[uint]struct{})
	for _, groupID := range normalizeGroupIDs(allowedGroupIDs) {
		current := groupID
		for {
			if _, exists := visibleSet[current]; exists {
				break
			}
			visibleSet[current] = struct{}{}
			group, ok := groupMap[current]
			if !ok || group.ParentID == nil {
				break
			}
			current = *group.ParentID
		}
	}
	return visibleSet
}

func (h *DeviceHandler) buildScopedTree(allowedGroupIDs []uint) []gin.H {
	allowedGroupIDs = normalizeGroupIDs(allowedGroupIDs)
	if len(allowedGroupIDs) == 0 {
		return []gin.H{}
	}

	var groups []model.Group
	h.db.Order("sort_order ASC, id ASC").Find(&groups)
	if len(groups) == 0 {
		return []gin.H{}
	}

	allowedSet := make(map[uint]struct{}, len(allowedGroupIDs))
	for _, groupID := range allowedGroupIDs {
		allowedSet[groupID] = struct{}{}
	}
	visibleSet := buildVisibleGroupSet(groups, allowedGroupIDs)

	parentGroups := make(map[uint][]model.Group)
	for _, group := range groups {
		parentKey := uint(0)
		if group.ParentID != nil {
			parentKey = *group.ParentID
		}
		parentGroups[parentKey] = append(parentGroups[parentKey], group)
	}

	var devices []model.Device
	h.db.Where("group_id IN ?", allowedGroupIDs).
		Order("sort_order ASC, code ASC, id ASC").
		Find(&devices)

	devicesByGroup := make(map[uint][]model.Device)
	for _, device := range devices {
		if device.GroupID == nil {
			continue
		}
		devicesByGroup[*device.GroupID] = append(devicesByGroup[*device.GroupID], device)
	}

	var buildGroupNodes func(parentID *uint) []gin.H
	buildGroupNodes = func(parentID *uint) []gin.H {
		parentKey := uint(0)
		if parentID != nil {
			parentKey = *parentID
		}

		nodes := make([]gin.H, 0)
		for _, group := range parentGroups[parentKey] {
			if _, visible := visibleSet[group.ID]; !visible {
				continue
			}

			children := buildGroupNodes(&group.ID)
			if _, directAllowed := allowedSet[group.ID]; directAllowed {
				if deviceNodes := h.buildDeviceNodes(devicesByGroup[group.ID]); len(deviceNodes) > 0 {
					children = append(children, deviceNodes...)
				}
			}

			node := gin.H{
				"id":        group.ID,
				"label":     group.Name,
				"parentId":  group.ParentID,
				"sortOrder": group.SortOrder,
			}
			if len(children) > 0 {
				node["children"] = children
			}
			nodes = append(nodes, node)
		}
		return nodes
	}

	return h.withDeviceTreeRoots(buildGroupNodes(nil), nil)
}

func (h *DeviceHandler) GetDeviceTree(c *gin.Context) {
	if _, err := ensureGroupsUnderTotalIfExists(h.db); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取分组失败",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if !scope.All {
		c.JSON(http.StatusOK, gin.H{
			"code":    0,
			"data":    h.buildScopedTree(scope.GroupIDs),
			"message": "success",
		})
		return
	}

	root, err := requireTotalGroup(h.db)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "总分组不存在",
		})
		return
	}

	var groups []model.Group
	h.db.
		Preload("Devices", func(db *gorm.DB) *gorm.DB { return db.Order("sort_order ASC, code ASC, id ASC") }).
		Where("id = ?", root.ID).
		Order("sort_order ASC, id ASC").
		Find(&groups)

	var ungroupedDevices []model.Device
	_ = h.db.Where("group_id IS NULL").Order("code ASC").Find(&ungroupedDevices).Error
	tree := h.withDeviceTreeRoots(h.buildTree(groups), h.buildDeviceNodes(ungroupedDevices))

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    tree,
		"message": "success",
	})
}

func (h *DeviceHandler) withDeviceTreeRoots(groupNodes []gin.H, ungroupedDeviceNodes []gin.H) []gin.H {
	if groupNodes == nil {
		groupNodes = []gin.H{}
	}
	if ungroupedDeviceNodes == nil {
		ungroupedDeviceNodes = []gin.H{}
	}
	ungroupedNode := gin.H{
		"id":        "ungrouped",
		"label":     "未分组设备",
		"type":      "group",
		"isVirtual": true,
		"children":  ungroupedDeviceNodes,
	}

	totalNode := gin.H{
		"id":        "all",
		"label":     "总分组",
		"type":      "group",
		"isVirtual": true,
		"children":  groupNodes,
	}
	if len(groupNodes) == 1 && isTotalGroupTreeNode(groupNodes[0]) {
		totalNode = groupNodes[0]
		totalNode["label"] = "总分组"
		totalNode["type"] = "group"
	}

	return []gin.H{ungroupedNode, totalNode}
}

func isTotalGroupTreeNode(node gin.H) bool {
	label, _ := node["label"].(string)
	if strings.TrimSpace(label) == "总分组" {
		return true
	}
	name, _ := node["name"].(string)
	return strings.TrimSpace(name) == "总分组"
}

func (h *DeviceHandler) buildDeviceNodes(devices []model.Device) []gin.H {
	nodes := make([]gin.H, 0, len(devices))
	for _, d := range devices {
		label := resolveDeviceDisplayName(d.Name, d.InitialName, d.Code)
		if strings.TrimSpace(d.EmployeeName) != "" {
			label = label + "（" + strings.TrimSpace(d.EmployeeName) + "）"
		}
		nodes = append(nodes, gin.H{
			"id":                  d.ID,
			"label":               label,
			"name":                resolveDeviceDisplayName(d.Name, d.InitialName, d.Code),
			"type":                "device",
			"status":              normalizeDeviceStatus(d.Status),
			"model":               d.ModelName,
			"electricControlType": d.ElectricControlType,
			"ip":                  d.IP,
			"groupId":             d.GroupID,
			"employeeCode":        d.EmployeeCode,
			"employeeName":        d.EmployeeName,
		})
	}
	return nodes
}

func (h *DeviceHandler) buildTree(groups []model.Group) []gin.H {
	result := make([]gin.H, 0)
	for _, g := range groups {
		node := gin.H{
			"id":        g.ID,
			"label":     g.Name,
			"parentId":  g.ParentID,
			"sortOrder": g.SortOrder,
		}

		// Get children
		var children []model.Group
		h.db.
			Preload("Devices", func(db *gorm.DB) *gorm.DB { return db.Order("sort_order ASC, code ASC, id ASC") }).
			Where("parent_id = ?", g.ID).
			Order("sort_order ASC, id ASC").
			Find(&children)
		childNodes := make([]gin.H, 0, len(children)+len(g.Devices))
		if len(children) > 0 {
			childNodes = append(childNodes, h.buildTree(children)...)
		}
		if len(g.Devices) > 0 {
			childNodes = append(childNodes, h.buildDeviceNodes(g.Devices)...)
		}
		if len(childNodes) > 0 {
			node["children"] = childNodes
		}

		result = append(result, node)
	}
	return result
}

func resolveDeviceDisplayName(name, initialName, code string) string {
	name = strings.TrimSpace(name)
	initialName = strings.TrimSpace(initialName)
	code = strings.TrimSpace(code)

	if name != "" && name != initialName && !isPlaceholderDisplayName(name, code) {
		return name
	}
	if initialName != "" && !isPlaceholderDisplayName(initialName, code) {
		return initialName
	}
	if code != "" {
		return code
	}
	if name != "" {
		return name
	}
	return initialName
}

func isPlaceholderDisplayName(value, code string) bool {
	value = strings.TrimSpace(value)
	code = strings.TrimSpace(code)
	if value == "" {
		return false
	}
	if strings.HasPrefix(value, "待识别设备") {
		return true
	}
	if code != "" && value == "设备 "+code {
		return true
	}
	return false
}

func (h *DeviceHandler) GetDeviceList(c *gin.Context) {
	scoped := *h
	scoped.db = requestDB(c, h.db)
	h = &scoped
	var devices []model.Device
	query := h.db.Preload("Group")
	scope := h.getCurrentUserScope(c)
	if !scope.All {
		if len(scope.GroupIDs) == 0 {
			if queryFailed(c, nil) {
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"code": 0,
				"data": gin.H{
					"list":  []gin.H{},
					"total": 0,
				},
				"message": "success",
			})
			return
		}
		query = query.Where("group_id IN ?", scope.GroupIDs)
	}

	// Search
	if value := strings.TrimSpace(c.Query("type")); value != "" {
		query = query.Where("type = ?", value)
	}
	if value := strings.TrimSpace(c.Query("electricControlType")); value != "" {
		query = query.Where("electric_control_type = ?", value)
	}
	if name := strings.TrimSpace(c.Query("name")); name != "" {
		query = query.Where("name LIKE ? OR initial_name LIKE ?", "%"+name+"%", "%"+name+"%")
	}
	if keyword := c.Query("keyword"); keyword != "" {
		like := "%" + strings.TrimSpace(keyword) + "%"
		query = query.Where(
			"name LIKE ? OR initial_name LIKE ? OR code LIKE ? OR type LIKE ? OR electric_control_type LIKE ? OR model_name LIKE ? OR ip LIKE ? OR employee_code LIKE ? OR employee_name LIKE ? OR mainboard_sn LIKE ? OR remark LIKE ? OR current_pattern_name LIKE ? OR alarm_code LIKE ?",
			like,
			like,
			like,
			like,
			like,
			like,
			like,
			like,
			like,
			like,
			like,
			like,
			like,
		)
	}

	// Filter by status
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}

	// Filter by group
	if groupId := c.Query("groupId"); groupId != "" {
		query = query.Where("group_id = ?", groupId)
	}

	// Filter by create date
	if startDate := strings.TrimSpace(c.Query("startDate")); startDate != "" {
		query = query.Where("DATE(created_at) >= ?", startDate)
	}
	if endDate := strings.TrimSpace(c.Query("endDate")); endDate != "" {
		query = query.Where("DATE(created_at) <= ?", endDate)
	}

	// Pagination
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}
	if pageSize > 2000 {
		pageSize = 2000
	}
	offset := (page - 1) * pageSize

	var total int64
	if queryFailed(c, query.Model(&model.Device{}).Count(&total).Error) {
		return
	}
	if queryFailed(c, query.Order("group_id IS NULL DESC").
		Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&devices).Error) {
		return
	}

	groupNameByID := make(map[uint]string)
	var groupIDs []uint
	for _, device := range devices {
		if device.GroupID != nil {
			groupIDs = append(groupIDs, *device.GroupID)
		}
	}
	if len(groupIDs) > 0 {
		var groups []model.Group
		if err := h.db.Select("id", "name").Where("id IN ?", normalizeGroupIDs(groupIDs)).Find(&groups).Error; err == nil {
			for _, group := range groups {
				groupNameByID[group.ID] = group.Name
			}
		}
	}

	list := make([]gin.H, 0)
	for _, d := range devices {
		displayName := resolveDeviceDisplayName(d.Name, d.InitialName, d.Code)
		item := gin.H{
			"id":                  d.ID,
			"code":                d.Code,
			"name":                d.Name,
			"displayName":         displayName,
			"initialName":         d.InitialName,
			"type":                d.Type,
			"electricControlType": d.ElectricControlType,
			"model":               d.ModelName,
			"employeeCode":        d.EmployeeCode,
			"employeeName":        d.EmployeeName,
			"mainboardSn":         d.MainboardSN,
			"identifiedBy":        d.IdentifiedBy,
			"remark":              d.Remark,
			"ip":                  d.IP,
			"status":              normalizeDeviceStatus(d.Status),
			"currentPatternNo":    d.CurrentPatternNo,
			"currentPatternName":  d.CurrentPatternName,
			"alarmCode":           d.AlarmCode,
			"currentSpeed":        d.CurrentSpeed,
			"maxSpeedValue":       d.MaxSpeedValue,
			"productionTotal":     d.ProductionTotal,
			"productionCurrent":   d.ProductionCurrent,
			"bottomThreadTotal":   d.BottomThreadTotal,
			"bottomThreadRemain":  d.BottomThreadRemain,
			"needleCountValue":    d.NeedleCountValue,
			"sewingRangeX":        d.SewingRangeX,
			"sewingRangeY":        d.SewingRangeY,
			"highPointValue":      d.HighPointValue,
			"lowPointValue":       d.LowPointValue,
			"lastProtocolAt":      formatNullableTime(d.LastProtocolAt),
			"groupId":             d.GroupID,
			"sortOrder":           d.SortOrder,
			"createTime":          d.CreatedAt.Format("2006-01-02 15:04:05"),
		}
		groupName := ""
		if d.Group != nil {
			groupName = d.Group.Name
		} else if d.GroupID != nil {
			groupName = groupNameByID[*d.GroupID]
		}
		if groupName != "" {
			item["group"] = groupName
			item["groupName"] = groupName
		}
		list = append(list, item)
	}

	if queryFailed(c, nil) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"list":  list,
			"total": total,
		},
		"message": "success",
	})
}

func (h *DeviceHandler) GetDevice(c *gin.Context) {
	id := c.Param("id")
	var device model.Device
	if err := h.db.Preload("Group").First(&device, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if !h.canAccessDevice(scope, device) {
		c.JSON(http.StatusForbidden, gin.H{
			"code":    403,
			"message": "无权访问该设备",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    device,
		"message": "success",
	})
}

func (h *DeviceHandler) GetDeviceTypes(c *gin.Context) {
	types := make([]string, 0)
	query := h.db.Model(&model.Device{}).Where("type <> ''")
	scope := h.getCurrentUserScope(c)
	if !scope.All {
		if len(scope.GroupIDs) == 0 {
			c.JSON(http.StatusOK, gin.H{
				"code": 0,
				"data": sortDeviceTypes(nil),
			})
			return
		}
		query = query.Where("group_id IN ?", scope.GroupIDs)
	}

	if err := query.Distinct("type").Pluck("type", &types).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "查询设备类型失败",
		})
		return
	}
	catalogTypes, err := h.loadDeviceTypeCatalogValues()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "查询设备类型失败",
		})
		return
	}
	types = append(types, catalogTypes...)

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": sortDeviceTypes(types),
	})
}

func (h *DeviceHandler) GetDeviceTypeSummary(c *gin.Context) {
	scope := h.getCurrentUserScope(c)
	query := h.db.Model(&model.Device{}).Where("type <> ''")
	if !scope.All {
		if len(scope.GroupIDs) == 0 {
			query = query.Where("1 = 0")
		} else {
			query = query.Where("group_id IN ?", scope.GroupIDs)
		}
	}
	if keyword := strings.TrimSpace(c.Query("keyword")); keyword != "" {
		query = query.Where("type LIKE ?", "%"+keyword+"%")
	}

	var rows []struct {
		Value       string
		DeviceCount int64
		UpdateTime  string
	}
	if err := query.
		Select("type as value, COUNT(*) as device_count, MAX(updated_at) as update_time").
		Group("type").
		Order("device_count DESC, value ASC").
		Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "查询设备类型汇总失败",
		})
		return
	}

	summaryMap := make(map[string]gin.H, len(rows)+1)
	for _, row := range rows {
		value := normalizeDeviceType(row.Value)
		if value == "" {
			continue
		}
		updateTime := strings.TrimSpace(row.UpdateTime)
		if updateTime == "" {
			updateTime = "-"
		}
		summaryMap[value] = gin.H{
			"value":       value,
			"deviceCount": row.DeviceCount,
			"updateTime":  updateTime,
		}
	}

	catalogValues, err := h.loadDeviceTypeCatalogValues()
	if err != nil {
		catalogValues = nil
	}
	for _, value := range catalogValues {
		value = normalizeDeviceType(value)
		if value == "" {
			continue
		}
		if keyword := strings.TrimSpace(c.Query("keyword")); keyword != "" && !strings.Contains(value, keyword) {
			continue
		}
		if _, exists := summaryMap[value]; !exists {
			summaryMap[value] = gin.H{
				"value":       value,
				"deviceCount": int64(0),
				"updateTime":  "-",
			}
		}
	}

	list := make([]gin.H, 0, len(summaryMap))
	for _, item := range summaryMap {
		list = append(list, item)
	}
	sort.Slice(list, func(i, j int) bool {
		leftCount := list[i]["deviceCount"].(int64)
		rightCount := list[j]["deviceCount"].(int64)
		if leftCount != rightCount {
			return leftCount > rightCount
		}
		return list[i]["value"].(string) < list[j]["value"].(string)
	})

	sortCatalogSummary(h.db, "device_type_catalogs", list)
	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": list,
	})
}

func (h *DeviceHandler) CreateDeviceType(c *gin.Context) {
	var req struct {
		Value string `json:"value" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}
	value := normalizeDeviceType(req.Value)
	if value == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备类型不能为空",
		})
		return
	}
	if err := saveCatalogEntry(h.db, "device_type_catalogs", value, 50, true); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    gin.H{"value": value},
		"message": "success",
	})
}

func (h *DeviceHandler) RenameDeviceType(c *gin.Context) {
	var req struct {
		OldValue string `json:"oldValue" binding:"required"`
		NewValue string `json:"newValue" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}
	oldValue := normalizeDeviceType(req.OldValue)
	newValue := normalizeDeviceType(req.NewValue)
	if oldValue == "" || newValue == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备类型不能为空",
		})
		return
	}
	if oldValue == newValue {
		c.JSON(http.StatusOK, gin.H{
			"code":    0,
			"data":    gin.H{"affected": 0},
			"message": "success",
		})
		return
	}

	var affected int64
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := saveCatalogEntry(tx, "device_type_catalogs", newValue, 50, true); err != nil {
			return err
		}
		result := tx.Model(&model.Device{}).Where("type = ?", oldValue).Update("type", newValue)
		if result.Error != nil {
			return result.Error
		}
		affected = result.RowsAffected
		if err := tx.Where("value = ?", oldValue).Delete(&model.DeviceTypeCatalog{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "更新设备类型失败",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    gin.H{"affected": affected},
		"message": "success",
	})
}

func (h *DeviceHandler) DeleteDeviceType(c *gin.Context) {
	var req struct {
		Value string `json:"value" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}
	value := normalizeDeviceType(req.Value)
	if value == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备类型不能为空",
		})
		return
	}

	var affected int64
	err := h.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.Device{}).Where("type = ?", value).Update("type", "")
		if result.Error != nil {
			return result.Error
		}
		affected = result.RowsAffected
		if err := tx.Where("value = ?", value).Delete(&model.DeviceTypeCatalog{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "删除设备类型失败",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    gin.H{"affected": affected},
		"message": "success",
	})
}

func (h *DeviceHandler) GetElectricControlTypes(c *gin.Context) {
	types := make([]string, 0)
	query := h.db.Model(&model.Device{}).Where("electric_control_type <> ''")
	scope := h.getCurrentUserScope(c)
	if !scope.All {
		if len(scope.GroupIDs) == 0 {
			c.JSON(http.StatusOK, gin.H{
				"code": 0,
				"data": sortElectricControlTypes(nil),
			})
			return
		}
		query = query.Where("group_id IN ?", scope.GroupIDs)
	}

	if err := query.Distinct("electric_control_type").Pluck("electric_control_type", &types).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "查询电控类型失败",
		})
		return
	}
	catalogTypes, err := h.loadElectricControlTypeCatalogValues()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "查询电控类型失败",
		})
		return
	}
	types = append(types, catalogTypes...)

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": sortElectricControlTypes(types),
	})
}

func (h *DeviceHandler) GetElectricControlTypeSummary(c *gin.Context) {
	scope := h.getCurrentUserScope(c)
	query := h.db.Model(&model.Device{}).Where("electric_control_type <> ''")
	if !scope.All {
		if len(scope.GroupIDs) == 0 {
			query = query.Where("1 = 0")
		} else {
			query = query.Where("group_id IN ?", scope.GroupIDs)
		}
	}
	if keyword := strings.TrimSpace(c.Query("keyword")); keyword != "" {
		query = query.Where("electric_control_type LIKE ?", "%"+keyword+"%")
	}

	var rows []struct {
		Value       string
		DeviceCount int64
		UpdateTime  string
	}
	if err := query.
		Select("electric_control_type as value, COUNT(*) as device_count, MAX(updated_at) as update_time").
		Group("electric_control_type").
		Order("device_count DESC, value ASC").
		Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "查询电控类型汇总失败",
		})
		return
	}

	summaryMap := make(map[string]gin.H, len(rows))
	for _, row := range rows {
		value := normalizeElectricControlType(row.Value)
		if value == "" {
			continue
		}
		updateTime := strings.TrimSpace(row.UpdateTime)
		if updateTime == "" {
			updateTime = "-"
		}
		summaryMap[value] = gin.H{
			"value":       value,
			"deviceCount": row.DeviceCount,
			"updateTime":  updateTime,
		}
	}

	catalogValues, err := h.loadElectricControlTypeCatalogValues()
	if err != nil {
		catalogValues = nil
	}
	for _, value := range catalogValues {
		value = normalizeElectricControlType(value)
		if value == "" {
			continue
		}
		if keyword := strings.TrimSpace(c.Query("keyword")); keyword != "" && !strings.Contains(value, keyword) {
			continue
		}
		if _, exists := summaryMap[value]; !exists {
			summaryMap[value] = gin.H{
				"value":       value,
				"deviceCount": int64(0),
				"updateTime":  "-",
			}
		}
	}

	list := make([]gin.H, 0, len(summaryMap))
	for _, item := range summaryMap {
		list = append(list, item)
	}
	sort.Slice(list, func(i, j int) bool {
		leftCount := list[i]["deviceCount"].(int64)
		rightCount := list[j]["deviceCount"].(int64)
		if leftCount != rightCount {
			return leftCount > rightCount
		}
		return list[i]["value"].(string) < list[j]["value"].(string)
	})

	sortCatalogSummary(h.db, "electric_control_type_catalogs", list)
	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": list,
	})
}

func (h *DeviceHandler) CreateElectricControlType(c *gin.Context) {
	var req struct {
		Value string `json:"value" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}
	value := normalizeElectricControlType(req.Value)
	if value == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "电控类型不能为空",
		})
		return
	}
	if err := saveCatalogEntry(h.db, "electric_control_type_catalogs", value, 100, true); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    gin.H{"value": value},
		"message": "success",
	})
}

func (h *DeviceHandler) RenameElectricControlType(c *gin.Context) {
	var req struct {
		OldValue string `json:"oldValue" binding:"required"`
		NewValue string `json:"newValue" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}
	oldValue := normalizeElectricControlType(req.OldValue)
	newValue := normalizeElectricControlType(req.NewValue)
	if oldValue == "" || newValue == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "电控类型不能为空",
		})
		return
	}
	if oldValue == newValue {
		c.JSON(http.StatusOK, gin.H{
			"code":    0,
			"data":    gin.H{"affected": 0},
			"message": "success",
		})
		return
	}

	var affected int64
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := saveCatalogEntry(tx, "electric_control_type_catalogs", newValue, 100, true); err != nil {
			return err
		}
		result := tx.Model(&model.Device{}).Where("electric_control_type = ?", oldValue).Update("electric_control_type", newValue)
		if result.Error != nil {
			return result.Error
		}
		affected = result.RowsAffected
		if err := tx.Where("value = ?", oldValue).Delete(&model.ElectricControlTypeCatalog{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "更新电控类型失败",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    gin.H{"affected": affected},
		"message": "success",
	})
}

func (h *DeviceHandler) DeleteElectricControlType(c *gin.Context) {
	var req struct {
		Value string `json:"value" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}
	value := normalizeElectricControlType(req.Value)
	if value == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "电控类型不能为空",
		})
		return
	}

	var affected int64
	err := h.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.Device{}).Where("electric_control_type = ?", value).Update("electric_control_type", "")
		if result.Error != nil {
			return result.Error
		}
		affected = result.RowsAffected
		if err := tx.Where("value = ?", value).Delete(&model.ElectricControlTypeCatalog{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "删除电控类型失败",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    gin.H{"affected": affected},
		"message": "success",
	})
}

func (h *DeviceHandler) CreateDevice(c *gin.Context) {
	var device model.Device
	if err := c.ShouldBindJSON(&device); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	device.Code = strings.TrimSpace(device.Code)
	device.Name = strings.TrimSpace(device.Name)
	device.InitialName = strings.TrimSpace(device.InitialName)
	device.Type = normalizeDeviceType(device.Type)
	device.ElectricControlType = normalizeElectricControlType(device.ElectricControlType)
	device.ModelName = strings.TrimSpace(device.ModelName)
	device.EmployeeCode = strings.TrimSpace(device.EmployeeCode)
	device.EmployeeName = strings.TrimSpace(device.EmployeeName)
	device.MainboardSN = strings.TrimSpace(device.MainboardSN)
	device.Remark = strings.TrimSpace(device.Remark)
	device.IP = strings.TrimSpace(device.IP)

	if device.Code == "" || device.Name == "" || utf8.RuneCountInString(device.Name) > 100 || utf8.RuneCountInString(device.Remark) > 255 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备编码和名称不能为空",
		})
		return
	}
	if device.InitialName == "" {
		device.InitialName = device.Name
	}
	if err := h.upsertDeviceTypeCatalog(device.Type); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "设备类型保存失败",
		})
		return
	}
	if err := h.upsertElectricControlTypeCatalog(device.ElectricControlType); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "电控类型保存失败",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if device.GroupID != nil {
		var groupCount int64
		if err := h.db.Model(&model.Group{}).Where("id = ?", *device.GroupID).Count(&groupCount).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "分组校验失败",
			})
			return
		}
		if groupCount == 0 {
			c.JSON(http.StatusBadRequest, gin.H{
				"code":    400,
				"message": "分组不存在",
			})
			return
		}
	}
	if !h.canAccessGroup(scope, device.GroupID) {
		c.JSON(http.StatusForbidden, gin.H{
			"code":    403,
			"message": "无权在该分组下创建设备",
		})
		return
	}

	if err := h.db.Create(&device).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "创建失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    device,
		"message": "success",
	})
}

func (h *DeviceHandler) UpdateDevice(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	database := h.db.WithContext(ctx)
	busy := func(err error) bool {
		if dbretry.IsBusy(err) || (errors.Is(err, context.DeadlineExceeded) && c.Request.Context().Err() == nil) {
			c.Header("Retry-After", "1")
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "数据库繁忙，请稍后重试"})
			return true
		}
		return false
	}
	id := c.Param("id")
	var device model.Device
	if err := database.First(&device, id).Error; err != nil {
		if busy(err) {
			return
		}
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if !h.canAccessDevice(scope, device) {
		c.JSON(http.StatusForbidden, gin.H{
			"code":    403,
			"message": "无权修改该设备",
		})
		return
	}

	var req struct {
		Code                *string         `json:"code"`
		Name                *string         `json:"name"`
		InitialName         *string         `json:"initialName"`
		SortOrder           *int            `json:"sortOrder"`
		Type                *string         `json:"type"`
		ElectricControlType *string         `json:"electricControlType"`
		ModelName           *string         `json:"model"`
		IP                  *string         `json:"ip"`
		Status              *string         `json:"status"`
		GroupID             json.RawMessage `json:"groupId"`
		EmployeeCode        *string         `json:"employeeCode"`
		EmployeeName        *string         `json:"employeeName"`
		MainboardSN         *string         `json:"mainboardSn"`
		Remark              *string         `json:"remark"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	updates := map[string]interface{}{}
	if req.Code != nil {
		code := strings.TrimSpace(*req.Code)
		if code == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"code":    400,
				"message": "设备编码不能为空",
			})
			return
		}
		updates["code"] = code
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || utf8.RuneCountInString(name) > 100 {
			c.JSON(http.StatusBadRequest, gin.H{
				"code":    400,
				"message": "设备名称不能为空且不能超过100个字符",
			})
			return
		}
		updates["name"] = name
	}
	if req.InitialName != nil {
		updates["initial_name"] = strings.TrimSpace(*req.InitialName)
	}
	if req.SortOrder != nil {
		updates["sort_order"] = *req.SortOrder
	}
	if req.Type != nil {
		deviceType := normalizeDeviceType(*req.Type)
		if err := h.upsertDeviceTypeCatalog(deviceType); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "设备类型保存失败",
			})
			return
		}
		updates["type"] = deviceType
	}
	if req.ElectricControlType != nil {
		electricControlType := normalizeElectricControlType(*req.ElectricControlType)
		if err := h.upsertElectricControlTypeCatalog(electricControlType); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "电控类型保存失败",
			})
			return
		}
		updates["electric_control_type"] = electricControlType
	}
	if req.ModelName != nil {
		updates["model_name"] = strings.TrimSpace(*req.ModelName)
	}
	if req.IP != nil {
		updates["ip"] = strings.TrimSpace(*req.IP)
	}
	if req.Status != nil {
		status := strings.TrimSpace(*req.Status)
		if !isAllowedDeviceStatus(status) {
			c.JSON(http.StatusBadRequest, gin.H{
				"code":    400,
				"message": "设备状态只能为空闲、缝纫或关机",
			})
			return
		}
		updates["status"] = normalizeDeviceStatus(status)
	}
	if len(req.GroupID) > 0 {
		groupRaw := strings.TrimSpace(string(req.GroupID))
		if groupRaw == "" || groupRaw == "null" {
			updates["group_id"] = nil
		} else {
			var groupID uint
			if err := json.Unmarshal(req.GroupID, &groupID); err != nil || groupID == 0 {
				c.JSON(http.StatusBadRequest, gin.H{
					"code":    400,
					"message": "分组参数错误",
				})
				return
			}
			var groupCount int64
			if err := database.Model(&model.Group{}).Where("id = ?", groupID).Count(&groupCount).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"code":    500,
					"message": "分组校验失败",
				})
				return
			}
			if groupCount == 0 {
				c.JSON(http.StatusBadRequest, gin.H{
					"code":    400,
					"message": "目标分组不存在",
				})
				return
			}
			if !scope.All && !containsGroupID(scope.GroupIDs, groupID) {
				c.JSON(http.StatusForbidden, gin.H{
					"code":    403,
					"message": "无权移动设备到该分组",
				})
				return
			}
			updates["group_id"] = groupID
		}
	}
	if req.EmployeeCode != nil {
		updates["employee_code"] = strings.TrimSpace(*req.EmployeeCode)
	}
	if req.EmployeeName != nil {
		updates["employee_name"] = strings.TrimSpace(*req.EmployeeName)
	}
	if req.MainboardSN != nil {
		updates["mainboard_sn"] = strings.TrimSpace(*req.MainboardSN)
	}
	if req.Remark != nil {
		if utf8.RuneCountInString(*req.Remark) > 255 {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "备注不能超过255个字符"})
			return
		}
		updates["remark"] = strings.TrimSpace(*req.Remark)
	}

	if req.Name != nil && strings.TrimSpace(*req.Name) != device.Name {
		name := strings.TrimSpace(*req.Name)
		query := database.Model(&model.Device{}).Where("id <> ? AND name = ?", device.ID, name)
		groupID, changed := updates["group_id"]
		if changed {
			if groupID == nil {
				query = query.Where("group_id IS NULL")
			} else {
				query = query.Where("group_id = ?", groupID)
			}
		} else if device.GroupID == nil {
			query = query.Where("group_id IS NULL")
		} else {
			query = query.Where("group_id = ?", *device.GroupID)
		}
		var count int64
		if err := query.Count(&count).Error; err != nil {
			if busy(err) {
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "校验设备名称失败"})
			return
		}
		if count > 0 {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "同一分组下设备名称已存在"})
			return
		}
	}

	if len(updates) > 0 {
		if err := dbretry.Do(ctx, func() error {
			return database.Model(&device).Updates(updates).Error
		}); err != nil {
			if busy(err) {
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "更新失败",
			})
			return
		}
	}

	_ = database.First(&device, device.ID).Error
	if req.EmployeeCode != nil || req.EmployeeName != nil {
		h.pushCurrentUserToOnlineDevice(device)
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    device,
		"message": "success",
	})
}

func (h *DeviceHandler) pushCurrentUserToOnlineDevice(device model.Device) {
	if h.connMgr == nil {
		return
	}
	code := strings.TrimSpace(device.Code)
	if code == "" {
		return
	}
	conn := h.connMgr.Get(code)
	if conn == nil {
		return
	}
	_ = conn.SendCurrentUser(device.EmployeeCode, device.EmployeeName)
}

func (h *DeviceHandler) DeleteDevice(c *gin.Context) {
	id := c.Param("id")
	var device model.Device
	if err := h.db.First(&device, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if !h.canAccessDevice(scope, device) {
		c.JSON(http.StatusForbidden, gin.H{
			"code":    403,
			"message": "无权操作该设备",
		})
		return
	}

	updates := map[string]interface{}{
		"group_id":   nil,
		"sort_order": 0,
	}

	if err := h.db.Model(&device).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "移出分组失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "设备已移出分组",
	})
}

func (h *DeviceHandler) BatchDeleteDevices(c *gin.Context) {
	var req struct {
		IDs []uint `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	if len(req.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备ID不能为空",
		})
		return
	}
	deviceIDs := normalizeGroupIDs(req.IDs)
	if len(deviceIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备ID不能为空",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	var devices []model.Device
	if err := h.db.Select("id", "group_id").Where("id IN ?", deviceIDs).Find(&devices).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取设备失败",
		})
		return
	}
	if len(devices) == 0 {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}
	if !scope.All {
		for _, device := range devices {
			if !h.canAccessDevice(scope, device) {
				c.JSON(http.StatusForbidden, gin.H{
					"code":    403,
					"message": "包含无权操作的设备",
				})
				return
			}
		}
	}
	if len(devices) != len(deviceIDs) {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}

	updates := map[string]interface{}{
		"group_id":   nil,
		"sort_order": 0,
	}
	result := h.db.Model(&model.Device{}).Where("id IN ?", deviceIDs).Updates(updates)
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "批量移出分组失败",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "设备已批量移出分组",
	})
}

func (h *DeviceHandler) HardDeleteDevice(c *gin.Context) {
	id := c.Param("id")
	var device model.Device
	if err := h.db.First(&device, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if !h.canAccessDevice(scope, device) {
		c.JSON(http.StatusForbidden, gin.H{
			"code":    403,
			"message": "无权操作该设备",
		})
		return
	}

	if err := h.softDeleteDevices([]uint{device.ID}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "删除设备失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "设备已删除",
	})
}

func (h *DeviceHandler) HardDeleteDevices(c *gin.Context) {
	var req struct {
		IDs []uint `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	deviceIDs := normalizeGroupIDs(req.IDs)
	if len(deviceIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备ID不能为空",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	var devices []model.Device
	if err := h.db.Select("id", "group_id").Where("id IN ?", deviceIDs).Find(&devices).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取设备失败",
		})
		return
	}
	if len(devices) != len(deviceIDs) {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}
	if !scope.All {
		for _, device := range devices {
			if !h.canAccessDevice(scope, device) {
				c.JSON(http.StatusForbidden, gin.H{
					"code":    403,
					"message": "包含无权操作的设备",
				})
				return
			}
		}
	}

	if err := h.softDeleteDevices(deviceIDs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "批量删除设备失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "设备已批量删除",
	})
}

func (h *DeviceHandler) softDeleteDevices(deviceIDs []uint) error {
	var codes []string
	if err := h.db.Model(&model.Device{}).Where("id IN ?", deviceIDs).Pluck("code", &codes).Error; err != nil {
		return err
	}
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("device_id IN ?", deviceIDs).Delete(&model.EmployeeDevice{}).Error; err != nil {
			return err
		}
		if err := tx.Where("device_id IN ?", deviceIDs).Delete(&model.DevicePatternFile{}).Error; err != nil {
			return err
		}
		if err := tx.Where("device_id IN ?", deviceIDs).Delete(&model.UploadTask{}).Error; err != nil {
			return err
		}
		if err := tx.Where("device_id IN ?", deviceIDs).Delete(&model.DownloadTask{}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", deviceIDs).Delete(&model.Device{}).Error
	})
	if err == nil && h.connMgr != nil {
		h.connMgr.DisconnectCodes(codes)
	}
	return err
}

func (h *DeviceHandler) MoveToGroup(c *gin.Context) {
	var req struct {
		DeviceIDs []uint `json:"deviceIds"`
		GroupID   *uint  `json:"groupId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	if len(req.DeviceIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备ID不能为空",
		})
		return
	}
	deviceIDs := normalizeGroupIDs(req.DeviceIDs)
	if len(deviceIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "设备ID不能为空",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if req.GroupID != nil && !scope.All && !containsGroupID(scope.GroupIDs, *req.GroupID) {
		c.JSON(http.StatusForbidden, gin.H{
			"code":    403,
			"message": "无权移动到目标分组",
		})
		return
	}

	if req.GroupID != nil {
		var groupCount int64
		if err := h.db.Model(&model.Group{}).Where("id = ?", *req.GroupID).Count(&groupCount).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "分组校验失败",
			})
			return
		}
		if groupCount == 0 {
			c.JSON(http.StatusBadRequest, gin.H{
				"code":    400,
				"message": "目标分组不存在",
			})
			return
		}
	}

	var devices []model.Device
	if err := h.db.Select("id", "group_id").Where("id IN ?", deviceIDs).Find(&devices).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取设备失败",
		})
		return
	}
	if len(devices) == 0 {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}
	if !scope.All {
		for _, device := range devices {
			if !h.canAccessDevice(scope, device) {
				c.JSON(http.StatusForbidden, gin.H{
					"code":    403,
					"message": "包含无权移动的设备",
				})
				return
			}
		}
	}
	if len(devices) != len(deviceIDs) {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "设备不存在",
		})
		return
	}

	tx := h.db.Begin()
	if tx.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "移动失败",
		})
		return
	}

	if req.GroupID == nil {
		if err := tx.Model(&model.Device{}).
			Where("id IN ?", deviceIDs).
			Updates(map[string]interface{}{
				"group_id":   nil,
				"sort_order": 0,
			}).Error; err != nil {
			tx.Rollback()
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "移出分组失败",
			})
			return
		}
	} else {
		var maxSort int
		if err := tx.Model(&model.Device{}).
			Where("group_id = ?", *req.GroupID).
			Select("COALESCE(MAX(sort_order), 0)").
			Scan(&maxSort).Error; err != nil {
			tx.Rollback()
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "读取分组排序失败",
			})
			return
		}

		for index, deviceID := range deviceIDs {
			if err := tx.Model(&model.Device{}).
				Where("id = ?", deviceID).
				Updates(map[string]interface{}{
					"group_id":   *req.GroupID,
					"sort_order": maxSort + index + 1,
				}).Error; err != nil {
				tx.Rollback()
				c.JSON(http.StatusInternalServerError, gin.H{
					"code":    500,
					"message": "移动设备失败",
				})
				return
			}
		}
	}

	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "移动失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
	})
}

func (h *DeviceHandler) GetDeviceGroups(c *gin.Context) {
	scoped := *h
	scoped.db = requestDB(c, h.db)
	h = &scoped
	if _, err := ensureGroupsUnderTotalIfExists(h.db); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取分组失败",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	var groups []model.Group
	if queryFailed(c, h.db.Order("parent_id IS NOT NULL, parent_id, sort_order, id").Find(&groups).Error) {
		return
	}
	if !scope.All {
		visibleSet := buildVisibleGroupSet(groups, scope.GroupIDs)
		filtered := make([]model.Group, 0, len(groups))
		for _, group := range groups {
			if _, ok := visibleSet[group.ID]; ok {
				filtered = append(filtered, group)
			}
		}
		groups = filtered
	}

	list := make([]gin.H, 0, len(groups))
	for _, group := range groups {
		list = append(list, gin.H{
			"id":        group.ID,
			"name":      group.Name,
			"parentId":  group.ParentID,
			"sortOrder": group.SortOrder,
		})
	}

	if queryFailed(c, nil) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    list,
		"message": "success",
	})
}

func (h *DeviceHandler) CreateDeviceGroup(c *gin.Context) {
	var req struct {
		Name      string `json:"name" binding:"required"`
		ParentID  *uint  `json:"parentId"`
		SortOrder int    `json:"sortOrder"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	if _, err := ensureGroupsUnderTotalIfExists(h.db); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "创建分组失败",
		})
		return
	}
	if req.ParentID == nil {
		rootGroup, err := requireTotalGroup(h.db)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "总分组不存在",
			})
			return
		}
		req.ParentID = &rootGroup.ID
	}

	scope := h.getCurrentUserScope(c)
	if !scope.All {
		if req.ParentID == nil {
			c.JSON(http.StatusForbidden, gin.H{
				"code":    403,
				"message": "无权创建根分组",
			})
			return
		}
		if !containsGroupID(scope.GroupIDs, *req.ParentID) {
			c.JSON(http.StatusForbidden, gin.H{
				"code":    403,
				"message": "无权在该父分组下创建子分组",
			})
			return
		}
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "分组名称不能为空",
		})
		return
	}
	if len([]rune(name)) > 50 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "分组名称不能超过50个字符",
		})
		return
	}

	if req.ParentID != nil {
		var parentCount int64
		if err := h.db.Model(&model.Group{}).Where("id = ?", *req.ParentID).Count(&parentCount).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "创建分组失败",
			})
			return
		}
		if parentCount == 0 {
			c.JSON(http.StatusBadRequest, gin.H{
				"code":    400,
				"message": "父分组不存在",
			})
			return
		}
	}

	var duplicateCount int64
	dupQuery := applyDeviceGroupParentScope(h.db.Model(&model.Group{}), req.ParentID).
		Where("name = ?", name)
	if err := dupQuery.Count(&duplicateCount).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "创建分组失败",
		})
		return
	}
	if duplicateCount > 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "同级分组名称已存在",
		})
		return
	}

	sortOrder := req.SortOrder
	if sortOrder <= 0 {
		var maxSort int
		applyDeviceGroupParentScope(h.db.Model(&model.Group{}), req.ParentID).
			Select("COALESCE(MAX(sort_order), 0)").
			Scan(&maxSort)
		sortOrder = maxSort + 1
	}

	group := model.Group{
		Name:      name,
		ParentID:  req.ParentID,
		SortOrder: sortOrder,
	}

	h.db.Create(&group)

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    group,
		"message": "success",
	})
}

func (h *DeviceHandler) UpdateDeviceGroup(c *gin.Context) {
	id := c.Param("id")
	rootGroup, err := ensureGroupsUnderTotalIfExists(h.db)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取分组失败",
		})
		return
	}
	var group model.Group
	if err := h.db.First(&group, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "分组不存在",
		})
		return
	}
	if rootGroup != nil && group.ID == rootGroup.ID {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "总分组不能修改",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if !scope.All && !containsGroupID(scope.GroupIDs, group.ID) {
		c.JSON(http.StatusForbidden, gin.H{
			"code":    403,
			"message": "无权修改该分组",
		})
		return
	}

	var req struct {
		Name      *string         `json:"name"`
		ParentID  json.RawMessage `json:"parentId"`
		SortOrder *int            `json:"sortOrder"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	updates := map[string]interface{}{}
	targetParentID := group.ParentID

	if len(req.ParentID) > 0 {
		raw := strings.TrimSpace(string(req.ParentID))
		if raw == "" || raw == "null" {
			if !scope.All {
				c.JSON(http.StatusForbidden, gin.H{
					"code":    403,
					"message": "无权将分组移动到根节点",
				})
				return
			}
			rootGroup, err := requireTotalGroup(h.db)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"code":    500,
					"message": "总分组不存在",
				})
				return
			}
			targetParentID = &rootGroup.ID
			updates["parent_id"] = rootGroup.ID
		} else {
			var parsedParentID uint
			if err := json.Unmarshal(req.ParentID, &parsedParentID); err != nil || parsedParentID == 0 {
				c.JSON(http.StatusBadRequest, gin.H{
					"code":    400,
					"message": "父分组参数错误",
				})
				return
			}
			if parsedParentID == group.ID {
				c.JSON(http.StatusBadRequest, gin.H{
					"code":    400,
					"message": "分组不能设置自己为父分组",
				})
				return
			}
			if h.isDescendantGroup(group.ID, parsedParentID) {
				c.JSON(http.StatusBadRequest, gin.H{
					"code":    400,
					"message": "不能移动到当前分组的子分组下",
				})
				return
			}

			var parentCount int64
			if err := h.db.Model(&model.Group{}).Where("id = ?", parsedParentID).Count(&parentCount).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{
					"code":    500,
					"message": "更新分组失败",
				})
				return
			}
			if parentCount == 0 {
				c.JSON(http.StatusBadRequest, gin.H{
					"code":    400,
					"message": "父分组不存在",
				})
				return
			}
			if !scope.All && !containsGroupID(scope.GroupIDs, parsedParentID) {
				c.JSON(http.StatusForbidden, gin.H{
					"code":    403,
					"message": "无权移动到目标父分组",
				})
				return
			}
			targetParentID = &parsedParentID
			updates["parent_id"] = parsedParentID
		}
	}

	targetName := group.Name
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"code":    400,
				"message": "分组名称不能为空",
			})
			return
		}
		if len([]rune(name)) > 50 {
			c.JSON(http.StatusBadRequest, gin.H{
				"code":    400,
				"message": "分组名称不能超过50个字符",
			})
			return
		}
		targetName = name
		updates["name"] = name
	}

	var duplicateCount int64
	dupQuery := applyDeviceGroupParentScope(h.db.Model(&model.Group{}), targetParentID).
		Where("id <> ? AND name = ?", group.ID, targetName)
	if err := dupQuery.Count(&duplicateCount).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "更新分组失败",
		})
		return
	}
	if duplicateCount > 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "同级分组名称已存在",
		})
		return
	}

	if req.SortOrder != nil && *req.SortOrder > 0 {
		updates["sort_order"] = *req.SortOrder
	}

	parentChanged := false
	if len(req.ParentID) > 0 {
		switch {
		case group.ParentID == nil && targetParentID != nil:
			parentChanged = true
		case group.ParentID != nil && targetParentID == nil:
			parentChanged = true
		case group.ParentID != nil && targetParentID != nil && *group.ParentID != *targetParentID:
			parentChanged = true
		}
	}

	if parentChanged && req.SortOrder == nil {
		var maxSort int
		applyDeviceGroupParentScope(h.db.Model(&model.Group{}), targetParentID).
			Select("COALESCE(MAX(sort_order), 0)").
			Scan(&maxSort)
		updates["sort_order"] = maxSort + 1
	}

	if len(updates) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"code":    0,
			"data":    group,
			"message": "success",
		})
		return
	}

	if err := h.db.Model(&group).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "更新分组失败",
		})
		return
	}

	_ = h.db.First(&group, group.ID).Error

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"data":    group,
		"message": "success",
	})
}

func (h *DeviceHandler) DeleteDeviceGroup(c *gin.Context) {
	id := c.Param("id")
	rootGroup, err := ensureGroupsUnderTotalIfExists(h.db)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "读取分组失败",
		})
		return
	}
	var group model.Group
	if err := h.db.First(&group, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"code":    404,
			"message": "分组不存在",
		})
		return
	}
	if rootGroup != nil && group.ID == rootGroup.ID {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "总分组不能删除",
		})
		return
	}

	scope := h.getCurrentUserScope(c)
	if !scope.All && !containsGroupID(scope.GroupIDs, group.ID) {
		c.JSON(http.StatusForbidden, gin.H{
			"code":    403,
			"message": "无权删除该分组",
		})
		return
	}
	if !scope.All {
		var outOfScopeChildren int64
		if err := h.db.Model(&model.Group{}).
			Where("parent_id = ?", group.ID).
			Where("id NOT IN ?", scope.GroupIDs).
			Count(&outOfScopeChildren).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"code":    500,
				"message": "读取分组失败",
			})
			return
		}
		if outOfScopeChildren > 0 {
			c.JSON(http.StatusForbidden, gin.H{
				"code":    403,
				"message": "分组下存在无权操作的子分组",
			})
			return
		}
	}

	var groupCount int64
	h.db.Model(&model.Group{}).Count(&groupCount)
	if groupCount <= 1 {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "至少保留一个设备分组",
		})
		return
	}

	tx := h.db.Begin()
	if tx.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "删除分组失败",
		})
		return
	}

	if err := tx.Model(&model.Device{}).Where("group_id = ?", group.ID).Update("group_id", nil).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "清理设备分组失败",
		})
		return
	}

	if err := tx.Model(&model.Group{}).Where("parent_id = ?", group.ID).Update("parent_id", group.ParentID).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "迁移子分组失败",
		})
		return
	}

	if err := tx.Delete(&model.Group{}, group.ID).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "删除分组失败",
		})
		return
	}

	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "删除分组失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
	})
}

func formatNullableTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format("2006-01-02 15:04:05")
}
