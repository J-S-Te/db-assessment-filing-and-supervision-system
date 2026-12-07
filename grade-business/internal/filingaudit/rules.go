package filingaudit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
)

// Rule 保存备案内容审核表中的检查主题和可执行的判断要求。
type Rule struct {
	ID     string `json:"ruleId"`
	Title  string `json:"title"`
	Method string `json:"method"`
}

const (
	// SystemInformationRuleID 标识系统及定级对象名称的独立审核。
	SystemInformationRuleID = "system_information"
	// UnitInformationRuleID 标识单位信息、名录及表一字段的独立审核。
	UnitInformationRuleID = "unit_information"
	// LegacyIdentityRuleID 标识拆分前已经保存的合并审核。
	LegacyIdentityRuleID = "system_and_unit"
	// LegacyIdentityRuleTitle 用于展示拆分前的合并审核。
	LegacyIdentityRuleTitle = "系统信息和单位信息"
)

const filingObjectCountRule = "表一 14、15 数量核对。分别按同一字段块中的级别标签定位对应数量格及实填总数。" +
	"表一 14 的第二级至第五级分项合计应等于实填总数。总数为 1 时，只有一项填 1，其余三项填 0。" +
	"总数为 1 时记录填 1 的级别，有同对象的定级报告时与 R14 最终安全保护等级核对。表三 03 只作辅助依据，业务信息等级和系统服务等级不得代替最终等级。" +
	"表一 15 核对第一级至第五级及累计总数。累计包含本次和同单位已备案对象，同一对象只计一次，累计总数不得小于本次数。" +
	"14、15 各自给出带级别的分项相加算式、计算合计与实填总数，注明一致、冲突或具体不可读位置，分别引用总数格及各级数量格。" +
	"实填 0 有效，空白或级别归属不明不得按 0。表一 16 的说明归表一 15。只收到备案表时完成可证实的表内核验。" +
	"没有历史台账或编号分配记录时，仍可核验两栏表内数量。附件、表格和子系统的数量不作为定级对象数。"

const topologyAssetReviewRule = "R02-02 至 R02-07 分项核对物理环境、网络结构、网络边界、安全措施、设备部署及拓扑图，限定同一定级对象和同一实际范围。" +
	"按实际资产或图例明确标注的资产组逐项核对，分别引用原图观察和正文实填原文。" +
	"同一资产只在图或正文一侧出现时，另一侧范围完整且确实缺该资产才能判缺项，证据不足时待核。" +
	"只有清楚标注的数量或可逐一辨认的实际资产才可计数，按集群和合并节点的实际标注理解。" +
	"有可读拓扑图时对照适用的平台、区域、设备位置、链路、互联、边界控制点和定级范围，差异须有双方原文。无法核验的子项单独待核。" +
	"本机 OCR 只辅助定位。资产名称或数量认不清时分别记录待核，已核结论保留。"

var catalog = []Rule{
	{"object_number", "定级对象编号",
		filingObjectSerialRule + filingObjectCountRule},
	{SystemInformationRuleID, "系统信息",
		"核对备案表、定级报告中同一定级对象的系统名称。" +
			"核对定级报告标题、正文和结论表中同一对象的名称。" + reportConclusionNameRule},
	{UnitInformationRuleID, "单位信息",
		"核对备案表、定级报告中同一角色的单位名称。" +
			"按本地名录核验单位名称、统一社会信用代码和能够对应的单位属地。" +
			filingDistrictCodeRule + filingAffiliationRule + filingIndustrySelectionRule},
	{"classification_date", "定级时间",
		filingDatesRule + filingCoverDatesRule +
			"分别核对备案表、定级报告中实际记载的同类定级日期，核对报告与备案表的投入运行日期及其时间关系是否合理。" +
			"区分定级、填表、专家评审、报告落款和投入运行时间，按日期明确含义和可引用证据判断。"},
	{"seals", "报告用章",
		"按已知安全保护等级和本案适用的用章要求，分别核对备案表和定级报告中的适用用章。用章通过须引用对应文件和位置的图像。" +
			"图像未提供、不可读或未覆盖应盖章位置时，指出待查看的文件和位置。"},
	{"responsible_person", "主管人员",
		"核对定级报告中可识别的主管或安全责任人及职责对应关系。" +
			filingResponsibilityContactRule +
			"报告人员填写和跨材料姓名依文本证据判断，汇总保留各自的结论。"},
	{"protection_level", "安全保护等级",
		"分别核对备案表、定级报告中可对应的最终等级、业务信息等级和系统服务等级。" +
			protectionGradeFrequencyRule +
			"定级报告内逐条保留业务信息受损和系统服务受损涉及的客体、侵害程度、两张矩阵及最终等级形成依据。等级一致性和报告内部缺陷分别核对，保留各自的出处。"},
	{"assets", "被测对象资产",
		topologyAssetReviewRule + "按表二 03、表四和报告 R02-08 核对新技术采用情况及在对象构成中的实际用法。"},
	{"business_description", "业务描述准确性",
		"核对定级报告中的实际业务功能、系统规模、服务范围和服务对象，比较双方材料中对应的承载业务及新技术应用场景。" +
			filingServicePresenceRule +
			filingServiceSelectionRule +
			"分别核对与其他系统的互联说明和 R03-06 数据调用的填报。符合平台类或基础支撑类适用条件时，核对其已承载或计划承载的对象及对应等级。"},
	{"carried_data", "承载数据准确性",
		"核对定级报告关于数据类别、级别、规模、用途、存储、职责、实际处理活动和流转的说明。" +
			"按同一对象和数据口径核对 R03-06 数据调用与 R04 流转的对应关系。" +
			"备案表数据摸底调查适用时，逐项比对口径相同的实填字段。" +
			filingDataCaptionRule + filingDataExchangeRule + filingDataResponsibilityRule},
	{"responsible_entity", "责任主体合规性",
		"核对建设、运行维护、安全主管、定级责任及安全保护义务落实主体能否明确识别，所列角色和职责能否对应到本定级对象。" +
			"对照材料核对同一职责所填主体，认可有明确记载的兼任或委托关系。单位名称和日期字段本身的矛盾分别归单位信息和定级时间。"},
	{"filing_certificate", "备案证明",
		"依据表四已核验的技术选项及资产规则的采用情况，判定是否需要证明。适用时核对对应证明及其与适用对象的关系。" +
			filingCertificateRule + filingUnusedBigDataRule +
			"原件明确说明两类技术均未采用时可判不适用，需引用该说明。应用条件或所需证明无法确认时写明待核实的是哪一类技术、哪份材料或哪个条件。"},
}

// Rules 返回按审核表原顺序排列的正式条目。
// 参数 无。
// 返回值 调用方可安全读取的目录副本。
func Rules() []Rule { return slices.Clone(catalog) }

// RuleProfile 用途 返回正式规则目录的稳定指纹，供本地审核判断历史结论是否仍按同一口径产生。
// 参数 无。
// 返回值 包含规则标识、标题和核对口径的 SHA-256 摘要。
func RuleProfile() string { return ruleProfile(catalog) }

// ruleProfile 用途 计算给定规则目录的稳定指纹。
// 参数 rules 为待计算指纹的规则目录。
// 返回值 规则标识、标题和核对口径的 SHA-256 摘要。
func ruleProfile(rules []Rule) string {
	raw, err := json.Marshal(rules)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(raw)
	return "rules-" + hex.EncodeToString(digest[:])
}

// HasRule 判断提交的规则标识是否属于审核表。
// 参数 id 为规则标识。
// 返回值 属于当前正式规则时为真。
func HasRule(id string) bool {
	return slices.ContainsFunc(catalog, func(rule Rule) bool { return rule.ID == id })
}
