package filingaudit

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed audit_matrix.yaml
var embeddedAuditMatrix []byte

var reportMatrixCode = regexp.MustCompile(`(?m)^\s*(R(?:0[1-9]|1[0-4])(?:-[0-9]{2})?)\s+`)
var matrixMaterialCondition = regexp.MustCompile(`^filing_form_branch_materials_0[1-6]_status_present_at_level_3$`)

type matrixRule struct {
	ID        string   `yaml:"id"`
	Group     string   `yaml:"group"`
	Terminal  string   `yaml:"terminal"`
	DependsOn []string `yaml:"depends_on,omitempty"`
	Blocking  bool     `yaml:"blocking,omitempty"`
}

type matrixCheckpoint struct {
	Rule        string            `yaml:"rule"`
	ID          string            `yaml:"id"`
	Mode        checkpointMode    `yaml:"mode"`
	Bundle      checkpointBundle  `yaml:"bundle"`
	When        checkpointTrigger `yaml:"when"`
	Report      string            `yaml:"report"`
	Evidence    string            `yaml:"evidence"`
	Instruction string            `yaml:"instruction"`
}

type auditMatrix struct {
	Version     int                           `yaml:"version"`
	Rules       []matrixRule                  `yaml:"rules"`
	Bundles     map[checkpointBundle][]string `yaml:"bundles"`
	Checkpoints []matrixCheckpoint            `yaml:"checkpoints"`
}

var ruleRegistry, checkpointRegistry, checkpointBundleReportSections, checkpointEvidenceKinds, checkpointInstructions = loadAuditMatrix()

// AuditMatrixDigest 用途 标识本次编译使用的正式审核矩阵。
// 参数 无。
// 返回值 嵌入矩阵文件的 SHA-256 摘要。
func AuditMatrixDigest() string { return usageDigest(embeddedAuditMatrix) }

// loadAuditMatrix 用途 将随程序发布的契约载入审核计划，部署错误在启动时暴露。
// 参数 无。
// 返回值 正式规则、子项、章节包和使用类型化证据的子项索引。
func loadAuditMatrix() ([]ruleRegistration, []checkpointRegistration, map[checkpointBundle][]string, map[string]string, map[string]string) {
	matrix, err := parseAuditMatrix(embeddedAuditMatrix)
	if err != nil {
		panic(err)
	}
	rules := make([]ruleRegistration, 0, len(matrix.Rules))
	for _, rule := range matrix.Rules {
		rules = append(rules, ruleRegistration{ID: rule.ID, Group: rule.Group,
			Materials: []string{form, report}, Local: localRuleHandlers[rule.ID], Terminal: rule.Terminal})
	}
	checkpoints := make([]checkpointRegistration, 0, len(matrix.Checkpoints))
	kinds, instructions := make(map[string]string), make(map[string]string)
	for _, row := range matrix.Checkpoints {
		checkpoints = append(checkpoints, checkpointRegistration{row.Rule, row.ID, row.Mode, row.Bundle, row.When, row.Report})
		if row.Evidence != "" {
			kinds[row.ID] = row.Evidence
		}
		if instruction := strings.TrimSpace(row.Instruction); instruction != "" {
			instructions[row.ID] = instruction
		}
	}
	return rules, checkpoints, matrix.Bundles, kinds, instructions
}

// parseAuditMatrix 用途 读取并校验完整的正式规则配置。
// 参数 raw 为含版本、规则、章节包与检查点的 YAML。
// 返回值 已校验的配置或指出具体契约错误的诊断。
func parseAuditMatrix(raw []byte) (auditMatrix, error) {
	var matrix auditMatrix
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&matrix); err != nil {
		return matrix, fmt.Errorf("解析审核规则矩阵: %w", err)
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF || matrix.Version != 1 {
		return matrix, fmt.Errorf("审核规则矩阵需要一个 version: 1 的文档")
	}
	if err := validateMatrixRules(matrix); err != nil {
		return matrix, err
	}
	if err := validateRuleDAG(matrix.Rules); err != nil {
		return matrix, err
	}
	return matrix, validateMatrixCheckpoints(matrix)
}

// ruleDAGSpecification 是调度器使用的规则依赖声明。
type ruleDAGSpecification struct {
	ID        string
	DependsOn []string
	Blocking  bool
}

// ruleDAGSpecifications 用途 读取随程序发布的顶层规则依赖图。
func ruleDAGSpecifications() ([]ruleDAGSpecification, error) {
	matrix, err := parseAuditMatrix(embeddedAuditMatrix)
	if err != nil {
		return nil, err
	}
	specs := make([]ruleDAGSpecification, 0, len(matrix.Rules))
	for _, rule := range matrix.Rules {
		specs = append(specs, ruleDAGSpecification{ID: rule.ID, DependsOn: rule.DependsOn, Blocking: rule.Blocking})
	}
	return specs, nil
}

// validateRuleDAG 用途 校验顶层规则依赖存在、无自依赖，并在服务启动时拒绝环。
// 参数 rules 为 YAML 中声明的规则及前置依赖。
// 返回值 依赖缺失、重复或存在环时的配置错误。
func validateRuleDAG(rules []matrixRule) error {
	byID := make(map[string]matrixRule, len(rules))
	for _, rule := range rules {
		byID[rule.ID] = rule
	}
	for _, rule := range rules {
		seen := make(map[string]bool, len(rule.DependsOn))
		for _, dependency := range rule.DependsOn {
			if dependency == rule.ID || seen[dependency] {
				return fmt.Errorf("审核规则 %q 依赖自身或重复依赖 %q", rule.ID, dependency)
			}
			if _, ok := byID[dependency]; !ok {
				return fmt.Errorf("审核规则 %q 依赖不存在的前置规则 %q", rule.ID, dependency)
			}
			seen[dependency] = true
		}
	}
	state := make(map[string]uint8, len(rules))
	var visit func(string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			return fmt.Errorf("审核规则依赖存在环，环入口 %q", id)
		case 2:
			return nil
		}
		state[id] = 1
		for _, dependency := range byID[id].DependsOn {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for _, rule := range rules {
		if err := visit(rule.ID); err != nil {
			return err
		}
	}
	return nil
}

// validateMatrixRules 用途 对照原有正式目录和已接线的 Go 处理器核对顶层规则。
// 参数 matrix 为解码后的审核契约。
// 返回值 不匹配的规则或分组错误。
func validateMatrixRules(matrix auditMatrix) error {
	seen := make(map[string]bool)
	for _, rule := range matrix.Rules {
		if seen[rule.ID] || !HasRule(rule.ID) || localRuleHandlers[rule.ID] == nil {
			return fmt.Errorf("审核规则矩阵存在重复或未注册规则 %q", rule.ID)
		}
		if !slices.ContainsFunc(auditRuleGroups, func(group ruleGroup) bool { return group.id == rule.Group }) ||
			(rule.Terminal != "semantic" && rule.Terminal != "local_date") {
			return fmt.Errorf("审核规则矩阵的规则 %q 缺少已注册分组或终审方式", rule.ID)
		}
		seen[rule.ID] = true
	}
	for _, rule := range catalog {
		if !seen[rule.ID] {
			return fmt.Errorf("审核规则矩阵遗漏正式规则 %q", rule.ID)
		}
	}
	return nil
}

// validateMatrixCheckpoints 用途 核对原子责任、执行方式、模板章节和完整覆盖。
// 参数 matrix 为待校验的章节包及子项。
// 返回值 未知、重复或遗漏的契约项错误。
func validateMatrixCheckpoints(matrix auditMatrix) error {
	chapters := make(map[string]bool)
	for _, match := range reportMatrixCode.FindAllStringSubmatch(classificationReportReviewPrompt, -1) {
		chapters[match[1]] = false
	}
	if err := validateMatrixBundles(matrix.Bundles, chapters); err != nil {
		return err
	}
	ids, rules := make(map[string]bool), make(map[string]bool)
	for _, check := range matrix.Checkpoints {
		if check.ID == "" || ids[check.ID] || !HasRule(check.Rule) ||
			!validMatrixTrigger(check.When, check.Mode) || !validMatrixKind(check) {
			return fmt.Errorf("审核规则矩阵的子项 %q 定义无效，适用条件 %q", check.ID, check.When)
		}
		sections := matrix.Bundles[check.Bundle]
		if len(sections) == 0 || !matrixCoversReportCode(check.Report, sections, chapters) {
			return fmt.Errorf("审核规则矩阵的子项 %q 章节 %q 不属于 %q 包", check.ID, check.Report, check.Bundle)
		}
		ids[check.ID], rules[check.Rule] = true, true
	}
	for _, rule := range catalog {
		if !rules[rule.ID] {
			return fmt.Errorf("审核规则矩阵遗漏规则 %q 的检查点", rule.ID)
		}
	}
	for code, covered := range chapters {
		if !covered {
			return fmt.Errorf("审核规则矩阵遗漏报告模板 %q", code)
		}
	}
	return nil
}

// validateMatrixBundles 用途 拦截不能由现有调度器执行的章节包和无效模板号。
// 参数 bundles、chapters 为配置章节包与报告模板目录。
// 返回值 未知章节包、模板号或重复章节错误。
func validateMatrixBundles(bundles map[checkpointBundle][]string, chapters map[string]bool) error {
	if len(bundles) != 5 {
		return fmt.Errorf("审核规则矩阵需要 A 至 E 五个章节包")
	}
	for _, bundle := range []checkpointBundle{bundleA, bundleB, bundleC, bundleD, bundleE} {
		sections := bundles[bundle]
		if len(sections) == 0 {
			return fmt.Errorf("审核规则矩阵遗漏章节包 %q", bundle)
		}
		for i, section := range sections {
			if _, ok := chapters[section]; !ok || strings.Contains(section, "-") || slices.Contains(sections[:i], section) {
				return fmt.Errorf("审核规则矩阵的 %q 包包含无效章节 %q", bundle, section)
			}
		}
	}
	return nil
}

// matrixCoversReportCode 用途 校验并登记子项覆盖的模板码与父章节。
// 参数 code、sections、chapters 为子项模板码、包依赖及模板覆盖账本。
// 返回值 仅表单子项或模板码归属匹配时为真。
func matrixCoversReportCode(code string, sections []string, chapters map[string]bool) bool {
	if code == "" {
		return true
	}
	parent, _, _ := strings.Cut(code, "-")
	if _, ok := chapters[code]; !ok || !slices.Contains(sections, parent) {
		return false
	}
	chapters[code], chapters[parent] = true, true
	return true
}

// validMatrixKind 用途 限制配置声明的执行模式与支持的证据结构。
// 参数 check 为当前子项。
// 返回值 执行器可以消费声明的证据时为真。
func validMatrixKind(check matrixCheckpoint) bool {
	if check.Instruction != "" && (len([]rune(check.Instruction)) > 640 || check.Mode == codeOnly) {
		return false
	}
	switch check.Evidence {
	case "":
		return check.Mode == codeOnly || check.Mode == aiExtract || check.Mode == aiSemantic
	case "causal":
		return check.Mode == aiSemantic
	case "level", "date", "count":
		return check.Mode == aiExtract
	default:
		return false
	}
}

// validMatrixTrigger 用途 限制地方子项复用已有适用条件，避免拼写错误静默通过。
// 参数 trigger、mode 为子项适用条件与执行方式。
// 返回值 可由现有材料分支或模型计划识别时为真。
func validMatrixTrigger(trigger checkpointTrigger, mode checkpointMode) bool {
	switch trigger {
	case onForm, onReport, onPairedObject, onMainMaterial, onOneFilingObject, onReportNumber,
		onBoundUnit, onIndustryOther, onSubsystem, onInternet, onCrossProvince, onCrossCity,
		onReportAttached, onExpertState, onExpertReview, onSupervisor, onSupervisorReview,
		onNewTechnology, onTechnologySection, onTableFive, onTableSix, onPersonalInfo,
		onOtherData, onSubsystemRows, onSupportPlatform, onDataFlow, onSignRequired,
		onCloudCustomer, onBigDataUser:
		return true
	default:
		if mode != codeOnly {
			return false
		}
		if matrixMaterialCondition.MatchString(string(trigger)) {
			return true
		}
		for _, tech := range filingBranchTechnology {
			if string(trigger) == tech.key+"_selected" {
				return true
			}
		}
		control, choice, found := strings.Cut(string(trigger), ":")
		return found && slices.ContainsFunc(filingBranchRoleFields, func(branch struct {
			control string
			choices []string
			fields  []filingBranchField
		}) bool {
			return control == branch.control && slices.Contains(branch.choices, choice)
		})
	}
}
