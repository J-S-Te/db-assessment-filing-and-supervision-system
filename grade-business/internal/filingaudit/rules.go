package filingaudit

import "slices"

// Rule 保存备案内容审核表中的检查主题和可执行的判断要求。
type Rule struct {
	ID     string `json:"ruleId"`
	Title  string `json:"title"`
	Method string `json:"method"`
}

var catalog = []Rule{
	{"object_number", "定级对象编号", "核对五位对象编号的年份和本单位顺序号，按同一对象比对两份材料。分别核对本次对象数量和含本次的已备案通过对象累计数。"},
	{"system_and_unit", "系统信息和单位信息", "比较备案表和定级报告的单位与系统名称，核对备案表的单位地址及可核验的统一社会信用代码。" +
		filingDistrictCodeRule + filingAffiliationRule},
	{"classification_date", "定级时间", "比较备案表与定级报告中同一定级对象的定级时间，分别核对投入运行日期及其合理性。" + filingDatesRule},
	{"seals", "报告用章", "分别核对备案表和定级报告的用章说明，需查验章印时交人工复核。"},
	{"responsible_person", "主管人员", filingResponsibilityContactRule},
	{"protection_level", "安全保护等级", "比较备案表和定级报告的安全保护等级、业务信息保护等级及系统服务保护等级，核对定级报告的侵害客体和判定依据。"},
	{"assets", "被测对象资产", "核对拓扑图与定级报告的云平台、网络区域、互联和边界描述，并按同一口径核对备案表的部署范围、网络性质、云部署及存储位置。"},
	{"business_description", "业务描述准确性", "对照备案表业务描述、定级报告承载业务与系统服务描述，核对主要功能、服务对象和范围能否相互印证。" + filingServiceAudienceRule},
	{"carried_data", "承载数据准确性", "核对定级报告的数据类别、级别、存储、职责及流转。备案表适用表六时，对照同一对象和数据类别，区分系统交互和单位间流转。"},
	{"responsible_entity", "责任主体合规性", "核对责任主体和运维主体、单位及系统名称是否一致，并比较报告与备案表记载的投入运行时间。"},
	{"filing_certificate", "备案证明", "核对备案表内的云计算和大数据场景及适用的备案证明字段，结合定级报告核对技术场景和平台信息。" + filingCheckboxRule + filingCertificateRule},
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
