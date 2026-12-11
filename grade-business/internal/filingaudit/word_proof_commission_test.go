package filingaudit

import (
	"os"
	"slices"
	"testing"
)

// TestFilingCommissionUsesTableTwoActualDate 用途 验证投运取值使用表二题签和实际填报格的段落坐标。
// 参数 t 为含相邻日期、多个物理表头与值格内空段的测试上下文。
// 返回值 无。
func TestFilingCommissionUsesTableTwoActualDate(t *testing.T) {
	doc := parseSyntheticFilingDocx(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>封面</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>材料目录</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:t>表二（1/1）定级对象情况</w:t></w:r></w:p>
<w:tbl>
<w:tr><w:tc><w:p><w:r><w:t>何时投入运行使用：</w:t></w:r></w:p></w:tc>
<w:tc><w:p/><w:p><w:r><w:t>2025年 4月 8日</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>建设日期：2025年3月8日</w:t></w:r></w:p></w:tc></w:tr>
</w:tbl>
<w:p><w:r><w:t>表三 定级对象定级情况</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>投入运行日期：2025年5月8日</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
</w:body></w:document>`)
	values := coreCommissionDates(doc)
	if len(values) != 1 || values[0].text != "2025-04-08" || values[0].source.Location != "第 6 段" ||
		values[0].source.WordAnchor != (WordEvidenceAnchor{Paragraph: 6, Table: 3, Row: 1, Column: 2}) ||
		values[0].source.Quote != "2025年 4月 8日" {
		t.Fatalf("应读取表二值格的实填日期及物理坐标，得到 %+v", values)
	}
}

// TestFilingCommissionDoesNotBorrowNextRow 用途 验证表二投运栏空白时不借用下一行或其他表的日期。
// 参数 t 为含两个相邻物理行的测试上下文。
// 返回值 无。
func TestFilingCommissionDoesNotBorrowNextRow(t *testing.T) {
	doc := parseSyntheticFilingDocx(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>何时投入运行使用</w:t></w:r></w:p></w:tc><w:tc><w:p/></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>2025年3月8日</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:t>投入运行日期：2025年5月8日</w:t></w:r></w:p></w:body></w:document>`)
	if values := coreCommissionDates(doc); len(values) != 0 {
		t.Fatalf("表二实填为空时仍读到日期 %+v", values)
	}
}

// TestCloudCertificateVisionPlansEveryPageOfPhysicalRow 用途 核对同一表四证明行的每张图独立入池并须有授权。
// 参数 t 为带三页证明图片及一张相邻其他材料图的测试上下文。
// 返回值 无。
func TestCloudCertificateVisionPlansEveryPageOfPhysicalRow(t *testing.T) {
	doc := multiPageCloudCertificateFixture(t)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key").WithDefaultSemanticBundles()
	model.config.VisionModel = "fixture-vision"
	object := semanticObject{documents: []Document{doc}}
	if jobs := model.planTargetVision(t.Context(), object, nil); len(jobs) != 0 {
		t.Fatalf("没有图像授权却准备了 %d 张图", len(jobs))
	}
	jobs := model.planTargetVision(WithTargetImageAuthorization(t.Context()), object, nil)
	var got []string
	for _, job := range jobs {
		got = append(got, job.image.Location)
		if job.expected != ([3]string{"合成平台", "3", "zj12345678"}) {
			t.Fatalf("未读取证明所在物理表四的三个实填值：%+v", job.expected)
		}
	}
	want := []string{"第 12 段 · 内嵌图像 proof1.png", "第 13 段 · 内嵌图像 proof2.png",
		"第 14 段 · 内嵌图像 proof3.png"}
	if !slices.Equal(got, want) {
		t.Fatalf("应逐页只核验同一证明行的图片，得到 %v", got)
	}
}

// TestCloudCertificateReadsAllPagesWhenFormValueIsMissing 用途 区分图像读取与表四实填比较。
// 参数 t 为同一证明行多页以及平台保护等级缺失的回归上下文。
// 返回值 无，已授权图片仍应送审，最终结论保持待核并锚定原图。
func TestCloudCertificateReadsAllPagesWhenFormValueIsMissing(t *testing.T) {
	doc := multiPageCloudCertificateFixture(t)
	for index, line := range doc.Lines {
		if line.Text == "第三级" {
			doc.Lines[index].Text = ""
		}
	}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key").WithDefaultSemanticBundles()
	model.config.VisionModel = "fixture-vision"
	jobs := model.planTargetVision(WithTargetImageAuthorization(t.Context()),
		semanticObject{documents: []Document{doc}}, nil)
	if len(jobs) != 3 {
		t.Fatalf("表四实填缺值时，同一证明行仍应送审全部三页，实际 %d 页", len(jobs))
	}
	for _, job := range jobs {
		raw := []byte(`{"name":"合成平台","level":"第三级","number":"ZJ12345678"}`)
		item := verifyCertificateVision(job, raw)
		if item.Status != "insufficient_evidence" || !isTargetImageReceipt(item, doc, job.image) ||
			item.Evidence[0].WordAnchor.Row == 0 || item.finding.Kind != "pending" {
			t.Fatalf("实填缺值时仍需保留原图待核回执：%+v", item)
		}
	}
}

// multiPageCloudCertificateFixture 用途 提供目标图片与所属逻辑表四及相邻行的真实段落关系。
// 参数 t 为测试上下文。
// 返回值 含三个表四原图和一个相邻行候选的合成备案表。
func multiPageCloudCertificateFixture(t *testing.T) Document {
	t.Helper()
	doc := parseSyntheticFilingDocx(t, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>表四 新技术新应用场景</w:t></w:r></w:p>
<w:tbl>
<w:tr><w:tc><w:p><w:r><w:t>是否采用云计算技术</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>☑是 □否</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>角色</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>☑云服务客户</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>平台名称</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>合成平台</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>平台安全等级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>第三级</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>平台备案编号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>ZJ12345678</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p/><w:p><w:r><w:t>云平台的备案证明</w:t></w:r></w:p><w:p/></w:tc><w:tc><w:p/></w:tc></w:tr>
<w:tr><w:tc><w:p/></w:tc></w:tr></w:tbl></w:body></w:document>`)
	doc.TargetImages = []Image{
		{Location: "第 12 段 · 内嵌图像 proof1.png", Data: []byte("p1")},
		{Location: "第 13 段 · 内嵌图像 proof2.png", Data: []byte("p2")},
		{Location: "第 14 段 · 内嵌图像 proof3.png", Data: []byte("p3")},
		{Location: "第 16 段 · 内嵌图像 neighbor.png", Data: []byte("neighbor")},
	}
	for i := range doc.TargetImages {
		doc.TargetImages[i].RuleID, doc.TargetImages[i].CertificateTechnology = "filing_certificate", "cloud"
	}
	for _, i := range []int{11, 12, 13} {
		doc.Lines[i].CertificateTechnology, doc.Lines[i].CertificateSlot = "cloud", "第 13 段"
	}
	return doc
}

// TestCloudCertificatePagesWithConflictingReadingsRemainPending 用途 验证同一行多页给出不一致读数时保留人工核验。
// 参数 t 为同一证明行、两个不同编号及文字实填的测试上下文。
// 返回值 无。
func TestCloudCertificatePagesWithConflictingReadingsRemainPending(t *testing.T) {
	doc := multiPageCloudCertificateFixture(t)
	var receipts []AuditSubcheck
	for i, raw := range []string{
		`{"name":"合成平台","level":"第三级","number":"ZJ22345678"}`,
		`{"name":"合成平台","level":"第三级","number":"ZJ32345678"}`,
	} {
		job, ok := prepareTargetVisionJob(doc, doc.TargetImages[i], nil)
		if !ok {
			t.Fatal("同一证明栏应具备核对输入")
		}
		receipts = append(receipts, verifyCertificateVision(job, []byte(raw)))
	}
	coverage := &Coverage{}
	results := mergeTargetVisionReceipts(nil, coverage, receipts)
	if len(results) != 1 || results[0].Status != "manual" || len(results[0].findings) != 1 ||
		results[0].findings[0].Kind != "pending" {
		t.Fatalf("两页给出不同编号时应提交同一人工复核，实际为 %+v", results)
	}
	finding := results[0].findings[0]
	for _, image := range doc.TargetImages[:2] {
		if !slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return ref.Kind == "image" && ref.Location == image.Location
		}) {
			t.Fatalf("待核回执缺少 %s 的原图", image.Location)
		}
	}
}

// TestCloudCertificateDoesNotSettleUnreadCompanionPage 用途 防止首页成功后掩盖该证明行中未完成的图像核对。
// 参数 t 为同处证明行的三页附图和其中一页的有效回执的测试上下文。
// 返回值 无。
func TestCloudCertificateDoesNotSettleUnreadCompanionPage(t *testing.T) {
	doc := multiPageCloudCertificateFixture(t)
	job, ok := prepareTargetVisionJob(doc, doc.TargetImages[1], nil)
	if !ok {
		t.Fatal("同一证明栏应具备核对输入")
	}
	receipt := verifyCertificateVision(job, []byte(`{"name":"合成平台","level":"第三级","number":"ZJ12345678"}`))
	fallback := cloudVisionFallback{
		spec: checkpointRegistration{RuleID: "filing_certificate", CheckpointID: "cloud_certificate_content"},
		gap: CoverageGap{Kind: GapKindVisualUnverified, AttachmentID: doc.AttachmentID, FileName: doc.FileName,
			Location: "第 13 段", SubcheckKey: "cloud_certificate_content", Reason: "核对本证明行各页原图"},
	}
	jobs := []semanticJob{{docs: []Document{doc}}}
	coverage := &Coverage{}
	restoreCloudVisionFallbacks(jobs, coverage, []AuditSubcheck{receipt}, []cloudVisionFallback{fallback})
	if len(coverage.Gaps) != 1 || len(jobs[0].local) != 1 || jobs[0].local[0].result.Status != "manual" {
		t.Fatalf("已有一页结果时仍须提示剩余页待核，实际为 %+v", coverage.Gaps)
	}
	coverage = &Coverage{}
	var all []AuditSubcheck
	for _, image := range doc.TargetImages[:3] {
		job, ok := prepareTargetVisionJob(doc, image, nil)
		if !ok {
			t.Fatal("同一证明栏各页均应具备核对输入")
		}
		all = append(all, verifyCertificateVision(job, []byte(`{"name":"合成平台","level":"第三级","number":"ZJ12345678"}`)))
	}
	restoreCloudVisionFallbacks([]semanticJob{{docs: []Document{doc}}}, coverage, all, []cloudVisionFallback{fallback})
	if len(coverage.Gaps) != 0 {
		t.Fatalf("同一栏原图全覆盖后应撤掉泛化待核，实际为 %+v", coverage.Gaps)
	}
}

// TestCATIOriginalCommissionAndCertificateCoordinates 用途 用本机原件核对逻辑表号到物理表行的映射。
// 参数 t 为通过 GRADE_CATI_FORM_DOC 指定本机备案表原件的离线测试上下文。
// 返回值 无。
func TestCATIOriginalCommissionAndCertificateCoordinates(t *testing.T) {
	filename := os.Getenv("GRADE_CATI_FORM_DOC")
	if filename == "" {
		t.Skip("未指定本机 CATI 备案表原件")
	}
	doc := parseLocalCatiFiling(t, filename, form)
	dates := coreCommissionDates(doc)
	if len(dates) != 1 || dates[0].source.WordAnchor.Table != 3 ||
		dates[0].source.WordAnchor.Row != 10 || dates[0].source.WordAnchor.Paragraph == 0 {
		t.Fatal("应定位到 Word 实际第 3 个表格第 10 行的表二实填日期")
	}
	for _, line := range doc.Lines {
		if line.CertificateTechnology != "cloud" || len(line.CertificateImages) == 0 {
			continue
		}
		anchor := originalWordAnchor(line)
		if anchor.Table != 5 || anchor.Row != 12 || anchor.Paragraph == 0 {
			t.Fatal("应定位到 Word 实际第 5 个表格第 12 行的表四证明图片")
		}
		image := Image{RuleID: "filing_certificate", CertificateTechnology: "cloud",
			Location: line.Location + " · 内嵌图像 " + line.CertificateImages[0]}
		if _, ok := prepareTargetVisionJob(doc, image, nil); !ok {
			t.Fatal("原图应连接到同一张表四的实填字段")
		}
		return
	}
	t.Fatal("应找到表四证明栏附图")
}
