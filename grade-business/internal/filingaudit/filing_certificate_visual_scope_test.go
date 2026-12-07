package filingaudit

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestCertificateVisualReviewSkipsOnlyInapplicableTechnology 用途 验证真实出站范围和公开覆盖缺口一致。
// 参数 t 为使用合成附图与回环模型的测试上下文。
// 返回值 无。
func TestCertificateVisualReviewSkipsOnlyInapplicableTechnology(t *testing.T) {
	for _, scenario := range []struct {
		name, cloud, bigdata, active string
	}{
		{"未采用云计算", "☑否 □是", "☑是 □否", "bigdata"},
		{"未采用大数据", "☑是 □否", "☑否 □是", "cloud"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			verifyCertificateVisualRoute(t, scenario.cloud, scenario.bigdata, scenario.active)
		})
	}
}

// verifyCertificateVisualRoute 用途 验证仅适用的批准证明确实发出视觉请求且不适用栏不计覆盖缺口。
// 参数 t、cloud、bigdata、active 为测试上下文、两栏实选内容和仍适用的技术。
// 返回值 无。
func verifyCertificateVisualRoute(t *testing.T, cloud, bigdata, active string) {
	t.Helper()
	doc := certificateVisualFixture(t, cloud, bigdata)
	var lock sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		lock.Lock()
		for _, image := range doc.Images {
			if strings.Contains(string(wire), base64.StdEncoding.EncodeToString(image.Data)) {
				requests = append(requests, image.CertificateTechnology)
			}
		}
		lock.Unlock()
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"partial\",\"value\":\"仅可见平台名称\"}"}}]}`)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL

	file := reviewedDocument{doc: doc, checks: []Result{{RuleID: "filing_certificate", Status: "manual",
		Message: "证明图像内容待核对"}}}
	observations, _, err := model.observeImages(t.Context(), doc, pendingVisualImages(file), nil, func(string) error { return nil })
	lock.Lock()
	sent := slices.Clone(requests)
	lock.Unlock()
	if err != nil || len(observations) != 1 || !slices.Equal(sent, []string{active}) {
		t.Errorf("仅应送适用技术的批准图，实发 %v，取得 %d 条，错误 %v", sent, len(observations), err)
	}
	activeImage := doc.Images[slices.IndexFunc(doc.Images, func(image Image) bool {
		return image.CertificateTechnology == active
	})]
	// 模拟历史结果中仍有两种证明图的局部读数，覆盖统计也须按当前实选状态纠正。
	for _, image := range doc.Images {
		file.checks[0].Evidence = append(file.checks[0].Evidence,
			imageObservationSource(doc, image, 0, visualObservation{Status: topologyPartial, Value: "仅可见图像标题"}).Ref)
	}
	coverage := &Coverage{Status: "complete"}
	batch := BatchResult{Materials: []MaterialReview{{AttachmentID: doc.AttachmentID, FileName: doc.FileName, Status: "reviewed"}}}
	recordMaterialCoverage(coverage, doc, batch, file.checks)
	if !slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool { return gap.Location == activeImage.Location }) ||
		slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool { return gap.Location != activeImage.Location }) {
		t.Errorf("仅适用且未读清的证明应保留覆盖缺口：%+v", coverage.Gaps)
	}
}

// TestCertificateVisualReviewKeepsUnknownAndOtherTableImages 用途 避免用别张表或模糊选项取消图像核验。
// 参数 t 为另一张表四和同表四矛盾选项的测试上下文。
// 返回值 无。
func TestCertificateVisualReviewKeepsUnknownAndOtherTableImages(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		before []string
	}{
		{"另一张表四明确选否", []string{"表四 新技术新应用", "是否采用大数据技术：☑否 □是"}},
		{"同一栏同时勾选", nil},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			doc := certificateVisualFixture(t, "☑是 □否", "☑否 ☑是")
			if len(scenario.before) != 0 {
				first := auditFixture(form, doc.FileName, scenario.before...)
				first.Lines[0].Location, first.Lines[1].Location = "前一表四标题", "前一表四选项"
				doc.Lines = append(first.Lines, doc.Lines...)
			}
			file := reviewedDocument{doc: doc, checks: []Result{{RuleID: "filing_certificate", Status: "manual"}}}
			images := pendingVisualImages(file)
			if len(images) != 2 {
				t.Fatalf("仍需按各自原件范围核验批准图，实际送审 %+v", images)
			}
		})
	}
}

// TestCertificateVisualReviewRequiresSamePhysicalTable 用途 防止使用表四的另一物理表格推断不采用。
// 参数 t 为采用栏与证明栏分处两个有结构的 Word 表格的测试上下文。
// 返回值 无。
func TestCertificateVisualReviewRequiresSamePhysicalTable(t *testing.T) {
	doc := certificateVisualFixture(t, "☑否 □是", "☑是 □否")
	doc.Lines[1].Structure = &wordLocation{Table: 5, Row: 1, Column: 1}
	for i := 2; i < 7; i++ {
		doc.Lines[i].Structure = &wordLocation{Table: 6, Row: i, Column: 1}
	}
	file := reviewedDocument{doc: doc, checks: []Result{{RuleID: "filing_certificate", Status: "manual"}}}
	if images := pendingVisualImages(file); len(images) != 2 {
		t.Fatalf("不同物理表格的否选项不能替代本栏依据，实际送审 %d 张图", len(images))
	}
	doc.Lines[1].Structure.Table = 6
	if images := pendingVisualImages(file); len(images) != 1 || images[0].CertificateTechnology != "bigdata" {
		t.Fatalf("相同物理表格实选云计算否时只送大数据证明，实际送审 %+v", images)
	}
}

// certificateVisualFixture 用途 构造同一备案表的两栏明确已定位的合成证明。
// 参数 t、cloud、bigdata 为测试上下文和两种技术的勾选文本。
// 返回值 带有同表四原件坐标及已批准裁切图的备案表。
func certificateVisualFixture(t *testing.T, cloud, bigdata string) Document {
	t.Helper()
	doc := auditFixture(form, "合成备案表.docx", "表四 新技术新应用",
		"是否采用云计算技术："+cloud, "云平台的备案证明：", "",
		"是否采用大数据技术："+bigdata, "大数据平台的备案证明：", "", "表五 其他材料")
	doc.AttachmentID = "filing-visual-fixture"
	for i := range doc.Lines {
		doc.Lines[i].Location = fmt.Sprintf("第 %d 段", i+1)
	}
	for _, entry := range []struct {
		technology    string
		slot, picture int
	}{{"cloud", 2, 3}, {"bigdata", 5, 6}} {
		proof := &doc.Lines[entry.picture]
		proof.CertificateTechnology = entry.technology
		proof.CertificateSlot = doc.Lines[entry.slot].Location
		doc.Images = append(doc.Images, Image{Approved: true, RuleID: "filing_certificate",
			CertificateTechnology: entry.technology, Data: []byte("approved-" + entry.technology),
			MIME: "image/png", Question: "读取证明字段",
			Location: proof.Location + " · 内嵌图像 " + entry.technology + ".png · filing_certificate 图像区域 (0,0 2×2)"})
	}
	return doc
}
