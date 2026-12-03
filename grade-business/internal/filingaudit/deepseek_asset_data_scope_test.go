package filingaudit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestAssetDataFollowupOnlySendsRelevantEvidence 用途 验证单规则续审请求保留同口径证据并减少混组重复输入。
// 参数 t 用于组织两组回环供应商请求并核对原文来源。
// 返回值 无。
func TestAssetDataFollowupOnlySendsRelevantEvidence(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		rule       string
		stage      string
		want, omit []string
	}{
		{"资产单项", "assets", ComparingMaterials, []string{"网络规划", "共享存储", "表二 06", "表六 12"},
			[]string{"承载类别", "业务规模", "负责管理", "流转路径", "跨章调用", "普通业务"}},
		{"承载数据单项", "carried_data", ComparingMaterials,
			[]string{"承载类别", "业务规模", "负责管理", "流转路径", "共享存储", "表六 12", "跨章调用"},
			[]string{"网络规划", "表二 06", "普通业务"}},
		{"单件视觉保留原取证", "assets", ObservingImages, []string{"网络规划", "业务规模", "共享存储"}, nil},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			assertAssetDataFollowupScope(t, scenario.rule, scenario.stage, scenario.want, scenario.omit)
		})
	}
}

// assertAssetDataFollowupScope 用途 通过现有分组续审入口核对请求里的真实出处。
// 参数 t、id、stage、want、omit 为测试环境、待核规则、审核阶段、应保留及应忽略的位置。
// 返回值 无。
func assertAssetDataFollowupScope(t *testing.T, id, stage string, want, omit []string) {
	t.Helper()
	doc, formDoc := assetDataFollowupScopeDocs()
	formCheck := []Result{{RuleID: id, Status: "pass", Message: "实际勾选及实填如下"}}
	for _, line := range formDoc.Lines {
		if line.Location == "表六 12" || id == "assets" {
			formCheck[0].Evidence = append(formCheck[0].Evidence, formDoc.evidenceAt(line.Location, line.Text))
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		var scope reviewFollowup
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) == 0 {
			t.Error("分组续审请求未包含有效会话")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := request.Messages[len(request.Messages)-1].Content.(string)
		if json.Unmarshal([]byte(body), &scope) != nil || len(scope.Rules) != 1 || scope.Rules[0].ID != id {
			t.Error("分组续审请求没有限定在当前缺失规则")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, location := range want {
			if !hasAssetDataPromptLocation(scope.Sources, location) {
				t.Errorf("取证遗漏 %s", location)
			}
		}
		for _, location := range omit {
			if hasAssetDataPromptLocation(scope.Sources, location) {
				t.Errorf("取证仍包含未补审范围中的 %s", location)
			}
		}
		if stage == ComparingMaterials {
			writeScopedFixture(w, scope.Rules, true)
			return
		}
		response := []byte(`{"items":[{"ruleId":"assets","status":"manual","message":"待核"}],"comparisons":[]}`)
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, response)
	}))
	defer server.Close()
	model := &DeepSeek{endpoint: server.URL, config: DeepSeekConfig{Model: "fixture", MaxTokens: 16384},
		client: server.Client(), slots: make(chan struct{}, 1)}
	rules := slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != id })
	var forms []reviewedDocument
	if stage == ComparingMaterials {
		forms = []reviewedDocument{{doc: formDoc, checks: formCheck}}
	}
	_, err := model.requestFollowupGroup(t.Context(), reviewedDocument{doc: doc}, forms, Unit{}, nil,
		stage, nil, selectedAuditRuleGroups(rules)[0], rules)
	if err != nil {
		t.Fatalf("续审替身返回后应核验成功：%v", err)
	}
}

// assetDataFollowupScopeDocs 用途 组装包含专用字段及可共享存储证据的合成两件材料。
// 参数 无。
// 返回值 有原件身份及出处的定级报告和备案表。
func assetDataFollowupScopeDocs() (Document, Document) {
	doc := Document{AttachmentID: "report", FileName: "定级报告.doc", Kind: report, Lines: []Line{
		{Location: "网络规划", Text: "外网边界设硬件防火墙，内部连接核心交换机"},
		{Location: "过渡一", Text: "具体如上所示"},
		{Location: "承载类别", Text: "处理一般个人信息和公共服务档案"},
		{Location: "过渡二", Text: "具体如上所示"},
		{Location: "业务规模", Text: "数据总量为二十五万条，月增两万条"},
		{Location: "过渡三", Text: "具体如上所示"},
		{Location: "负责管理", Text: "数据安全责任部门为档案管理科"},
		{Location: "过渡四", Text: "具体如上所示"},
		{Location: "流转路径", Text: "向定级范围外的统计系统传输报表，来源系统为业务服务系统"},
		{Location: "过渡五", Text: "具体如上所示"},
		{Location: "共享存储", Text: "业务主库位于政务云，离线备份存放本地机房"},
		{Location: "业务标题", Text: "（三）承载业务"},
		{Location: "跨章调用", Text: "审批系统调用本对象生成的统计数据"},
		{Location: "普通业务", Text: "提供材料登记页面和流程办理"},
	}}
	formDoc := Document{AttachmentID: "form", FileName: "备案表.doc", Kind: form, Lines: []Line{
		{Location: "表二 06", Text: "网络性质选业务专网"},
		{Location: "表六 12", Text: "业务主库位于政务云，离线备份存放本地机房"},
	}}
	return doc, formDoc
}

// hasAssetDataPromptLocation 用途 检查实际模型输入中是否存在指定段落或物理表位置。
// 参数 sources 为请求来源，location 为唯一的合成定位。
// 返回值 定位存在时为真。
func hasAssetDataPromptLocation(sources []promptSource, location string) bool {
	return slices.ContainsFunc(sources, func(source promptSource) bool { return source.Location == location })
}
