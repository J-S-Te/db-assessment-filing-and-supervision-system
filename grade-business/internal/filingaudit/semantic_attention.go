package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var (
	reportAccountableUnit  = regexp.MustCompile(`^([^，。；]{2,56}?)(?:为|是)(?:该|本)?(?:定级对象的)?定级责任单位`)
	reportDutyBearer       = regexp.MustCompile(`网络安全保护义务由([^，。；]{2,56}?)(?:负责)?履行`)
	reportInternalService  = regexp.MustCompile(`(?:面向|供|为)(?:本单位|本机构|档案室)?内部[^，。；]{0,15}(?:人员|员工|用户)(?:使用|提供|办理)`)
	reportSupportStatement = regexp.MustCompile(`(?:本系统|本平台|本定级对象)(?:为|作为)[^。；\n，,]{0,50}(?:提供基础支撑|提供平台服务|提供基础设施服务)|向(?:其他|其它)定级对象提供(?:技术|基础)?支撑`)
)

// independentSupportExemption 用途 由备案表独立系统选项或报告明确的内部业务服务判定 R10-03 适用性。
// 参数 object、spec 为已识别的定级对象和支撑系统检查点。
// 返回值 原件明确属于独立业务服务且无同报告支撑声明时的不适用回执。
func independentSupportExemption(object semanticObject, spec checkpointRegistration) (AuditSubcheck, bool) {
	if object.unresolved || len(object.documents) == 0 {
		return AuditSubcheck{}, false
	}
	reportDoc := object.documents[len(object.documents)-1]
	if reportDoc.Kind != report || slices.ContainsFunc(reportDoc.Lines, func(line Line) bool {
		return reportSupportStatement.MatchString(line.Text)
	}) {
		return AuditSubcheck{}, false
	}
	ref, message := independentSupportEvidence(object.documents[0], reportDoc)
	if ref.Location == "" {
		return AuditSubcheck{}, false
	}
	check := AuditSubcheck{RuleID: spec.RuleID, Key: spec.CheckpointID, Title: "R10-03 支撑系统的等级",
		Status: "not_applicable", Message: message, Evidence: []Evidence{ref}}
	setFieldOccurrence(&check, reportDoc, "")
	return check, true
}

// independentSupportEvidence 用途 查找与外部平台支撑无关的明确业务服务原文。
// 参数 filing、reportDoc 为备案表候选和当前对象的定级报告。
// 返回值 同对象独立选项或内部服务说明及对应理由，无实际依据时返回空值。
func independentSupportEvidence(filing, reportDoc Document) (Evidence, string) {
	if groups := filingSubcheckTables(filing, 2); filing.Kind == form && len(groups) == 1 {
		claims, _ := formInterconnectionClaims(filing, groups[0])
		if len(claims.present) == 0 && len(claims.absent) == 1 {
			choice := comparable(selectedInterconnectionOption.ReplaceAllString(claims.absent[0].Quote, ""))
			if slices.Contains([]string{"其它独立系统", "其他独立系统"}, choice) {
				if ref, ok := semanticOriginalAnchor(filing, claims.absent[0]); ok {
					return ref, "备案表表二 07 已选填独立系统，支撑系统等级不适用。"
				}
			}
		}
	}
	if !completeWordAuditReport(reportDoc) {
		return Evidence{}, ""
	}
	for i, section := range semanticSectionCodes(reportDoc) {
		line := reportDoc.Lines[i]
		if section == "R10" && reportInternalService.MatchString(line.Text) {
			if ref, ok := semanticOriginalAnchor(reportDoc, reportDoc.evidenceAt(line.Location,
				evidenceQuote(maskPersonalData(line.Text)))); ok {
				return ref, "报告 R10 记载系统为内部人员提供业务功能，未说明为其他定级对象提供平台支撑。"
			}
		}
	}
	return Evidence{}, ""
}

// reportDutyAgreement 用途 核对 R01 定级责任单位与 R05 保护义务履行单位。
// 参数 doc 为同一个定级对象的完整报告。
// 返回值 两处角色均明确且单位全称相同的真实引用。
func reportDutyAgreement(doc Document) []Evidence {
	var names [2]string
	var refs [2]Evidence
	sections := semanticSectionCodes(doc)
	for i, line := range actualProtectionLines(doc.Lines) {
		if sections[i] != "R01" && sections[i] != "R05" {
			continue
		}
		slot := 0
		expr := reportAccountableUnit
		if sections[i] == "R05" {
			slot, expr = 1, reportDutyBearer
		}
		for _, clause := range auditFactClauses(line.Text) {
			match := expr.FindStringSubmatch(clause)
			if len(match) != 2 || !filled(match[1]) {
				continue
			}
			name := comparable(match[1])
			if names[slot] != "" && names[slot] != name {
				return nil
			}
			ref := doc.evidenceAt(line.Location, evidenceQuote(maskPersonalData(match[0])))
			if anchored, ok := semanticOriginalAnchor(doc, ref); ok {
				names[slot], refs[slot] = name, anchored
			}
		}
	}
	if names[0] == "" || names[0] != names[1] {
		return nil
	}
	return refs[:]
}

// semanticCloudCertificateGap 用途 区分已附图待查内容、已确认未附及原件范围不明。
// 参数 job、spec、materials 为当前语义包、云证明核验项和整批附件范围。
// 返回值 指向备案表实际证明栏的一条业务说明。
func semanticCloudCertificateGap(job semanticJob, spec checkpointRegistration, materials []MaterialReview) CoverageGap {
	doc := job.docs[0]
	gap := CoverageGap{Kind: GapKindVisualUnverified, AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		ScopeID: doc.ScopeID, SubcheckRuleID: spec.RuleID, SubcheckKey: spec.CheckpointID,
		SubcheckScopeKey: fieldSubcheckScope(doc, ""),
		Reason:           "请查看本系统所用云平台的备案证明，核对平台名称、保护等级和备案编号。"}
	if pictures := certificateImageEvidence(doc, "cloud"); len(pictures) > 0 {
		gap.Location = pictures[0].Location
		gap.Reason = "备案表表四已附云平台备案证明图片，请核对图中的平台名称、保护等级和备案编号。"
		return gap
	}
	if location := emptyCloudCertificateCell(doc); location != "" {
		gap.Location = location
		gap.Kind = GapKindFieldUnverified
		gap.Reason = "备案表表四云平台备案证明栏为空，请核对是否另附证明。"
		if len(materials) == 2 && len(job.docs) == 2 && slices.ContainsFunc(materials, func(item MaterialReview) bool {
			return item.AttachmentID == job.docs[1].AttachmentID && item.ScopeID == job.docs[1].ScopeID &&
				item.FileName == maskPersonalData(job.docs[1].FileName)
		}) {
			gap.Reason = "备案表表四已选用云计算，云平台备案证明栏为空，本批材料未附独立证明，请补充。"
		}
	}
	return gap
}

// emptyCloudCertificateCell 用途 确认表四的证明值格为空且没有任何图片标记。
// 参数 doc 为解析完整的备案表原件。
// 返回值 可定位的证明栏标题位置，位置不明确或存在可能的附件时留空。
func emptyCloudCertificateCell(doc Document) string {
	if doc.Kind != form || doc.UnreadableReason != "" || len(filingSubcheckTables(doc, 4)) != 1 {
		return ""
	}
	values, _ := anchoredTechnologyFields(doc, "cloud")
	selected, _ := valuesFor(values, technologyChoice)
	if !slices.Equal(selected, []string{"yes"}) {
		return ""
	}
	sections := semanticSectionCodes(doc)
	location := ""
	for i, line := range doc.Lines {
		match := wordCertificateLabel.FindStringSubmatch(strings.TrimSpace(line.Text))
		if sections[i] != "F04" || len(match) != 2 || !strings.HasPrefix(match[1], "云") {
			continue
		}
		if location != "" || line.Structure == nil || line.Structure.Table == 0 {
			return ""
		}
		column := line.Structure.Column + max(line.Structure.ColumnSpan, 1)
		found := false
		for _, cell := range doc.Lines[i+1:] {
			if cell.Structure == nil || cell.Structure.Table != line.Structure.Table || cell.Structure.Row != line.Structure.Row {
				break
			}
			if cell.Structure.Column == line.Structure.Column {
				if strings.TrimSpace(cell.Text) == "" && len(cell.WordImages)+len(cell.CertificateImages) == 0 {
					continue
				}
				return ""
			}
			if cell.Structure.Column != column || len(cell.WordImages)+len(cell.CertificateImages) != 0 ||
				!branchBlank(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(cell.Text), "附件："))) {
				return ""
			}
			found = true
		}
		if !found {
			return ""
		}
		location = line.Location
	}
	return location
}
