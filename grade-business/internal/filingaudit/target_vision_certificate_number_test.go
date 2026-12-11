package filingaudit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestTargetVisionComparesOriginalCloudNumber 用途 验证表四单格及合并槽位采用原件编号进行精确图文核验。
// 参数 t 为合成 Word 原件、视觉请求和回执的测试上下文。
// 返回值 无，原值丢失、临近编号误判一致或脱敏失败时测试失败。
func TestTargetVisionComparesOriginalCloudNumber(t *testing.T) {
	const original = "编号ＺＪ０００１２－３４"
	for _, layout := range []string{"inline", "merged", "separate"} {
		t.Run(layout, func(t *testing.T) {
			doc := targetCloudNumberFixture(t, layout, original)
			model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
			model.productionSemantic = true
			model.config.VisionModel = "fixture-vision"
			object := semanticObject{documents: []Document{doc}}
			if jobs := model.planTargetVision(t.Context(), object, nil); len(jobs) != 0 {
				t.Fatal("无授权不创建图像任务")
			}
			jobs := model.planTargetVision(WithTargetImageAuthorization(t.Context()), object, nil)
			if len(jobs) != 1 {
				t.Fatalf("应创建一个当前证明栏的核验任务，实得 %d", len(jobs))
			}
			job := jobs[0]
			if got := job.expected[2]; got != "编号zj00012-34" {
				t.Fatalf("编号应从未脱敏原文完整读取并归一化，长度为 %d", len(got))
			}
			wire, err := model.targetVisionWire(job)
			if err != nil || strings.Contains(string(wire), original) || strings.Contains(string(wire), "zj00012-34") {
				t.Fatal("视觉请求应只附原图，不传表内编号")
			}
			for _, scenario := range []struct{ number, name, want, message string }{
				{"编号ZJ00012-34", "合成政务平台", "checked", "实填一致"},
				{"编号ZJ00012-35", "合成政务平台", "issue_found", "不一致的项目：备案编号"},
				{"编号ZJ0001234", "合成政务平台", "issue_found", "不一致的项目：备案编号"},
				{"编号ZJ00012-34", "合成政平台", "insufficient_evidence", "疑有单字漏读"},
				{"编号ZJ00012-**", "合成政务平台", "", ""},
			} {
				checkExactTargetCertificateReading(t, job, original, scenario.number, scenario.name, scenario.want,
					scenario.message)
			}
		})
	}
}

// TestTargetVisionMasksPaddedCloudNumber 用途 验证旧表横线包围的原始长编号可本机核对并在脱敏前识别。
// 参数 t 为多段合并格、合成图像回执和普通文字提示测试上下文。
// 返回值 无，脱敏或原件核对失败时测试失败。
func TestTargetVisionMasksPaddedCloudNumber(t *testing.T) {
	const number = "33260019801-23456"
	doc := targetCloudNumberFixture(t, "padded", number)
	job, ok := prepareTargetVisionJob(doc, doc.TargetImages[0], nil)
	if !ok || job.expected[2] != number {
		t.Fatalf("旧表的模板横线应排除在号码外，核验任务=%t，号码长度=%d", ok, len(job.expected[2]))
	}
	checkExactTargetCertificateReading(t, job, number, number, "合成政务平台", "checked", "实填一致")
	if numbers := documentPlatformNumbers(doc); !slices.Equal(numbers, []string{number}) {
		t.Fatalf("文字请求应识别同一原件实填号码，候选数为 %d", len(numbers))
	}
	sources, _ := prepareAISources(doc)
	for _, source := range sources {
		public, _ := json.Marshal(source.Prompt)
		if strings.Contains(string(public), "33260019801") || strings.Contains(string(public), "23456") {
			t.Fatal("普通文本请求混入表四长编号")
		}
	}
}

// TestTargetVisionDoesNotCaptureRawNumber 用途 验证模型回包原值只供本机核验，用量记录不泄露编号。
// 参数 t 为已授权目标图片、回环模型及用量记录测试上下文。
// 返回值 无。
func TestTargetVisionDoesNotCaptureRawNumber(t *testing.T) {
	const expected = "ZJ2026000007"
	const observed = "ZJ2026000008"
	doc := targetCloudNumberFixture(t, "padded", expected)
	job, ok := prepareTargetVisionJob(doc, doc.TargetImages[0], nil)
	if !ok {
		t.Fatal("未能准备测试证明图")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wire, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(strings.ToLower(string(wire)), strings.ToLower(expected)) {
			t.Error("视觉请求正文泄露表内编号或读取失败")
		}
		response, _ := json.Marshal(map[string]string{
			"name": "合成政务平台", "level": "第三级", "number": observed,
		})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{"content": string(response)},
		}}})
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	var usage Usage
	ctx := WithUsageObserver(WithTargetImageAuthorization(t.Context()), func(_ context.Context, read Usage) {
		usage = read
	})
	receipt, err := model.runTargetVision(ctx, job, nil)
	if err != nil || receipt.Status != "issue_found" || !strings.Contains(receipt.Message, "不一致的项目：备案编号") {
		t.Fatalf("视觉回包应使用完整字段确认编号差异，状态=%q，错误=%v", receipt.Status, err)
	}
	logged, _ := json.Marshal(usage)
	if usage.Trace == nil || usage.Trace.RuleGroup != targetVisionGroup || usage.Content != nil ||
		strings.Contains(string(logged), observed) || strings.Contains(string(logged), expected) {
		t.Fatal("目标图调用台账应只记录可安全公开的任务信息")
	}
}

// checkExactTargetCertificateReading 用途 核对实际视觉回执状态、原件引用和发布脱敏。
// 参数 t、job、original、number、name、want、message 为测试上下文、任务、原件编号、转录值及预期。
// 返回值 无。
func checkExactTargetCertificateReading(t *testing.T, job targetVisionJob, original, number, name, want, message string) {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"name": name, "level": "第三级", "number": number})
	got := verifyCertificateVision(job, raw)
	if got.Status != want || !strings.Contains(got.Message, message) {
		t.Fatalf("视觉状态 = %q，预期 = %q，结论 = %q", got.Status, want, got.Message)
	}
	if got.Status == "" {
		return
	}
	if len(got.Evidence) < 2 || got.Evidence[0].WordAnchor.Row == 0 ||
		!slices.ContainsFunc(got.Evidence, func(ref Evidence) bool {
			return ref.Kind != "image" && strings.Contains(ref.Quote, platformNumberMask)
		}) {
		t.Fatal("应保留可定位的实际视觉与脱敏原文证据")
	}
	published, _ := json.Marshal(got)
	if strings.Contains(string(published), original) || strings.Contains(string(published), number) ||
		strings.Contains(strings.ToLower(string(published)), "zj00012") {
		t.Fatal("已发布视觉回执包含备案编号")
	}
}

// targetCloudNumberFixture 用途 通过真实 DOCX 解析生成三种常用原件布局及原图位置。
// 参数 t、layout、number 为测试上下文、Word 物理布局和合成备案编号。
// 返回值 可按表四范围派发的合成备案表。
func targetCloudNumberFixture(t *testing.T, layout, number string) Document {
	t.Helper()
	var xml strings.Builder
	xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:r><w:t>表四 新技术新应用场景</w:t></w:r></w:p><w:tbl>`)
	rows := [][]string{{"是否采用云计算技术", "☑是 □否"}, {"责任主体类型", "□云服务商 ☑云服务客户"}}
	if layout == "padded" {
		xml.WriteString(`<w:tr><w:tc><w:p><w:r><w:t>云服务商选择</w:t></w:r></w:p></w:tc><w:tc>
<w:p><w:r><w:t>云服务商为_合成服务商 _</w:t></w:r></w:p>
<w:p><w:r><w:t>平台安全等级 _第三级 _</w:t></w:r></w:p>
<w:p><w:r><w:t>平台名称_合成政务平台 _</w:t></w:r></w:p>
<w:p><w:r><w:t>平台备案编号_` + number + ` _</w:t></w:r></w:p>
</w:tc></w:tr>`)
	} else if layout == "merged" {
		rows = append(rows, []string{"云服务商选择：云服务商为：合成服务商 平台安全等级：第三级 " +
			"平台名称：合成政务平台 平台备案编号：" + number})
	} else {
		rows = append(rows, []string{"云平台名称", "合成政务平台"}, []string{"云平台安全等级", "第三级"})
		if layout == "inline" {
			rows = append(rows, []string{"云平台备案编号：" + number})
		} else {
			rows = append(rows, []string{"云平台备案编号", number})
		}
	}
	rows = append(rows, []string{"云平台的备案证明", ""})
	writeObjectFieldRows(&xml, rows)
	xml.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, xml.String())
	photo := &doc.Lines[len(doc.Lines)-1]
	photo.CertificateTechnology, photo.CertificateSlot = "cloud", doc.Lines[len(doc.Lines)-2].Location
	doc.TargetImages = []Image{{RuleID: "filing_certificate", CertificateTechnology: "cloud",
		Location: photo.Location + " · 内嵌图像 proof.png", MIME: "image/png", Data: []byte("test image")}}
	return doc
}
