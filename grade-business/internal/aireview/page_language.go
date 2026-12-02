package aireview

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// loadReviewRuleTitles 读取审核器随版本发布的规则标题，供问题卡片展示。
func loadReviewRuleTitles(path string) (map[string]string, error) {
	var pack struct {
		Rules []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"rules"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &pack) != nil {
		return nil, errors.New("无法读取审核规则的中文标题")
	}
	titles := make(map[string]string, len(pack.Rules))
	for _, rule := range pack.Rules {
		if title := chineseText(rule.Title); rule.ID != "" && title != "" {
			titles[rule.ID] = title
		}
	}
	if len(titles) == 0 {
		return nil, errors.New("审核规则包缺少中文标题")
	}
	return titles, nil
}

func chineseText(value string) string {
	if strings.ContainsFunc(value, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		return strings.TrimSpace(value)
	}
	return ""
}

// hiddenPageReason 用途：识别应从问题清单排除的审核原因码。
// 参数：reason 为正式或历史审核结果中的原因码。
// 返回值：原因码属于这些展示排除项时为真。
func hiddenPageReason(reason string) bool {
	switch reason {
	case "D_REPORT_APPLICABILITY_LABEL_CONFLICT",
		"D_REPORT_NA_REASON_WRONG_REQUIREMENT",
		"MATRIX_OBJECT_NOT_APPLICABLE_REASON_REQUIRED",
		"D_REPORT_ACCESS_OBJECT_GRANULARITY_UNSUPPORTED",
		"D_REPORT_TRUSTED_CHECK_WRONG_OBJECT",
		"D_REPORT_DEFAULT_ACCOUNT_DISPOSITION_UNSUPPORTED",
		"D_REPORT_AUDIT_FIELD_CORRESPONDENCE_UNSUPPORTED",
		"D_REPORT_AUDIT_COVERAGE_UNSUPPORTED",
		"D_REPORT_AUDIT_BACKUP_UNSUPPORTED",
		"D_REPORT_AUDIT_PROCESS_PROTECTION_UNSUPPORTED",
		"D_REPORT_HASH_STORAGE_CONFIDENTIALITY_UNSUPPORTED",
		"D_REPORT_SPACE_CLEARING_SCOPE_UNSUPPORTED",
		"D_REPORT_DESIGN_ONLY_INPUT_VALIDATION",
		"D_REPORT_TRANSMISSION_DATA_SCOPE_UNSUPPORTED":
		return true
	}
	return false
}

// hiddenSemanticObjectFinding 用途：根据附录 D 测评项与模型结论识别两类对象错配。
// 参数：control 和 item 为报载控制点与测评项，reason、observed、expected 为已采纳的模型说明。
// 返回值：受控客体粒度未对应或可信验证错指对象时为真。
func hiddenSemanticObjectFinding(control, item, reason string, observed, expected json.RawMessage) bool {
	detail := strings.Join([]string{reason, findingText(observed, false), findingText(expected, false)}, "\n")
	switch strings.TrimSpace(control) {
	case "访问控制":
		if !strings.Contains(item, "粒度") || !strings.Contains(item, "客体") {
			return false
		}
		return strings.Contains(reason, "客体") || (strings.Contains(reason, "粒度") &&
			!strings.Contains(reason, "主体") && strings.Contains(detail, "客体"))
	case "可信验证":
		differentTarget := []string{
			"其他类别", "其他对象", "其他设备", "其他方向", "另一类", "另一对象", "另一个对象",
			"另一设备", "对象不一致", "对象不对应", "对象不匹配", "对象错配", "对象类别不符",
			"与被测对象无关", "与当前对象无关", "错指", "写成对",
		}
		return slices.ContainsFunc(differentTarget, func(phrase string) bool {
			return strings.Contains(detail, phrase)
		})
	}
	return false
}

const unavailableFindingReason = "审核结果缺少可展示的中文原因，请结合原件核验。"

// findingExplanation 用途：把已确认的问题投影成报告使用者能直接核对的中文说明。
// 参数：title、ruleTitle、reason 来自正式审核，observed、expected 为实见与核对要求。
// 返回值：问题和原因。原始审核结论、来源和证据身份保持原值。
func findingExplanation(title, ruleTitle, reason string, observed, expected json.RawMessage) (string, string) {
	observation := findingText(observed, reason == "REPORT_CONTACT_EMAIL_FORMAT_MISMATCH")
	expectation := findingText(expected, false)
	if problem := concreteFindingTitles[reason]; problem != "" && observation != "" && expectation != "" {
		return problem, statement(observation) + statement(expectation)
	}
	switch reason {
	case "DUPLICATE_TABLE_OR_FIGURE_NUMBER":
		problem := "图表编号重复使用"
		if detail, ok := strings.CutPrefix(observation, "编号 "); ok {
			if number, ok := strings.CutSuffix(detail, " 出现在不同图表"); ok && number != "" {
				problem = "编号「" + number + "」重复使用"
			}
		}
		return problem, "审核发现同一编号对应多个独立图表。同一份材料里的独立图表应各用一个编号。"
	case "REPORT_CONTACT_EMAIL_FORMAT_MISMATCH":
		if observation != "" {
			return "联系人邮箱格式不正确", "原件的联系人邮箱栏填写为「" + observation + "」。该栏应填写联系人的电子邮件地址。"
		}
		return "联系人邮箱格式不正确", "联系人邮箱栏的填写内容未通过电子邮件地址的格式校验。"
	case "DECLARATION_ASSESSOR_NAME_MISMATCH":
		if observation != "" {
			return "声明落款的测评机构名称与报告不一致", statement(observation) + "声明落款应与报告所列的测评机构名称一致。"
		}
		return "声明落款的测评机构名称与报告不一致", "审核核对了声明落款与报告所列的测评机构名称，两者不同。"
	case matrixCountMismatch:
		c := matrixCountText(observation, "附录 C ", "附录 C 中")
		d := matrixCountText(expectation, "同对象同控制点附录 D ", "同一对象和控制点在附录 D 中")
		if c != "" && d != "" {
			return "附录 C 汇总数量与附录 D 明细不一致", c + "，" + d + "。"
		}
		return "附录 C 汇总数量与附录 D 明细不一致", "审核核对了同一测评对象、同一控制点的结果分类，汇总数量与明细数量不同。"
	case "PARSED_TEMPLATE_REQUIRED_MARK_ABSENT":
		if mark, ok := strings.CutPrefix(observation, "指定位置未见"); ok && mark != "" {
			return "未见" + mark, "按报告模板要求，原件的指定位置应有" + mark + "。审核在该位置未发现这项内容。"
		}
		return "模板要求的标记未见填写", reviewReasonMessages[reason]
	}

	problem := chineseText(title)
	if problem == "" {
		problem = ruleTitle
	}
	if problem == "" {
		problem = "报告问题待复核"
	}
	message := chineseText(reason)
	if message == "" {
		message = reviewReasonMessages[reason]
	}
	var parts []string
	if message != "" {
		parts = append(parts, statement(message))
	}
	if observation != "" && !strings.Contains(message, observation) {
		parts = append(parts, "审核记录为「"+observation+"」。")
	}
	if expectation != "" && expectation != observation {
		parts = append(parts, "本次核对要求为「"+expectation+"」。")
	}
	if len(parts) == 0 {
		return problem, unavailableFindingReason
	}
	return problem, strings.Join(parts, "")
}

var concreteFindingTitles = map[string]string{
	"FRONT_RISK_GRADE_DETAIL_COUNT_CONFLICT":            "前置风险汇总与第 5 章明细不一致",
	"SOURCE_CODE_DEVELOPER_NAME_CONFLICT":               "同一源代码审查问题的开发单位名称不一致",
	"D_REPORT_APPLICABILITY_LABEL_CONFLICT":             "不适用说明与符合性判定不一致",
	"D_REPORT_NA_REASON_WRONG_REQUIREMENT":              "不适用理由未对应当前测评项",
	"D_REPORT_DEFAULT_ACCOUNT_DISPOSITION_UNSUPPORTED":  "默认账户处置依据未说明",
	"D_REPORT_AUDIT_FIELD_CORRESPONDENCE_UNSUPPORTED":   "审计记录的字段对应关系未说明",
	"D_REPORT_AUDIT_COVERAGE_UNSUPPORTED":               "审计覆盖范围未说明",
	"D_REPORT_AUDIT_BACKUP_UNSUPPORTED":                 "审计日志定期备份依据未说明",
	"D_REPORT_AUDIT_PROCESS_PROTECTION_UNSUPPORTED":     "审计进程防中断依据未说明",
	"D_REPORT_HASH_STORAGE_CONFIDENTIALITY_UNSUPPORTED": "存储保密性的保护机制未说明",
	"D_REPORT_SPACE_CLEARING_WRONG_MEASURE":             "措施与存储空间清除要求不对应",
	"D_REPORT_SPACE_CLEARING_SCOPE_UNSUPPORTED":         "存储空间清除的覆盖范围未说明",
	"D_REPORT_BACKUP_FREQUENCY_MISMATCH":                "异地备份核查时效与测评项不一致",
	"D_REPORT_DESIGN_ONLY_INPUT_VALIDATION":             "输入有效性检验缺少实际核查依据",
	"D_REPORT_TRANSMISSION_DATA_SCOPE_UNSUPPORTED":      "传输判定未说明业务及个人数据范围",
}

func findingText(raw json.RawMessage, allowLiteral bool) string {
	var value string
	if json.Unmarshal(raw, &value) == nil {
		value = strings.TrimSpace(value)
		if allowLiteral || chineseText(value) != "" {
			return value
		}
		raw = json.RawMessage(value)
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}
	return ""
}

func statement(text string) string {
	if strings.HasSuffix(text, "。") || strings.HasSuffix(text, "！") || strings.HasSuffix(text, "？") {
		return text
	}
	return text + "。"
}

// matrixCountText 按 Reviewer 的四类计数回执保留状态与数量。
func matrixCountText(text, prefix, subject string) string {
	state, count, ok := recordedMatrixCount(text, prefix)
	if !ok {
		return ""
	}
	return subject + "标为「" + matrixViewLabels[state] + "」的有 " + strconv.Itoa(count) + " 项"
}

var reviewReasonMessages = map[string]string{
	"P2_PRIOR_CURRENT_REMEDIATION_VERIFICATION_REQUIRED":          "还缺少本期对照上期问题的复测或核验记录，暂无法确认整改情况。",
	"P2_PRIOR_NUMBERED_REPORT_AND_ISSUE_REQUIRED":                 "缺少可核对的上期报告编号或问题记录，暂无法确认是否对应同一问题。",
	"ANALYSIS_NO_ISSUES_SAME_SCOPE_REQUIRED":                      "缺少证据确认「未发现问题」的表述与实际分析范围一致。",
	"APPENDIX_DEVICE_NAME_OR_COVERAGE_REQUIRED":                   "需要补充附录中的设备名称或设备清单覆盖证据。",
	"APPENDIX_SELECTED_DEVICE_ROW_REQUIRED":                       "所选设备缺少可核对的附录表格记录。",
	"CONCLUSION_INDEPENDENT_INDICATOR_POPULATION_REQUIRED":        "缺少可独立核对的应测指标范围，无法复核结论。",
	"CRYPTO_CERTIFICATE_FIELD_UNRESOLVED":                         "密码产品认证证书的对应字段尚无法确认。",
	"D4_C_MEMBER_GROUP_SCOPE_REQUIRED":                            "需要确认附录 C 的成员与附录 D 对象组的范围是否一致。",
	"D4_C_MEMBER_IDENTITY_REQUIRED":                               "需要补充证据以确认附录 C 中的对应对象身份。",
	"D4_C_MEMBER_LABEL_SOURCE_REQUIRED":                           "附录 C 中的成员标签缺少可核对的原件来源。",
	"D4_C_MEMBER_SAME_NAME_ONLY":                                  "附录 C 与附录 D 的对象仅名称相同，尚无法确认是同一对象。",
	"D4_CRYPTO_CROSS_TABLE_IDENTITY_UNRESOLVED":                   "尚无法确认不同表格中的密码产品是否为同一对象。",
	"D4_LISTED_NAME_SOURCE_REQUIRED":                              "清单中的名称缺少可核对的原件来源。",
	"D4_OBJECT_TABLE_COVERAGE_INCOMPLETE":                         "附录 D 对象表的覆盖证据不完整。",
	"D4_SELECTED_OCCURRENCE_BINDING_REQUIRED":                     "尚无法将所选对象与对应的报告记录关联。",
	"D_ISSUE_SUMMARY_OBJECT_OR_LINK_REQUIRED":                     "缺少证据将附录 D 的测评对象或问题记录与问题汇总关联。",
	"D_ISSUE_SUMMARY_REQUIREMENT_LEVEL_UNPROVEN":                  "已有对应的测评条文，但暂无法确认附录 D 与问题汇总采用同一要求等级。",
	"FOUR_STATE_ROLLUP_DETAIL_COVERAGE_REQUIRED":                  "缺少足够的测评明细，无法核对四类测评结果的汇总。",
	"FRONT_COUNT_COMPONENTS_REQUIRED":                             "前置部分的汇总数量缺少可核对的分项数据。",
	"FRONT_NARRATIVE_PAGE_EVIDENCE_REQUIRED":                      "尚未找到足以核对前置部分叙述的原件页证据。",
	"GRADE_SUBJECT_OR_COMPONENT_REQUIRED":                         "尚无法确认等级描述所对应的测评主体或组成部分。",
	"INDICATOR_BASELINE_SUBITEM_COVERAGE_REQUIRED":                "缺少证据确认项目测评项已覆盖适用的基线子项。",
	"INDICATOR_PROJECT_CATALOG_RECEIPT_REQUIRED":                  "缺少可核对的项目指标清单回执。",
	"INDICATOR_PROJECT_DISPOSITION_EVIDENCE_REQUIRED":             "缺少证据说明项目如何采用、调整或排除该基线指标。",
	"INDICATOR_PROJECT_OBJECT_APPLICABILITY_REQUIRED":             "尚无法确认该项目指标是否适用于对应测评对象。",
	"ISSUE_ADJUSTMENT_REASON_OR_SCOPE_REQUIRED":                   "需要补充问题调整的理由或实际适用范围。",
	"ISSUE_ADVICE_OBJECT_ASSIGNMENT_REQUIRED":                     "整改建议缺少证据关联到对应的测评对象。",
	"ISSUE_CHAIN_PROBLEM_NUMBER_COMPETING":                        "存在多个可能对应的问题编号，无法确定唯一关联。",
	"ISSUE_CHAIN_PROBLEM_REFERENCE_REQUIRED":                      "缺少可追溯的问题编号或引用，无法关联问题记录。",
	"ISSUE_CHAIN_REQUIREMENT_SCOPE_REQUIRED":                      "缺少证据确认问题记录对应的测评要求和适用范围。",
	"MATRIX_DETAIL_SLOT_COVERAGE_REQUIRED":                        "测评结果矩阵的明细位置缺少完整的覆盖证据。",
	"MODEL_CALL_BUDGET_EXHAUSTED":                                 "本次审核的模型调用额度已用完，该审核项未执行。",
	"MODEL_ENVELOPE_INVALID":                                      "审核模型服务返回的数据格式不符合要求。",
	"MODEL_OUTPUT_INVALID":                                        "审核模型返回的内容未通过结果校验。",
	"MODEL_OUTPUT_TRUNCATED":                                      "审核模型的返回内容不完整，无法形成有效结果。",
	"MODEL_REQUEST_BYTES_LIMIT":                                   "审核项所需发送的数据超过模型请求大小限制。",
	"MODEL_REQUEST_TIMED_OUT":                                     "审核模型在规定时间内未返回结果。",
	"MODEL_TRANSPORT_ERROR":                                       "与审核模型服务通信失败，未能取得结果。",
	"OVERALL_DOWNGRADE_APPLICABLE_METHOD_REQUIRED":                "缺少证据确认整体降级判断所适用的方法。",
	"OVERALL_DOWNGRADE_COMPARABLE_GRADES_AND_METHOD_REQUIRED":     "缺少可比较的等级或所用方法，无法复核整体降级。",
	"P2_CONCLUSION_60_NOT_COVERED_BY_PRINTED_TABLE":               "报告所列结论表未覆盖符合率恰为 60% 的情形。",
	"P2_CONCLUSION_90_WITHOUT_MAJOR_RISK_NOT_COVERED":             "报告所列结论表未覆盖符合率恰为 90% 且无重大风险隐患的情形。",
	"P2_ISSUE_TIME_MAJOR_RISK_SOURCE_REQUIRED":                    "缺少证据确认出具报告时是否存在重大风险隐患。",
	"PARSED_REPORT_COUNT_COMPARISON_REQUIRED":                     "需要可核对的分项与汇总数量，才能确认统计是否一致。",
	"PARSED_REPORT_MATRIX_DETAIL_IDENTITY_OR_POPULATION_REQUIRED": "矩阵明细的对象身份或应包含的记录范围尚未确认。",
	"PARSED_REPORT_MATRIX_DETAIL_POPULATION_NOT_CLOSED":           "矩阵明细的记录范围尚未核对完整，无法确认汇总是否准确。",
	"PARSED_REPORT_MATRIX_DETAIL_CELLS_REQUIRED":                  "附录 C 该对象和控制点的四类结果计数未能全部从原格核实，暂无法与附录 D 明细比较。",
	"PARSED_REPORT_MATRIX_RESULT_AXES_INCOMPLETE":                 "测评矩阵的分类或维度不完整，无法核对结果汇总。",
	"PARSED_TEMPLATE_PLATFORM_WHOLE_SCOPE_REQUIRED":               "缺少证据确认平台相关说明覆盖本次测评的完整范围。",
	"PARSED_TEMPLATE_PRESENCE_UNDETERMINED":                       "原件证据不足，暂无法判断指定位置是否填写了模板要求的内容。",
	"PARSED_TEMPLATE_REQUIRED_MARK_ABSENT":                        "已核查原件对应位置，未见报告模板要求的标记。",
	"PARSED_TEMPLATE_TEST_EXECUTION_REQUIRED":                     "缺少证据确认报告所要求的测试是否执行。",
	"PARSED_TEMPLATE_TEST_EXPLANATION_LINK_OR_COVERAGE_REQUIRED":  "测试结果与说明的对应关系或覆盖范围尚无法确认。",
	"PARSER_CROSS_TABLE_SHARED_OBJECT_IDENTITY_REQUIRED":          "缺少证据确认不同表格中的记录是否指向同一对象。",
	"PARSER_LOGICAL_RECORD_OR_SCOPE_UNRESOLVED":                   "解析结果尚无法确认对应记录或适用范围。",
	"PARSER_PENETRATION_TEST_EVIDENCE_REQUIRED":                   "缺少可供审核核对的渗透测试证据。",
	"PARSER_RULE_APPLICABLE_RECORD_OR_FACT_REQUIRED":              "缺少足以判断该规则是否适用的报告记录或事实。",
	"PARSER_TARGET_COVERAGE_OR_SOURCE_INCOMPLETE":                 "本次解析未完整覆盖所需内容，或相关内容缺少可追溯来源。",
	"PARSER_TOPOLOGY_GRAPH_PARTIAL_OR_UNREAD":                     "拓扑图尚未完整读取，无法据此确定审核结论。",
	"PARSER_VULNERABILITY_SCAN_EVIDENCE_REQUIRED":                 "缺少可供审核核对的漏洞扫描证据。",
	"REPORT_FIELD_COVERAGE_REQUIRED":                              "报告所需字段的内容和覆盖范围尚未得到证实。",
	"RISK_ADJUSTMENT_SAME_ISSUE_OR_OBJECTS_REQUIRED":              "尚无法确认风险调整针对同一问题和测评对象。",
	"RISK_ADVICE_SAME_ISSUE_OBJECTS_UNPROVEN":                     "尚无法确认风险记录和整改建议指向同一问题及测评对象。",
	"RISK_ASSOCIATED_THREAT_SOURCE_REQUIRED":                      "关联威胁缺少可核对的原件来源。",
	"RISK_THREAT_REFERENCE_OR_CLASSIFICATION_REQUIRED":            "缺少可核对的威胁引用或分类依据。",
	"RULE_DISABLED": "该规则在本次启用的审核配置中处于停用状态。",
	"SEMANTIC_COUNTER_OR_EXCEPTION_UNRESOLVED":     "反向证据或适用例外尚未核实，无法确定结论。",
	"SUMMARY_D_ITEM_OBJECT_OR_REFERENCE_REQUIRED":  "问题汇总缺少可用于对应附录 D 的对象信息或原文引用。",
	"TEMPLATE_TABLE_TRIGGER_OR_COVERAGE_REQUIRED":  "需核实表格的适用条件或应覆盖的范围。",
	"TEST_EXPLANATION_APPENDIX_REFERENCE_REQUIRED": "测试说明缺少可追溯的附录引用。",
	"TEST_EXPLANATION_PRESENCE_SOURCE_REQUIRED":    "尚无法从原件确认是否填写了测试说明。",
}
