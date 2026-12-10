package audit

import (
	"testing"

	"github.com/google/uuid"
	"helios-auth-service/internal/models"
)

func TestOrganizationAuditSummary(t *testing.T) {
	const dept = "11111111-1111-4111-8111-111111111111"
	const parent = "22222222-2222-4222-8222-222222222222"
	const user = "33333333-3333-4333-8333-333333333333"
	departments := map[uuid.UUID]string{uuid.MustParse(dept): "运营部", uuid.MustParse(parent): "产品运营中心"}
	users := map[uuid.UUID]string{uuid.MustParse(user): "小李"}
	for _, tc := range []struct{ action, resource, raw, summary, object string }{
		{"create_department", "department:" + dept, `{"after":{"name":"运营部","parent_id":null}}`, "上级部门 公司直属", "部门 · 运营部"},
		{"update_department", "department:" + dept, `{"before":{"name":"旧部门","parent_id":null,"status":"active"},"after":{"name":"运营部","parent_id":"` + parent + `","status":"disabled","sort_order":3}}`, "名称 旧部门 → 运营部，上级部门 公司直属 → 产品运营中心，已停用，排序 0 → 3", "部门 · 运营部"},
		{"save_department_member", "department:" + dept, `{"before":null,"after":{"user_id":"` + user + `"}}`, "添加成员 小李", "部门 · 运营部"},
		{"save_department_member", "department:" + dept, `{"before":{"is_manager":true},"after":{"user_id":"` + user + `","is_manager":false}}`, "取消负责人 小李", "部门 · 运营部"},
		{"remove_department_member", "department:" + dept, `{"before":{"user_id":"` + user + `","is_manager":true},"after":null}`, "移出成员 小李", "部门 · 运营部"},
		{"update_user_departments", "user:" + user, `{"before":[{"name":"运营部","is_manager":true}],"after":[{"name":"研发部"}]}`, "运营部（负责人） → 研发部", "用户 · 小李"},
		{"approve_user", "user:" + user, `{"department_ids":["` + dept + `"]}`, "审批通过并分配部门 运营部", "用户 · 小李"},
		{"update_department", "department:" + dept, `{"unrecognized":`, "更新部门", "部门 · 运营部"},
	} {
		t.Run(tc.action+"/"+tc.summary, func(t *testing.T) {
			log := models.AuditLog{Action: tc.action, Resource: tc.resource, Details: tc.raw}
			event, ok := readOrganizationEvent(log)
			if !ok {
				t.Fatal("missing organization event")
			}
			event.describe(&log, departments, users)
			if log.DetailsName != tc.summary || log.ResourceName != tc.object || log.Details != tc.raw {
				t.Fatalf("unexpected display %#v", log)
			}
		})
	}
	if _, ok := readOrganizationEvent(models.AuditLog{Action: "approve_user", Details: "Approved user"}); ok {
		t.Fatal("legacy approval should retain its existing display")
	}
}
