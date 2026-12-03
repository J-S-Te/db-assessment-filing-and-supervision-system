package filingaudit

import "slices"

const (
	// ExpertOpinion 标识已经从当批附件识别出的定级专家评审意见。
	ExpertOpinion = "expert_opinion"
	// AuthorizationLetter 标识已经从当批附件识别出的备案委托或授权书。
	AuthorizationLetter = "authorization_letter"
)

/* 本期暂停以下两项 AI 核验，保留规则原文供恢复时使用。
【专家意见专项审核】
本轮原件是系统已检出的专家评审意见。核对原件中实际记载的定级对象、责任单位、评审结论、明确写明的两分项与最终等级。评审日期、明确标注的定级日期各按其含义核对。核对专家签字位置及可见状态，文字姓名或签字栏本身不足以证明已签。真实性交人工复核。
单件阶段输出读到的真实值及位置供终审关联。只有终审中确认对象和口径相同再与备案表、报告比较。选填的等级或其他内容缺少依据时指出待核，不能把未给出的等级反推为本报告等级。

【备案委托书专项审核】
本轮原件是系统已检出的委托书。核对委托方、受托方、指向的定级对象、委托事项、授权边界、载明日期或有效期。区分代办备案、建设、运维和定级责任。结合委托范围与主材料核对真实角色，局部授权不能证明责任转移。
核对实际可见签字或章印及其归属。已有模板或适用依据明确要求时才认定缺失，真实性交人工复核。单件保留各方和事项的出处，供终审确认关联。
*/

// IsSupplementalMaterial 用途 识别保持归档和查看能力的两类辅助材料。
// 参数 kind 为本轮材料类别。
// 返回值 专家意见或委托书时为真。
func IsSupplementalMaterial(kind string) bool {
	return kind == ExpertOpinion || kind == AuthorizationLetter
}

// FilingReviewMaterials 用途 从新发起的预审范围排除本期暂停的两类辅助原件。
// 参数 docs 为本批成功解析的附件及读取缺口。
// 返回值 用于本地和模型审查的附件列表，保持原附件记录和顺序。
func FilingReviewMaterials(docs []Document) []Document {
	return slices.DeleteFunc(slices.Clone(docs), func(doc Document) bool {
		return IsSupplementalMaterial(doc.Kind)
	})
}

// documentRules 用途 返回本期允许进入单件审查的规则。
// 参数 kind 为当前材料类别。
// 返回值 按目录排列的主材规则，暂停的辅助材料没有适用规则。
func documentRules(kind string) []Rule {
	if IsSupplementalMaterial(kind) {
		return nil
	}
	return Rules()
}
