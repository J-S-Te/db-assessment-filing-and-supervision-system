package filingaudit

import "testing"

// TestObjectScopedSourcesPopulate 用途 验证开启协议对象标识后同一材料的所有来源都带 objectId。
func TestObjectScopedSourcesPopulate(t *testing.T) {
	doc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	doc.objectID = "26001"
	sources, _ := prepareAISources(doc)
	if len(sources) == 0 {
		t.Fatal("应生成来源")
	}
	for _, source := range sources {
		if source.Prompt.ObjectID != "26001" {
			t.Fatalf("来源缺少对象标识：%+v", source.Prompt)
		}
	}
}

// TestScopeEvidenceByObjectDropsOtherObject 用途 验证回包证据按来源对象身份过滤，全丢时可由调用方降待核。
func TestScopeEvidenceByObjectDropsOtherObject(t *testing.T) {
	index := map[string]preparedSource{
		"S1": {Prompt: promptSource{ID: "S1", ObjectID: "26002"}, Ref: Evidence{AttachmentID: "att-b"}},
		"S2": {Prompt: promptSource{ID: "S2", ObjectID: "26001"}, Ref: Evidence{AttachmentID: "att-a"}},
	}
	evidence := []Evidence{{AttachmentID: "att-a"}, {AttachmentID: "att-b"}}
	kept, dropped := scopeEvidenceByObject("26002", evidence, index)
	if !dropped || len(kept) != 1 || kept[0].AttachmentID != "att-b" {
		t.Fatalf("应只保留乙对象证据：%+v dropped=%t", kept, dropped)
	}
	kept, dropped = scopeEvidenceByObject("未知对象", evidence, index)
	if dropped || len(kept) != 2 {
		t.Fatalf("对象无法识别时不得过滤：%+v dropped=%t", kept, dropped)
	}
}

// TestObjectScopedSourcesCheckpointKey 用途 验证开关改变检查点指纹，避免与关闭态缓存混用。
func TestObjectScopedSourcesCheckpointKey(t *testing.T) {
	docs := []Document{goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})}
	on := defaultDeepSeekConfig()
	on.ObjectScopedSources = true
	onModel, offModel := newDeepSeek(on, "fixture"), newDeepSeek(defaultDeepSeekConfig(), "fixture")
	onBatch, onKeys, err := onModel.checkpointKeys(docs, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	offBatch, offKeys, err := offModel.checkpointKeys(docs, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	if onBatch == offBatch || len(onKeys) != 1 || len(offKeys) != 1 {
		t.Fatalf("开关应改变检查点指纹")
	}
}

// TestDocumentObjectIDReadsObjectNumber 用途 验证备案表与报告从定级对象编号得到同一协议对象标识。
func TestDocumentObjectIDReadsObjectNumber(t *testing.T) {
	form := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	report := goldenReport("26001", "甲业务系统", "第二级", "", false)
	if got := documentObjectID(form); got != "26001" {
		t.Fatalf("备案表对象标识 = %q", got)
	}
	if got := documentObjectID(report); got != "26001" {
		t.Fatalf("报告对象标识 = %q", got)
	}
	other := goldenForm("26002", "乙业务系统", "第三级", [4]string{"0个", "1个", "0个", "0个"})
	if got := documentObjectID(other); got == "26001" || got == "" {
		t.Fatalf("不同对象标识不得相同：%q", got)
	}
}
