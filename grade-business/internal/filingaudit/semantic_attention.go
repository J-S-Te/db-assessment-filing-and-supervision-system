package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const (
	supportInfrastructureType = `(?:云计算平台|云服务平台|政务云平台|大数据平台|基础网络设施|网络基础设施|基础网络平台)`
	reportSupportSubject      = `(?:本系统|本平台|本定级对象)`
	otherClassifiedSystems    = `(?:其他|其它|多个|多套)(?:独立)?(?:定级系统|定级对象)`
)

var (
	reportAccountableUnit    = regexp.MustCompile(`^([^，。；]{2,56}?)(?:为|是)(?:该|本)?(?:定级对象的)?定级责任单位`)
	reportDutyBearer         = regexp.MustCompile(`网络安全保护义务由([^，。；]{2,56}?)(?:负责)?履行`)
	reportInfrastructureName = regexp.MustCompile(supportInfrastructureType + `$`)
	reportInfrastructureRole = regexp.MustCompile(
		`^` + reportSupportSubject + `(?:本身|自身)?(?:为|是|属于|作为)(?:一个|一套)?` +
			supportInfrastructureType + `(?:$|[，,。；、]|(?:主要)?(?:提供|承载|具备|用于))`)
	reportSupportStatement = regexp.MustCompile(
		`^(?:` + reportSupportSubject + `(?:本身|自身)?(?:实际|主要)?(?:为|是|属于|作为)?(?:一个|一套)?` +
			`(?:承载|托管|支撑)` + otherClassifiedSystems + `|` +
			`(?:` + reportSupportSubject + `(?:主要|统一|负责)?)?(?:向|为)` + otherClassifiedSystems +
			`[^。；\n，,]{0,35}提供(?:统一|公共)?(?:技术|平台|基础设施|基础)?支撑)`)
	reportBusinessService = regexp.MustCompile(
		`(?:提供|办理|处理|支持|实现|开展|服务于|用于|具有|功能包括|服务包括|供)[^。；\n，,]{2,}`)
)

// localSupportSystemCheck 用途 结清普通业务系统的适用性，明确成立的基础支撑类系统继续取证。
// 参数 object、spec 为已识别的定级对象和支撑系统检查点。
// 返回值 不适用或适用性不明的本地回执，确认应提取支撑对象等级时返回假。
func localSupportSystemCheck(object semanticObject, spec checkpointRegistration) (AuditSubcheck, bool) {
	reportDoc := object.documents[len(object.documents)-1]
	if !object.unresolved && reportDoc.UnreadableReason == "" && actualReportSupportRole(reportDoc) {
		return AuditSubcheck{}, false
	}

	check := AuditSubcheck{RuleID: spec.RuleID, Key: spec.CheckpointID, Title: "R10-03 支撑系统的等级",
		Status: "insufficient_evidence", Message: "未能从实际业务或系统服务说明确认支撑系统等级是否适用。"}
	setFieldOccurrence(&check, reportDoc, "")
	if !object.unresolved && reportDoc.UnreadableReason == "" {
		if ref, message := independentSupportEvidence(object.documents[0], reportDoc); ref.Location != "" {
			check.Status, check.Message, check.Evidence = "not_applicable", message, []Evidence{ref}
		}
	}
	return check, true
}

// actualReportSupportRole 用途 判断被定级的系统本身是否属于基础设施或承载其他独立定级对象。
// 参数 doc 为当前定级对象的报告。
// 返回值 实填名称明确属于受检平台类型，或报告正文有当前对象的支撑声明时为真。
func actualReportSupportRole(doc Document) bool {
	for _, name := range coreObjectNames(doc) {
		if reportInfrastructureName.MatchString(dateObjectName(name.text)) {
			return true
		}
	}
	for i, line := range actualProtectionLines(doc.Lines) {
		if doc.Lines[i].Structure != nil && doc.Lines[i].Structure.Table != 0 {
			continue
		}
		if supportRoleClaim(line.Text) {
			return true
		}
	}
	return false
}

// supportRoleClaim 用途 识别当前对象承载其他独立系统或自身属于基础设施的明确陈述。
// 参数 text 为已提取的当前定级报告正文。
// 返回值 存在肯定的支撑角色表述时为真。
func supportRoleClaim(text string) bool {
	return slices.ContainsFunc(auditFactClauses(text), func(clause string) bool {
		return reportInfrastructureRole.MatchString(clause) || reportSupportStatement.MatchString(clause)
	})
}

// independentSupportEvidence 用途 定位独立业务系统的勾选项或实际服务正文。
// 参数 filing、reportDoc 为同对象备案表候选和定级报告。
// 返回值 能说明不适用的原文和原因，缺乏可定位的实填时返回空值。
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
	sections := semanticSectionCodes(reportDoc)
	for i, line := range actualProtectionLines(reportDoc.Lines) {
		if sections[i] != "R10" && sections[i] != "R03" {
			continue
		}
		for _, clause := range auditFactClauses(line.Text) {
			if reportBusinessService.MatchString(clause) {
				ref := reportDoc.evidenceAt(line.Location, evidenceQuote(maskPersonalData(clause)))
				if anchored, ok := semanticOriginalAnchor(reportDoc, ref); ok {
					return anchored, "报告记载本系统提供业务应用服务，支撑系统等级不适用。"
				}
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
