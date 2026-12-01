package filingaudit

import "slices"

const (
	// ExpertOpinion 标识已经从当批附件识别出的定级专家评审意见。
	ExpertOpinion = "expert_opinion"
	// AuthorizationLetter 标识已经从当批附件识别出的备案委托或授权书。
	AuthorizationLetter = "authorization_letter"
)

const expertOpinionPrompt = `
【专家意见专项审核】
本轮原件是系统已检出的专家评审意见。核对原件中实际记载的定级对象、责任单位、评审结论、明确写明的两分项与最终等级。评审日期、明确标注的定级日期各按其含义核对。核对专家签字位置及可见状态，文字姓名或签字栏本身不足以证明已签。真实性交人工复核。
单件阶段输出读到的真实值及位置供终审关联。只有终审中确认对象和口径相同再与备案表、报告比较。选填的等级或其他内容缺少依据时指出待核，不能把未给出的等级反推为本报告等级。
`

const authorizationLetterPrompt = `
【备案委托书专项审核】
本轮原件是系统已检出的委托书。核对委托方、受托方、指向的定级对象、委托事项、授权边界、载明日期或有效期。区分代办备案、建设、运维和定级责任。结合委托范围与主材料核对真实角色，局部授权不能证明责任转移。
核对实际可见签字或章印及其归属。已有模板或适用依据明确要求时才认定缺失，真实性交人工复核。单件保留各方和事项的出处，供终审确认关联。
`

// IsSupplementalMaterial 表示材料已被识别为需要自动审核的辅助类型。
// 参数 kind 为本轮材料类别。
// 返回值 专家意见或委托书时为真。
func IsSupplementalMaterial(kind string) bool {
	return kind == ExpertOpinion || kind == AuthorizationLetter
}

// documentRules 根据辅助材料性质选取适用的审核主题。
// 参数 kind 为当前材料类别。
// 返回值 按正式目录排列的本件适用规则。
func documentRules(kind string) []Rule {
	var ids []string
	switch kind {
	case ExpertOpinion:
		ids = []string{"system_and_unit", "classification_date", "seals", "responsible_person", "protection_level"}
	case AuthorizationLetter:
		ids = []string{"system_and_unit", "seals", "responsible_entity"}
	default:
		return Rules()
	}
	return slices.DeleteFunc(Rules(), func(rule Rule) bool { return !slices.Contains(ids, rule.ID) })
}

// preserveSupplementalIssues 将辅助原件的一审问题和读取缺口保留在对应终审项。
// 参数 results、files 为当前终审结果和已识别的本批原件。
// 返回值 无，已证实主材料问题仍保留。
func preserveSupplementalIssues(results []Result, files []reviewedDocument) {
	for _, file := range files {
		if !IsSupplementalMaterial(file.doc.Kind) {
			continue
		}
		// 只对明确归类的辅助材料保留未核验状态，未上传材料不触发此分支。
		for _, rule := range documentRules(file.doc.Kind) {
			index := slices.IndexFunc(results, func(item Result) bool { return item.RuleID == rule.ID })
			if index < 0 {
				continue
			}
			check := Result{RuleID: rule.ID, Status: "manual",
				Message: "本批已检出“" + maskPersonalData(file.doc.FileName) + "”，该项缺少可核验的辅助材料依据。"}
			if n := slices.IndexFunc(file.checks, func(item Result) bool { return item.RuleID == rule.ID }); n >= 0 {
				check = file.checks[n]
			}
			current := results[index]
			switch {
			case check.Status == "fail" && current.Status == "fail":
				results[index] = mergeProvenIssues(current, check)
			case check.Status == "fail":
				results[index] = check
			case check.Status == "manual" && current.Status == "manual":
				results[index] = mergeProvenIssues(current, check)
			case check.Status == "manual" && current.Status != "fail" &&
				(len(file.checks) == 0 || check.Message == invalidEvidenceMessage):
				results[index] = check
			}
		}
	}
}
