package audit

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"helios-auth-service/internal/constant"
	"helios-auth-service/internal/models"
)

type departmentSnapshot struct {
	Name      string    `json:"name"`
	ParentID  uuid.UUID `json:"parent_id"`
	SortOrder int       `json:"sort_order"`
	Status    string    `json:"status"`
	UserID    uuid.UUID `json:"user_id"`
	IsManager bool      `json:"is_manager"`
}

type organizationEvent struct {
	before, after        *departmentSnapshot
	oldGroups, newGroups []models.UserDepartment
	approvedDepartments  []uuid.UUID
}

func readOrganizationEvent(log models.AuditLog) (event organizationEvent, ok bool) {
	switch log.Action {
	case "create_department", "update_department", "save_department_member", "remove_department_member":
		var data struct{ Before, After *departmentSnapshot }
		if json.Unmarshal([]byte(log.Details), &data) == nil {
			event.before, event.after = data.Before, data.After
		}
	case "update_user_departments":
		var data struct{ Before, After []models.UserDepartment }
		if json.Unmarshal([]byte(log.Details), &data) == nil {
			event.oldGroups, event.newGroups = data.Before, data.After
		}
	case constant.ActionApproveUser:
		var data struct {
			IDs []uuid.UUID `json:"department_ids"`
		}
		if json.Unmarshal([]byte(log.Details), &data) != nil || len(data.IDs) == 0 {
			return event, false
		}
		event.approvedDepartments = data.IDs
	default:
		return event, false
	}
	return event, true
}

// DescribeOrganizationLogs enriches display fields only. Historical snapshots remain intact.
func DescribeOrganizationLogs(db *gorm.DB, logs []models.AuditLog) {
	events := make(map[int]organizationEvent)
	var departmentIDs, userIDs []uuid.UUID
	for i, log := range logs {
		event, ok := readOrganizationEvent(log)
		if !ok {
			continue
		}
		events[i] = event
		kind, id := resourceID(log.Resource)
		switch kind {
		case "department":
			departmentIDs = append(departmentIDs, id)
		case "user":
			userIDs = append(userIDs, id)
		}
		departmentIDs = append(departmentIDs, event.approvedDepartments...)
		for _, state := range []*departmentSnapshot{event.before, event.after} {
			if state == nil {
				continue
			}
			if state.ParentID != uuid.Nil {
				departmentIDs = append(departmentIDs, state.ParentID)
			}
			if state.UserID != uuid.Nil {
				userIDs = append(userIDs, state.UserID)
			}
		}
	}
	departments := lookupNames(db, "departments", "name", departmentIDs)
	users := lookupNames(db, "users", "username", userIDs)
	for i, event := range events {
		event.describe(&logs[i], departments, users)
	}
}

func resourceID(resource string) (string, uuid.UUID) {
	kind, value, _ := strings.Cut(resource, ":")
	id, _ := uuid.Parse(value)
	return kind, id
}

func lookupNames(db *gorm.DB, table, column string, ids []uuid.UUID) map[uuid.UUID]string {
	names := make(map[uuid.UUID]string)
	if len(ids) == 0 {
		return names
	}
	var rows []struct {
		ID   uuid.UUID
		Name string
	}
	if db.Table(table).Select("id, "+column+" AS name").Where("id IN ?", ids).Scan(&rows).Error == nil {
		for _, row := range rows {
			names[row.ID] = row.Name
		}
	}
	return names
}

func displayName(names map[uuid.UUID]string, id uuid.UUID, kind string) string {
	if name := names[id]; name != "" {
		return name
	}
	if id == uuid.Nil {
		return "未知" + kind
	}
	return kind + " " + id.String()[:8]
}

func (event organizationEvent) describe(log *models.AuditLog, departments, users map[uuid.UUID]string) {
	kind, id := resourceID(log.Resource)
	log.DetailsName = constant.GetActionName(log.Action)
	if kind == "department" {
		name := displayName(departments, id, "部门")
		if event.after != nil && event.after.Name != "" {
			name = event.after.Name
		}
		log.ResourceName = "部门 · " + name
	} else if kind == "user" {
		log.ResourceName = "用户 · " + displayName(users, id, "用户")
	}
	parentName := func(id uuid.UUID) string {
		if id == uuid.Nil {
			return "公司直属"
		}
		return displayName(departments, id, "部门")
	}
	before, after := event.before, event.after
	switch log.Action {
	case "create_department":
		if after != nil {
			log.DetailsName = "上级部门 " + parentName(after.ParentID)
		}
	case "update_department":
		if before == nil || after == nil {
			return
		}
		var changes []string
		if before.Name != after.Name {
			changes = append(changes, fmt.Sprintf("名称 %s → %s", before.Name, after.Name))
		}
		if before.ParentID != after.ParentID {
			changes = append(changes, fmt.Sprintf("上级部门 %s → %s", parentName(before.ParentID), parentName(after.ParentID)))
		}
		if before.Status != after.Status {
			status := map[string]string{"active": "已启用", "disabled": "已停用"}
			changes = append(changes, status[after.Status])
		}
		if before.SortOrder != after.SortOrder {
			changes = append(changes, fmt.Sprintf("排序 %d → %d", before.SortOrder, after.SortOrder))
		}
		if len(changes) > 0 {
			log.DetailsName = strings.Join(changes, "，")
		}
	case "save_department_member":
		if after == nil {
			return
		}
		name := displayName(users, after.UserID, "用户")
		switch {
		case before == nil && after.IsManager:
			log.DetailsName = "添加成员 " + name + "，设为负责人"
		case before == nil:
			log.DetailsName = "添加成员 " + name
		case !before.IsManager && after.IsManager:
			log.DetailsName = "设为负责人 " + name
		case before.IsManager && !after.IsManager:
			log.DetailsName = "取消负责人 " + name
		default:
			log.DetailsName = "保存成员归属 " + name
		}
	case "remove_department_member":
		if before != nil {
			log.DetailsName = "移出成员 " + displayName(users, before.UserID, "用户")
		}
	case "update_user_departments":
		if event.newGroups != nil {
			log.DetailsName = groupNames(event.oldGroups) + " → " + groupNames(event.newGroups)
		}
	case constant.ActionApproveUser:
		names := make([]string, 0, len(event.approvedDepartments))
		for _, departmentID := range event.approvedDepartments {
			names = append(names, displayName(departments, departmentID, "部门"))
		}
		log.DetailsName = "审批通过并分配部门 " + strings.Join(names, "、")
	}
}

func groupNames(groups []models.UserDepartment) string {
	if len(groups) == 0 {
		return "未分配"
	}
	names := make([]string, 0, len(groups))
	for _, group := range groups {
		name := group.Name
		if group.IsManager {
			name += "（负责人）"
		}
		names = append(names, name)
	}
	return strings.Join(names, "、")
}
