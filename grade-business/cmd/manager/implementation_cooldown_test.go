package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"grade-business/internal/access"
)

// TestImplementationCooldownSettingsAccess 验证监管配置的角色、边界、版本与修改人。
// 参数 t 为隔离数据库和真实会话的测试上下文。
// 返回值 无。
func TestImplementationCooldownSettingsAccess(t *testing.T) {
	hit, db, _ := implementationAccessEnvironment(t)
	admin := implementationReviewer(t, hit, db, "cooldown-admin", "", access.SystemAdmin)
	regulator := implementationReviewer(t, hit, db, "cooldown-regulator", "330802", access.Regulator)
	const endpoint = "/api/v1/implementations/cooldown-settings"
	hit(nil, http.MethodGet, endpoint, nil, 401)
	hit(regulator, http.MethodGet, endpoint, nil, 403)
	hit(regulator, http.MethodPut, endpoint, map[string]int{"days": 3, "expectedVersion": 1}, 403)
	var current struct {
		Days    int
		Version int
	}
	if err := json.Unmarshal(hit(admin, http.MethodGet, endpoint, nil, 200).Body.Bytes(), &current); err != nil ||
		current.Days != 15 || current.Version != 1 {
		t.Fatalf("默认冷却配置不符：%+v %v", current, err)
	}
	hit(admin, http.MethodPut, endpoint, map[string]int{"days": 366, "expectedVersion": 1}, 400)
	update := map[string]int{"days": 3, "expectedVersion": 1}
	hit(admin, http.MethodPut, endpoint, update, 200)
	hit(admin, http.MethodPut, endpoint, update, 409)
	if err := json.Unmarshal(hit(admin, http.MethodGet, endpoint, nil, 200).Body.Bytes(), &current); err != nil ||
		current.Days != 3 || current.Version != 2 {
		t.Fatalf("保存后的冷却配置不符：%+v %v", current, err)
	}
	var changer string
	err := db.QueryRow(t.Context(), `SELECT a.username FROM implementation_cooldown_settings s
		JOIN access_accounts a ON a.id=s.changed_by WHERE s.version=2`).Scan(&changer)
	if err != nil || changer != "cooldown-admin" {
		t.Fatalf("没有保存实际配置经办人：%q %v", changer, err)
	}
}
