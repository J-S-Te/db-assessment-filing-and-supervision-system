package implementations

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"testing"

	"grade-business/internal/privacy"
)

// TestImplementationContactEncryption 用途是验证报备联系方式密文及授权读取和计划修订。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无。
func TestImplementationContactEncryption(t *testing.T) {
	pool := isolatedImplementationPool(t)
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
	routes := implementationTestMux(t, pool)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		routes.ServeHTTP(w, r.WithContext(privacy.WithProtector(r.Context(), protector)))
	})
	ctx := privacy.WithProtector(t.Context(), protector)
	filing := implementationTestFiling(t, pool, "TEST-CONTACT-ENCRYPTION", approved)
	form := testInput(filing, routine)
	form.Contact = "测试联系人 000-555-0103"
	record := createInstitutionImplementation(t, mux, form)
	assertStoredContact := func(want string) {
		var stored string
		if err := pool.QueryRow(ctx, `SELECT contact FROM implementation_reports WHERE id=$1`, record.ID).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored == want {
			t.Fatal("实施报备数据库仍存有联系方式明文")
		}
		opened, err := privacy.OpenText(ctx, "implementation_reports.contact", stored)
		if err != nil || opened != want {
			t.Fatalf("实施报备存储联系方式无法还原：%v", err)
		}
	}
	assertStoredContact(form.Contact)
	target := institutionalPath + "/" + record.ID + firstImplementationScope()
	form.Contact = "测试新联系人 000-555-0104"
	record = decodeResponse[mutation](t, callImplementation(mux, http.MethodPatch, target,
		patchInput{input: form, ExpectedVersion: record.Version}), 200)
	assertStoredContact(form.Contact)
	record = institutionImplementationAction(t, mux, record, "submit", 200)
	form.Plan = "仅修订实施计划，保留联系人。"
	record = decodeResponse[mutation](t, callImplementation(mux, http.MethodPatch, target,
		patchInput{input: form, ExpectedVersion: record.Version}), 200)
	view := decodeResponse[detail](t, callImplementation(mux, http.MethodGet, target, nil), 200)
	if view.Contact != form.Contact || view.Plan != form.Plan || view.Version != record.Version {
		t.Fatal("报备计划修订后详情未返回准确的联系方式、计划和版本")
	}
	assertStoredContact(form.Contact)
	decodeResponse[map[string]string](t, callImplementation(mux, http.MethodGet,
		institutionalPath+"/"+record.ID+"?institution=other", nil), 404)
}
