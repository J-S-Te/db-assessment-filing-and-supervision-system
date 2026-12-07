package filingaudit

import (
	"slices"
	"strings"
)

// pendingCertificateContentAtImage 用途 为已经有缺陷的规则挑出独立待核的证明图。
// 参数 doc、check、image 为当前备案表、已核验规则和批准区域。
// 返回值 待核事项明确指向本表同类证明的同一位置时为真。
func pendingCertificateContentAtImage(doc Document, check Result, image Image) bool {
	if doc.Kind != form || check.Status != "fail" || !filingCertificateVisualTarget(image) {
		return false
	}
	field := image.CertificateTechnology + "_certificate_content"
	return slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Field == field && (finding.Kind == "pending" || finding.Kind == "compare") &&
			slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == doc.materialKey() && ref.Quote != "" &&
					(ref.Kind == certificateImageKind+image.CertificateTechnology &&
						visualLocationIncludes(ref.Location, image.Location) ||
						ref.Kind == "image_location" && ref.Location == image.Location)
			})
	})
}

// isCertificateObservation 用途 判断当前观察是否明确归属某类已批准备案证明。
// 参数 source 为从图像核验阶段返回的内部来源。
// 返回值 带完整或局部观察的云或大数据证明时为真。
func isCertificateObservation(source preparedSource) bool {
	return source.Prompt.RuleID == "filing_certificate" &&
		(source.Prompt.CertificateTechnology == "cloud" || source.Prompt.CertificateTechnology == "bigdata") &&
		(source.Ref.Kind == "image" || source.Ref.Kind == "image_location")
}

// retainCertificateVisualObservations 用途 把实际观察与文字续审的执行结果分别保留。
// 参数 checks、observations 为原件的已核规则和本轮真实视觉观察。
// 返回值 备案证明保留图像位置与内容，其余规则结果原样返回。
func retainCertificateVisualObservations(checks []Result, observations []preparedSource) []Result {
	position := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "filing_certificate" })
	if position < 0 || !slices.ContainsFunc(observations, isCertificateObservation) {
		return checks
	}
	checks = slices.Clone(checks)
	check := &checks[position]
	check.Evidence = slices.Clone(check.Evidence)
	for _, source := range observations {
		if isCertificateObservation(source) && source.Ref.Quote != "" && !slices.Contains(check.Evidence, source.Ref) {
			check.Evidence = append(check.Evidence, source.Ref)
		}
	}
	return checks
}

// preservesIndependentCertificateDefect 用途 判断单件备案证明缺陷能否独立于图像待核项保留。
// 参数 doc、check 为同一份备案表和已经核验的单件规则结论。
// 返回值 有同表证据支撑的独立缺陷，且另一类别证明仍待核时为真。
func preservesIndependentCertificateDefect(doc Document, check Result) bool {
	if doc.Kind != form || check.RuleID != "filing_certificate" || check.Status != "fail" {
		return false
	}
	for _, image := range doc.Images {
		if !pendingCertificateContentAtImage(doc, check, image) {
			continue
		}
		prefix := image.CertificateTechnology + "_"
		if slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			otherTechnology := (strings.HasPrefix(finding.Field, "cloud_") || strings.HasPrefix(finding.Field, "bigdata_")) &&
				!strings.HasPrefix(finding.Field, prefix)
			separatePlatformField := strings.HasPrefix(finding.Field, prefix+"platform_")
			return finding.Kind == "defect" && (otherTechnology || separatePlatformField) &&
				slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
					return ref.materialKey() == doc.materialKey() && ref.Kind == "" &&
						ref.Location != "" && ref.Quote != ""
				})
		}) {
			return true
		}
	}
	return false
}
