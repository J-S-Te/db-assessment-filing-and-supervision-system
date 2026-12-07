package filingaudit

import "testing"

// TestProofSectionsCacheReusesOneSnapshot 用途 验证同一材料快照的分节只计算一次并按原件复取。
// 参数 t 为合成材料测试上下文。
// 返回值 无。
func TestProofSectionsCacheReusesOneSnapshot(t *testing.T) {
	doc := auditFixture(report, "缓存报告.docx", "定级对象名称：缓存系统", "系统服务安全保护等级：第二级")
	cached := &proofSections{doc: doc}
	doc.proof = cached
	first := proofSectionsFor(doc)
	clone := doc
	clone.AttachmentID = doc.AttachmentID
	second := proofSectionsFor(clone)
	if len(first) != len(doc.Lines) || len(second) != len(first) {
		t.Fatalf("分节长度应与原件一致：%d %d %d", len(first), len(second), len(doc.Lines))
	}
	if &first[0] != &second[0] {
		t.Fatal("同一材料快照应复用已计算的分节切片")
	}
	want := proofSourceSections(doc)
	for index := range want {
		if first[index] != want[index] {
			t.Fatalf("缓存结果应与原计算一致：%d %q %q", index, first[index], want[index])
		}
	}
	other := auditFixture(report, "另一报告.docx", "另一对象")
	if sections := proofSectionsFor(other); len(sections) != 1 || sections[0] != "" {
		t.Fatalf("未绑定缓存的材料应各自计算：%+v", sections)
	}
}
