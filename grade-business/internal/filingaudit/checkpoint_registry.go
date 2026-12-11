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
	onSupportPlatform   checkpointTrigger = "actual_infrastructure_or_independent_system_support"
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
