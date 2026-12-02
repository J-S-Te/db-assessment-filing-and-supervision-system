package filingaudit

import "slices"

// Rule 保存备案内容审核表中的检查主题和可执行的判断要求。
type Rule struct {
	ID     string `json:"ruleId"`
	Title  string `json:"title"`
	Method string `json:"method"`
}

var catalog = []Rule{
	{"object_number", "定级对象编号",
		filingObjectSerialRule +
			"表一 14 核对本次备案对象数，表一 15 核对同一单位已备案对象加本次对象的累计数。两栏分别验算各级分项，累计数应不少于本次对象数。" +
			"数量依据不足时指出待核的表一栏位及实际范围。"},
	{"system_and_unit", "系统信息和单位信息",
		"核对备案表、定级报告和已检出的适用辅助材料中同一定级对象的系统名称及同一角色的单位名称。" +
			"按输入的本地名录核验单位名称、统一社会信用代码和能够对应的单位属地。" +
			filingDistrictCodeRule + filingAffiliationRule +
			"定级报告标题、正文和结论表的对象名称差异也归本项。" + reportConclusionNameRule},
	{"classification_date", "定级时间",
		filingDatesRule + filingCoverDatesRule +
			"分别核对备案表、定级报告和已检出的适用辅助材料中实际记载的同类定级日期，核对报告与备案表的投入运行日期及其时间关系是否合理。" +
			"区分定级、填表、专家评审、报告落款和投入运行时间，按日期明确含义和可引用证据判断。"},
	{"seals", "报告用章",
		"按已知安全保护等级和本案适用的用章要求，逐份核对备案表、定级报告、委托书等应盖章材料的用章。用章通过须引用对应文件和位置的图像。" +
			"图像未提供、不可读或未覆盖应盖章位置时，指出待查看的文件和位置。"},
	{"responsible_person", "主管人员",
		"分别核对定级报告中可识别的主管或安全责任人及职责对应关系，以及已检出的适用辅助材料签字位置。" +
			filingResponsibilityContactRule +
			"报告人员填写和跨材料姓名依文本证据判断，专家签字依对应原件图像判断。汇总保留各自的结论。"},
	{"protection_level", "安全保护等级",
		"分别核对备案表、定级报告和已检出的适用辅助材料中可对应的最终等级、业务信息等级和系统服务等级。" +
			protectionGradeFrequencyRule +
			"定级报告内逐条保留业务信息受损和系统服务受损涉及的客体、侵害程度、两张矩阵及最终等级形成依据。等级一致性和报告内部缺陷分别核对，保留各自的出处。"},
	{"assets", "被测对象资产",
		"核对定级报告的平台构成、资产或设备部署、网络区域、互联、边界、安全措施和可读拓扑之间的对应关系。" +
			"结合备案表核对部署范围、网络性质、云部署及存储位置。" +
			"报告采用新技术时核对其在对象构成和部署中的具体用法。明确区分可核实的图文差异与拓扑无法核验。"},
	{"business_description", "业务描述准确性",
		"核对定级报告中的实际业务功能、系统规模、服务范围和服务对象，与备案表中的对象情况、承载业务及新技术应用场景相比较。" +
			filingServiceAudienceRule +
			filingServiceSelectionRule +
			"分别说明与其他系统的互联和数据调用。符合平台类或基础支撑类适用条件时，核对其已承载或计划承载的对象及对应等级。"},
	{"carried_data", "承载数据准确性",
		"核对定级报告关于数据类别、级别、规模、用途、存储、职责、实际处理活动和流转的说明。" +
			"备案表数据摸底调查适用时，逐项比对口径相同的实填字段。" +
			filingDataCaptionRule + filingDataExchangeRule + filingDataResponsibilityRule},
	{"responsible_entity", "责任主体合规性",
		"核对建设、运行维护、安全主管、定级责任及安全保护义务落实主体能否明确识别，所列角色和职责能否对应到本定级对象。" +
			"对照材料核对同一职责所填主体，认可有明确记载的兼任或委托关系。主体名称或日期字段本身的矛盾分别由系统信息和单位信息、定级时间规则处理。"},
	{"filing_certificate", "备案证明",
		"核对新技术新应用表及相关原件记载的云计算和大数据场景。确认采用且需提供证明时，核对对应证明及其与适用对象的关系。" +
			filingCheckboxRule + filingCertificateRule + filingUnusedBigDataRule +
			"原件明确说明两类技术均未采用时可判不适用，需引用该说明。应用条件或所需证明无法确认时写明待核实的是哪一类技术、哪份材料或哪个条件。"},
}

// Rules 返回按审核表原顺序排列的正式条目。
// 参数 无。
// 返回值 调用方可安全读取的目录副本。
func Rules() []Rule { return slices.Clone(catalog) }

// HasRule 判断提交的规则标识是否属于审核表。
// 参数 id 为规则标识。
// 返回值 属于 11 项正式规则时为真。
func HasRule(id string) bool {
	return slices.ContainsFunc(catalog, func(rule Rule) bool { return rule.ID == id })
}
