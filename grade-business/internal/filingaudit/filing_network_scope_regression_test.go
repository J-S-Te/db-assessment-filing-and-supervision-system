package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestFilingNetworkScopeSameCell 用途 校验表二部署范围的同格冲突及合理混合部署。
// 参数 t 为表驱动测试环境。
// 返回值 无。
func TestFilingNetworkScopeSameCell(t *testing.T) {
	const localOptions = "√1局域网        2城域网       3广域网      9其他"
	for _, test := range []struct {
		name, options, supplement, adjacent string
		wantDefect                          bool
	}{
		{"同格公网部署", localOptions, "实际部署范围：系统服务器分布部署在互联网节点，未在本单位局域网部署。", "", true},
		{"同格直接对公网服务", "☑１单机 □2互联网", "面向外部互联网用户直接提供在线服务。", "", true},
		{"同格公网部署简写", "☑局域网", "本系统实际采用公网部署。", "", true},
		{"仅写互联网公网部署", "☑局域网", "互联网公网部署", "", true},
		{"系统在公网部署", "☑局域网", "本系统在公网部署。", "", true},
		{"合理边界接入", localOptions, "局域网部署，通过边界网关实现互联网接入。", "", false},
		{"仅网关部署公网", localOptions, "本系统仅在局域网部署；边界网关部署在公网。", "", false},
		{"经由网关服务公网用户", localOptions, "通过边界网关面向外部互联网用户直接提供在线服务。", "", false},
		{"明确否定公网部署", localOptions, "系统服务器未部署在互联网节点。", "", false},
		{"尚未实施", localOptions, "计划将系统部署到公网。", "", false},
		{"模板示例", localOptions, "填写示例：系统服务器部署在互联网节点。", "", false},
		{"公网相关的内部部署", localOptions, "系统服务器部署在互联网接入区的内部局域网。", "", false},
		{"已经选择互联网", "☑1局域网 ☑2互联网", "系统服务器部署在互联网节点。", "", false},
		{"勾选其他范围", "☑1局域网 ☑9其他", "系统服务器部署在互联网节点。", "", false},
		{"不同物理格", localOptions, "", "系统服务器部署在互联网节点。", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := filingNetworkScopeDocument(t, test.options, test.supplement, test.adjacent)
			checks := PlanAuditSubchecks([]Document{doc}, Unit{})
			at := slices.IndexFunc(checks, func(check AuditSubcheck) bool {
				return check.Key == "filing_network_deploy_scope" && check.Status == "issue_found"
			})
			if (at >= 0) != test.wantDefect {
				t.Fatalf("部署范围缺陷应为 %t，得到 %t", test.wantDefect, at >= 0)
			}
			if at >= 0 {
				assertFilingNetworkScopeEvidence(t, checks[at])
			}
		})
	}
}

// filingNetworkScopeDocument 用途 构造有真实 Word 坐标的表二部署范围测试文档。
// 参数 t 为测试环境，options、supplement、adjacent 分别为勾选值、同格说明和相邻格正文。
// 返回值 走正式 DOCX 解析入口生成的备案表。
func filingNetworkScopeDocument(t *testing.T, options, supplement, adjacent string) Document {
	t.Helper()
	const docBegin = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`
	const tableBegin = `<w:p><w:r><w:t>表二 定级对象情况</w:t></w:r></w:p><w:tbl>`
	const paragraph = `<w:p><w:r><w:t>`
	const paragraphEnd = `</w:t></w:r></w:p>`
	markup := docBegin + tableBegin + `<w:tr><w:tc>` + paragraph + "06 网络平台" + paragraphEnd + `</w:tc>` +
		`<w:tc>` + paragraph + "部署范围" + paragraphEnd + `</w:tc><w:tc>` + paragraph + options + paragraphEnd +
		paragraph + supplement + paragraphEnd + `</w:tc><w:tc>` + paragraph + adjacent + paragraphEnd +
		`</w:tc></w:tr></w:tbl></w:body></w:document>`
	return parseSyntheticFilingDocx(t, markup)
}

// assertFilingNetworkScopeEvidence 用途 查验复核所需的两条证据都来自同一实际值格。
// 参数 t 为测试环境，check 为部署范围核验结果。
// 返回值 无。
func assertFilingNetworkScopeEvidence(t *testing.T, check AuditSubcheck) {
	t.Helper()
	if len(check.Evidence) != 2 || !strings.Contains(check.Message, "互联网") {
		t.Fatalf("缺陷应带勾选项、相冲突的原句及冲突说明：%+v", check)
	}
	choice, description := check.Evidence[0].WordAnchor, check.Evidence[1].WordAnchor
	if choice.Table != 1 || choice.Row != 1 || choice.Column != 3 ||
		description.Table != choice.Table || description.Row != choice.Row || description.Column != choice.Column ||
		choice.Paragraph == 0 || description.Paragraph <= choice.Paragraph {
		t.Fatalf("两个引文必须定位到同一第三列值格内的不同段落：%+v", check.Evidence)
	}
}
