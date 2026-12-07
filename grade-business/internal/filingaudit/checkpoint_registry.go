package filingaudit

// checkpointMode 声明需要何种执行职责。确定性裁决仍需要验明其输入和原件范围。
type checkpointMode string

const (
	codeOnly   checkpointMode = "CODE_ONLY"
	aiExtract  checkpointMode = "AI_EXTRACT"
	aiSemantic checkpointMode = "AI_SEMANTIC"
)

// checkpointBundle 标识固定的证据主题。一份原件章节可以供多个主题取证。
type checkpointBundle string

const (
	bundleA checkpointBundle = "A" // 对象、单位、日期和责任
	bundleB checkpointBundle = "B" // 资产、拓扑、签章和技术证明
	bundleC checkpointBundle = "C" // 承载业务、互联和服务
	bundleD checkpointBundle = "D" // 两条等级论证及最终结论
	bundleE checkpointBundle = "E" // 承载数据、处理和流转
)

// checkpointBundleReportSections 描述语义包需要联读的报告章节，保留模板顺序。
var checkpointBundleReportSections = map[checkpointBundle][]string{
	bundleA: {"R01", "R02", "R05", "R14"},
	bundleB: {"R02", "R14"},
	bundleC: {"R03", "R10"},
	bundleD: {"R06", "R07", "R08", "R09", "R10", "R11", "R12", "R13", "R14"},
	bundleE: {"R03", "R04", "R06", "R08", "R09"},
}

// checkpointTrigger 保存适用前提。缺证时仍须登记待核，明确不适用才可排除。
type checkpointTrigger string

const (
	onForm              checkpointTrigger = "filing_form"
	onReport            checkpointTrigger = "classification_report"
	onPairedObject      checkpointTrigger = "same_object_form_and_report"
	onMainMaterial      checkpointTrigger = "main_material"
	onOneFilingObject   checkpointTrigger = "one_current_object_with_paired_report"
	onReportNumber      checkpointTrigger = "report_contains_same_kind_object_number"
	onBoundUnit         checkpointTrigger = "trusted_unit_directory_bound"
	onIndustryOther     checkpointTrigger = "table1_industry_other_selected"
	onSubsystem         checkpointTrigger = "table2_is_subsystem"
	onInternet          checkpointTrigger = "table2_internet_selected"
	onCrossProvince     checkpointTrigger = "table2_cross_province_selected"
	onCrossCity         checkpointTrigger = "table2_cross_city_selected"
	onReportAttached    checkpointTrigger = "table3_report_declared_present"
	onExpertState       checkpointTrigger = "table3_expert_state_present"
	onExpertReview      checkpointTrigger = "table3_expert_review_completed"
	onSupervisor        checkpointTrigger = "table3_supervisory_department_exists"
	onSupervisorReview  checkpointTrigger = "table3_supervisory_review_completed"
	onNewTechnology     checkpointTrigger = "new_technology_applies"
	onTechnologySection checkpointTrigger = "table4_technology_section_present"
	onTableFive         checkpointTrigger = "level_3_or_above"
	onTableSix          checkpointTrigger = "level_2_or_above_data_unit"
	onPersonalInfo      checkpointTrigger = "table6_personal_info_selected"
	onOtherData         checkpointTrigger = "table6_other_data_source_selected"
	onSubsystemRows     checkpointTrigger = "report_has_subsystem_table"
	onSupportPlatform   checkpointTrigger = "actual_platform_or_base_support"
	onDataFlow          checkpointTrigger = "same_object_data_and_flow_direction"
	onSignRequired      checkpointTrigger = "material_seal_required"
	onCloudCustomer     checkpointTrigger = "cloud_customer_platform_proof_required"
	onBigDataUser       checkpointTrigger = "big_data_application_or_resource_proof_required"
)

// checkpointRegistration 声明稳定检查点标识、执行职责和取证范围。
// ReportCheck 使用现行报告模板章或子项号。仅备案表或名录的检查点留空。
// 同一检查点在不同对象、物理行或图像区域的实例仍由现有范围键区分。
type checkpointRegistration struct {
	RuleID       string
	CheckpointID string
	Mode         checkpointMode
	Bundle       checkpointBundle
	Trigger      checkpointTrigger
	ReportCheck  string
}

// checkpointRegistry 衔接 D1 子项回执和语义规则。Phase 1 只登记声明，既有计划仍负责执行。
var checkpointRegistry = append([]checkpointRegistration{
	// 备案表编号、数量和表级清点。
	{"object_number", filingObjectField, codeOnly, bundleA, onForm, ""},
	{"object_number", "report_object_number", aiExtract, bundleA, onReportNumber, "R02"},
	{"object_number", "object_number_pair", codeOnly, bundleA, onReportNumber, "R02"},
	{"object_number", filingCurrentCount, codeOnly, bundleA, onForm, ""},
	{"object_number", filingTotalCount, codeOnly, bundleA, onForm, ""},
	{"object_number", filingCountRelation, codeOnly, bundleA, onForm, ""},
	{"object_number", filingCurrentReportLevelField, codeOnly, bundleA, onOneFilingObject, "R14"},
	{"object_number", filingTableCountPrefix + "1_count", codeOnly, bundleA, onForm, ""},
	{"object_number", filingTableCountPrefix + "2_count", codeOnly, bundleA, onForm, ""},
	{"object_number", filingTableCountPrefix + "3_count", codeOnly, bundleA, onForm, ""},
	{"object_number", filingTableCountPrefix + "4_count", codeOnly, bundleB, onNewTechnology, "R02-08"},
	{"object_number", filingTableCountPrefix + "5_count", codeOnly, bundleD, onTableFive, "R14"},
	{"object_number", filingTableCountPrefix + "6_count", codeOnly, bundleE, onTableSix, "R04"},

	// 对象名称、单位名录、日期、对应角色。
	{SystemInformationRuleID, "filing_cover_system_name", codeOnly, bundleA, onForm, ""},
	{SystemInformationRuleID, "report_system_name", aiExtract, bundleA, onReport, "R02-01"},
	{SystemInformationRuleID, "report_system_name_consistency", codeOnly, bundleA, onReport, "R14-03"},
	{SystemInformationRuleID, reportConclusionNameField, codeOnly, bundleA, onPairedObject, "R14-03"},
	{SystemInformationRuleID, filingBranchPrefix + "parent_system", codeOnly, bundleA, onSubsystem, ""},
	{UnitInformationRuleID, "filing_cover_unit_name", codeOnly, bundleA, onForm, ""},
	{UnitInformationRuleID, "filing_unit_address", codeOnly, bundleA, onForm, ""},
	{UnitInformationRuleID, unitPostcodeField, codeOnly, bundleA, onForm, ""},
	{UnitInformationRuleID, unitTypeSelection.key, codeOnly, bundleA, onForm, ""},
	{UnitInformationRuleID, unitIndustrySelection.key, codeOnly, bundleA, onForm, ""},
	{UnitInformationRuleID, filingIndustryOtherRemarkField, codeOnly, bundleA, onIndustryOther, ""},
	{UnitInformationRuleID, "filing_industry_identity", aiSemantic, bundleA, onBoundUnit, ""},
	{UnitInformationRuleID, "report_unit_name", aiExtract, bundleA, onReport, "R01-07"},
	{UnitInformationRuleID, "report_unit_name_match", codeOnly, bundleA, onReport, "R01-07"},
	{UnitInformationRuleID, filingBranchPrefix + "parent_unit", codeOnly, bundleA, onSubsystem, ""},
	{"classification_date", "filing_cover_dates", codeOnly, bundleA, onForm, ""},
	{"classification_date", "filing_form_dates", codeOnly, bundleA, onForm, ""},
	{"classification_date", "report_classification_date", aiExtract, bundleA, onReport, "R14"},
	{"classification_date", "report_commission_date", aiExtract, bundleA, onReport, "R01"},
	{"classification_date", crossDateFieldPrefix + "classification_date", codeOnly, bundleA, onPairedObject, "R14"},
	{"classification_date", crossDateFieldPrefix + "commission_date", codeOnly, bundleA, onPairedObject, "R01"},
	{"responsible_person", "report_direct_supervisor", aiExtract, bundleA, onReport, "R05-02"},
	{"responsible_person", personnelContactField, codeOnly, bundleA, onPairedObject, "R05-02"},
	{UnitInformationRuleID, unitLeadIdentityField, codeOnly, bundleA, onForm, ""},
	{UnitInformationRuleID, unitLeadResponsibilityField, aiSemantic, bundleA, onForm, ""},
	{"responsible_entity", "filing_network_security_department", codeOnly, bundleA, onForm, ""},
	{"responsible_entity", "filing_data_security_department", codeOnly, bundleA, onForm, ""},
	{"responsible_entity", "filing_network_security_contact", codeOnly, bundleA, onForm, ""},
	{"responsible_entity", "filing_data_security_contact", codeOnly, bundleA, onForm, ""},
	{"responsible_entity", "report_construction_month", aiExtract, bundleA, onReport, "R01-01"},
	{"responsible_entity", "report_builder", aiSemantic, bundleA, onReport, "R01-02"},
	{"responsible_entity", "report_operator", aiSemantic, bundleA, onReport, "R01-03"},
	{"responsible_entity", "report_security_department", aiSemantic, bundleA, onReport, "R01-04"},
	{"responsible_entity", "report_classification_owner", aiSemantic, bundleA, onReport, "R01-05"},
	{"responsible_entity", "report_network_protection_duty", aiSemantic, bundleA, onReport, "R01-06"},
	{"responsible_entity", "report_data_protection_duty", aiSemantic, bundleA, onReport, "R01-06"},
	{"responsible_entity", "report_duty_unit", aiSemantic, bundleA, onReport, "R05-01"},
	{"responsible_entity", "report_duty_division", aiSemantic, bundleA, onReport, "R05-02"},
	{"responsible_entity", "report_duty_consistency", aiSemantic, bundleA, onReport, "R05-03"},

	// 适用用章、实际资产、新技术和证明。
	{"seals", "filing_cover_seal", aiExtract, bundleB, onSignRequired, ""},
	{"seals", "report_seal", aiExtract, bundleB, onSignRequired, "R14"},
	{"assets", "filing_object_type", codeOnly, bundleB, onForm, ""},
	{"assets", "filing_network_deploy_scope", codeOnly, bundleB, onForm, ""},
	{"assets", "filing_network_nature", codeOnly, bundleB, onForm, ""},
	{"assets", filingBranchPrefix + "internet_source_ip", codeOnly, bundleB, onInternet, ""},
	{"assets", filingBranchPrefix + "internet_domain", codeOnly, bundleB, onInternet, ""},
	{"assets", filingBranchPrefix + "internet_protocol_port", codeOnly, bundleB, onInternet, ""},
	{"assets", "report_physical_environment", aiSemantic, bundleB, onReport, "R02-02"},
	{"assets", "report_network_structure", aiSemantic, bundleB, onReport, "R02-03"},
	{"assets", "report_network_boundary", aiSemantic, bundleB, onReport, "R02-04"},
	{"assets", "report_security_measures", aiSemantic, bundleB, onReport, "R02-05"},
	{"assets", "report_equipment_deployment", aiSemantic, bundleB, onReport, "R02-06"},
	{"assets", topologyOCRCheck, aiSemantic, bundleB, onReport, "R02"},
	{"assets", "report_topology_scope", aiSemantic, bundleB, onReport, "R02-07"},
	{"assets", topologyAssetCountField, aiExtract, bundleB, onReport, "R02-07"},
	{"assets", "topology_vs_text_count", codeOnly, bundleB, onReport, "R02-07"},
	{"assets", "report_technology_usage", aiSemantic, bundleB, onReport, "R02-08"},
	{"assets", "form_report_technology_usage", aiSemantic, bundleB, onPairedObject, "R02-08"},
	{"assets", filingBranchPrefix + "materials_applicability", codeOnly, bundleB, onMainMaterial, ""},
	{"filing_certificate", "cloud_certificate_applicability", codeOnly, bundleB, onMainMaterial, "R02-08"},
	{"filing_certificate", "bigdata_certificate_applicability", codeOnly, bundleB, onMainMaterial, "R02-08"},
	{"filing_certificate", "cloud_certificate_provided", codeOnly, bundleB, onCloudCustomer, ""},
	{"filing_certificate", "bigdata_certificate_provided", codeOnly, bundleB, onBigDataUser, ""},
	{"filing_certificate", "cloud_certificate_content", aiExtract, bundleB, onCloudCustomer, "R02-08"},
	{"filing_certificate", "bigdata_certificate_content", aiExtract, bundleB, onBigDataUser, "R02-08"},
	{"filing_certificate", "cloud_certificate_identity_pair", codeOnly, bundleB, onCloudCustomer, "R02-08"},
	{"filing_certificate", "bigdata_certificate_identity_pair", codeOnly, bundleB, onBigDataUser, "R02-08"},

	// 服务对象、相对独立业务和 R03 的真实子系统行。
	{"business_description", "filing_business_type", codeOnly, bundleC, onForm, ""},
	{"business_description", "filing_business_description", aiSemantic, bundleC, onForm, ""},
	{"business_description", filingBranchPrefix + "cross_province_quantity", codeOnly, bundleC, onCrossProvince, ""},
	{"business_description", filingBranchPrefix + "cross_city_quantity", codeOnly, bundleC, onCrossCity, ""},
	{"business_description", "report_business_boundary", aiSemantic, bundleC, onReport, "R03-01"},
	{"business_description", "report_business_functions", aiSemantic, bundleC, onReport, "R03-02"},
	{"business_description", "report_service_audience", aiSemantic, bundleC, onReport, "R03-03"},
	{"business_description", "report_business_scale", aiSemantic, bundleC, onReport, "R03-04"},
	{"business_description", "report_interconnection", aiSemantic, bundleC, onReport, "R03-05"},
	{"business_description", "filing_interconnection_consistency", aiSemantic, bundleC, onPairedObject, "R03-05"},
	{"business_description", "report_system_data_call", aiSemantic, bundleC, onReport, "R03-06"},
	{"business_description", "report_subsystem_consistency", aiSemantic, bundleC, onSubsystemRows, "R03-07"},
	{"business_description", reportSubsystemRowField, aiExtract, bundleC, onSubsystemRows, "R03-07"},
	{"business_description", "report_system_service_scope", aiSemantic, bundleC, onReport, "R10-01"},
	{"business_description", "report_system_service_audience", aiSemantic, bundleC, onReport, "R10-02"},
	{"business_description", "report_support_system_levels", aiExtract, bundleC, onSupportPlatform, "R10-03"},

	// 客体和程度取证、两条独立论证、矩阵与最终等级。
	{"protection_level", "filing_business_grade", codeOnly, bundleD, onForm, ""},
	{"protection_level", "filing_service_grade", codeOnly, bundleD, onForm, ""},
	{"protection_level", "filing_final_grade", codeOnly, bundleD, onForm, ""},
	{"protection_level", "business_subject", aiExtract, bundleD, onReport, "R07"},
	{"protection_level", "business_impact_subject", aiSemantic, bundleD, onReport, "R08-01"},
	{"protection_level", "business_degree", aiExtract, bundleD, onReport, "R08-02"},
	{"protection_level", "business_impact_reason", aiSemantic, bundleD, onReport, "R08-03"},
	{"protection_level", "business_report_grade", aiExtract, bundleD, onReport, "R09-01"},
	{"protection_level", "business_data_grade_floor", codeOnly, bundleD, onReport, "R09-01"},
	{"protection_level", "business_matrix", codeOnly, bundleD, onReport, "R09-02"},
	{"protection_level", "business_matrix_labels", codeOnly, bundleD, onReport, "R09-03"},
	{"protection_level", "business_matrix_fill", codeOnly, bundleD, onReport, "R09-04"},
	{"protection_level", "service_subject", aiExtract, bundleD, onReport, "R11-01"},
	{"protection_level", "service_impact_subject", aiSemantic, bundleD, onReport, "R11-02"},
	{"protection_level", "service_degree", aiExtract, bundleD, onReport, "R12-01"},
	{"protection_level", "service_impact_reason", aiSemantic, bundleD, onReport, "R12-02"},
	{"protection_level", "service_report_grade", aiExtract, bundleD, onReport, "R13-01"},
	{"protection_level", "service_matrix", codeOnly, bundleD, onReport, "R13-01"},
	{"protection_level", "service_matrix_labels", codeOnly, bundleD, onReport, "R13-02"},
	{"protection_level", "service_matrix_fill", codeOnly, bundleD, onReport, "R13-03"},
	{"protection_level", "report_two_component_grades", codeOnly, bundleD, onReport, "R14-01"},
	{"protection_level", "report_actual_final_grade", aiExtract, bundleD, onReport, "R14-02"},
	{"protection_level", "report_final_grade_maximum", codeOnly, bundleD, onReport, "R14-02"},
	{"protection_level", "report_final_grade_table", codeOnly, bundleD, onReport, "R14-03"},
	{"protection_level", "compare_business_grade", codeOnly, bundleD, onPairedObject, "R09"},
	{"protection_level", "compare_service_grade", codeOnly, bundleD, onPairedObject, "R13"},
	{"protection_level", finalProtectionComparisonField, codeOnly, bundleD, onPairedObject, "R14"},

	// 数据原件范围、可定位实填及按同类数据的跨材料互证。
	{"carried_data", filingDataCaptionField, codeOnly, bundleE, onTableSix, ""},
	{"carried_data", "filing_data_name", codeOnly, bundleE, onTableSix, ""},
	{"carried_data", "filing_data_grade", codeOnly, bundleE, onTableSix, ""},
	{"carried_data", "filing_data_category", codeOnly, bundleE, onTableSix, ""},
	{"carried_data", filingBranchPrefix + "personal_selection", codeOnly, bundleE, onTableSix, ""},
	{"carried_data", filingBranchPrefix + "personal_count", codeOnly, bundleE, onPersonalInfo, ""},
	{"carried_data", "filing_data_volume", codeOnly, bundleE, onTableSix, ""},
	{"carried_data", filingBranchPrefix + "monthly_growth", codeOnly, bundleE, onTableSix, ""},
	{"carried_data", "filing_data_sources", codeOnly, bundleE, onTableSix, ""},
	{"carried_data", filingBranchPrefix + "other_data_source", codeOnly, bundleE, onOtherData, ""},
	{"carried_data", "filing_storage_location", codeOnly, bundleE, onTableSix, ""},
	{"carried_data", "report_data_system_scope", aiSemantic, bundleE, onReport, "R04-01"},
	{"carried_data", "report_data_categories", aiExtract, bundleE, onReport, "R04-02"},
	{"carried_data", "report_data_storage_location", aiExtract, bundleE, onReport, "R04-03"},
	{"carried_data", "report_data_responsibility", aiExtract, bundleE, onReport, "R04-04"},
	{"carried_data", "report_data_classification", aiExtract, bundleE, onReport, "R04-05"},
	{"carried_data", "report_data_exchange", aiSemantic, bundleE, onReport, "R04-06"},
	{"carried_data", "report_data_processing", aiSemantic, bundleE, onReport, "R04-07"},
	{"carried_data", dataCallFlowField, aiSemantic, bundleE, onDataFlow, "R03-06"},
	{"carried_data", "report_business_data_volume", aiExtract, bundleE, onReport, "R06"},
	{"carried_data", "report_business_data_category_pair", codeOnly, bundleE, onReport, "R06"},
	{"carried_data", "filing_report_data_pair", aiSemantic, bundleE, onPairedObject, "R04"},
}, filingFieldCheckpointRegistrations()...)

// filingFieldCheckpointRegistrations 用途 复用 D1 表内子项的标识与分支定义。
// 参数 无。
// 返回值 以既有字段表为来源的备案表检查点声明。
func filingFieldCheckpointRegistrations() []checkpointRegistration {
	var out []checkpointRegistration
	for _, field := range identityFieldSpecs {
		out = append(out, checkpointRegistration{UnitInformationRuleID, field.key, codeOnly, bundleA, onForm, ""})
	}

	for _, field := range filingDetailLabels {
		rule, bundle, trigger := carriedDataRuleID, bundleE, onTableSix
		if field.table == 2 {
			rule, bundle, trigger = "business_description", bundleC, onForm
		}
		out = append(out, checkpointRegistration{rule, field.field, codeOnly, bundle, trigger, ""})
	}

	for _, tech := range filingBranchTechnology {
		out = append(out, checkpointRegistration{
			"assets", filingBranchPrefix + tech.key + "_adoption", codeOnly, bundleB, onTechnologySection, "",
		})
		for _, field := range filingBranchCommonFields[tech.key] {
			out = append(out, checkpointRegistration{
				"assets", filingBranchPrefix + field.key, codeOnly, bundleB,
				checkpointTrigger(tech.key + "_selected"), "",
			})
		}
	}
	for _, branch := range filingBranchRoleFields {
		// 既有分支的第一项是规范选项，同组其他写法由原校验器识别。
		for _, field := range branch.fields {
			out = append(out, checkpointRegistration{
				"assets", filingBranchPrefix + field.key, codeOnly, bundleB,
				checkpointTrigger(branch.control + ":" + branch.choices[0]), "",
			})
		}
	}
	return append(out, filingMaterialCheckpointRegistrations()...)
}

// filingMaterialCheckpointRegistrations 用途 分开登记表三和表五的状态与条件附件。
// 参数 无。
// 返回值 按物理栏位保持稳定标识的材料检查点。
func filingMaterialCheckpointRegistrations() []checkpointRegistration {
	out := []checkpointRegistration{
		{"protection_level", filingBranchPrefix + "grading_05_status", codeOnly, bundleD, onForm, ""},
		{"protection_level", filingBranchPrefix + "grading_05_attachment", codeOnly, bundleD, onReportAttached, ""},
		{"protection_level", filingBranchPrefix + "grading_06_status", codeOnly, bundleD, onExpertState, ""},
		{"protection_level", filingBranchPrefix + "grading_06_attachment", codeOnly, bundleD, onExpertReview, ""},
		{"responsible_entity", filingBranchPrefix + "grading_07_status", codeOnly, bundleA, onForm, ""},
		{"responsible_entity", filingBranchPrefix + "grading_08_name", codeOnly, bundleA, onSupervisor, ""},
		{"responsible_entity", filingBranchPrefix + "grading_09_status", codeOnly, bundleA, onSupervisor, ""},
		{"responsible_entity", filingBranchPrefix + "grading_09_attachment", codeOnly, bundleA, onSupervisorReview, ""},
	}
	for _, row := range filingBranchMaterialRows {
		key := filingBranchPrefix + row.key
		out = append(out,
			checkpointRegistration{row.rule, key + "_status", codeOnly, bundleB, onTableFive, ""},
			checkpointRegistration{row.rule, key + "_attachment", codeOnly, bundleB, checkpointTrigger(key + "_status_present_at_level_3"), ""},
		)
	}
	return out
}
