package archives

import (
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"net/http"
	"testing"

	"grade-business/internal/privacy"
)

// TestSupplierContactEncryption 用途是验证主档密文、留痕密文和授权读取。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无。
func TestSupplierContactEncryption(t *testing.T) {
	db := archiveTestPool(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var indexKey [32]byte
	rand.Read(indexKey[:])
	protector, err := privacy.NewProtector(key, indexKey[:])
	if err != nil {
		t.Fatal(err)
	}
	routes := http.NewServeMux()
	Register(routes, db)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		routes.ServeHTTP(w, r.WithContext(privacy.WithProtector(r.Context(), protector)))
	})
	ctx := privacy.WithProtector(t.Context(), protector)
	const firstPhone, changedPhone = "000-555-0101 分机 32", "000-555-0102 分机 33"
	body := func(phone string) string {
		return fmt.Sprintf(`{"name":"密文供应商","serviceType":"云平台",
		 "source":"测试合同","active":true,"contactPhone":%q}`, phone)
	}
	first := inventoryRequest(t, mux, http.MethodPost, supplierPath, body(firstPhone), "", 201)
	id, _ := first["id"].(string)
	assertStoredPhone := func(version int64, want string) string {
		var stored, copied string
		if err := db.QueryRow(ctx, `SELECT s.contact_phone,e.after_values->>'contact_phone'
		 FROM archive_suppliers s JOIN archive_registration_events e ON e.record_id=s.id
		 WHERE e.resource='suppliers' AND s.id=$1 AND e.version=$2`, id, version).Scan(&stored, &copied); err != nil {
			t.Fatal(err)
		}
		if stored == want || copied != stored {
			t.Fatal("供应商主档及留痕未保存相同的联系电话密文")
		}
		opened, err := privacy.OpenText(ctx, "archive_suppliers.contact_phone", stored)
		if err != nil || opened != want {
			t.Fatalf("供应商存储联系电话无法还原：%v", err)
		}
		return stored
	}
	firstCiphertext := assertStoredPhone(1, firstPhone)
	retry := inventoryRequest(t, mux, http.MethodPost, supplierPath, body(firstPhone), "", 200)
	if retry["contactPhone"] != firstPhone || retry["version"] != float64(1) {
		t.Fatal("相同供应商登记重试未返回原值和版本")
	}
	target := supplierPath + "/" + id
	updated := inventoryRequest(t, mux, http.MethodPatch, target, body(changedPhone), `"1"`, 200)
	if updated["contactPhone"] != changedPhone || updated["version"] != float64(2) {
		t.Fatal("编辑供应商后未返回变更的联系电话和版本")
	}
	assertStoredPhone(2, changedPhone)
	var before string
	if err := db.QueryRow(ctx, `SELECT before_values->>'contact_phone' FROM archive_registration_events
	 WHERE resource='suppliers' AND record_id=$1 AND version=2`, id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before != firstCiphertext {
		t.Fatal("供应商编辑留痕未保留旧联系电话的密文")
	}
	unchanged := inventoryRequest(t, mux, http.MethodPatch, target, body(changedPhone), `"2"`, 200)
	detail := archiveGET[supplierProfile](t, mux, target, 200)
	list := archiveGET[page[supplierRow]](t, mux, supplierPath, 200)
	if unchanged["version"] != float64(2) || detail.Supplier.ContactPhone != changedPhone ||
		len(list.Items) != 1 || list.Items[0].ContactPhone != changedPhone {
		t.Fatal("供应商重复编辑、详情或列表行为改变")
	}
}
