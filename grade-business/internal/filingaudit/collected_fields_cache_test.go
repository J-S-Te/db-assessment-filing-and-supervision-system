package filingaudit

import "testing"

// TestCollectedFieldsCacheMatchesDirectScan 用途 验证标签字段缓存与原扫描一致且按材料隔离。
// 参数 t 为合成材料测试上下文。
// 返回值 无。
func TestCollectedFieldsCacheMatchesDirectScan(t *testing.T) {
	doc := auditFixture(form, "字段缓存.docx", "定级对象编号：26001", "单位名称：缓存单位", "是否采用云计算：否")
	direct, err := fingerprint(collect([]Document{doc}))
	if err != nil {
		t.Fatal(err)
	}
	doc.proof = &proofSections{doc: doc}
	first, err := fingerprint(collectedFields(doc))
	if err != nil {
		t.Fatal(err)
	}
	second, err := fingerprint(collectedFields(doc))
	if err != nil || first != direct || second != first {
		t.Fatalf("缓存字段应与直接扫描一致：direct=%s first=%s second=%s err=%v", direct, first, second, err)
	}
	other := auditFixture(form, "另一材料.docx", "定级对象编号：26002")
	otherFields, err := fingerprint(collectedFields(other))
	if err != nil {
		t.Fatal(err)
	}
	if otherFields == direct {
		t.Fatal("不同材料不得共享字段缓存")
	}
}
