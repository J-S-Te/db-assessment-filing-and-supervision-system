// Command filing_audit_plan 导出离线 A/B 评估所需的正式规则目录及实际应核子项身份。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"grade-business/internal/filingaudit"
)

type ruleCatalogue struct {
	RuleIDs []string `json:"ruleIds"`
}

type sourcePlan struct {
	RuleVersion string       `json:"ruleVersion"`
	Cases       []sourceCase `json:"cases"`
}

type sourceCase struct {
	ID                   string                 `json:"id"`
	MaterialRevision     *int                   `json:"materialRevision"`
	Documents            []sourceDocument       `json:"documents"`
	Unit                 filingaudit.Unit       `json:"unit"`
	TopologyObservations []filingaudit.Evidence `json:"topologyObservations"`
}

type sourceDocument struct {
	filingaudit.Document
	LocalTopologyText []filingaudit.TopologyText `json:"localTopologyText"`
}

type exportedPlan struct {
	Source      string         `json:"source"`
	RuleVersion string         `json:"ruleVersion"`
	Cases       []exportedCase `json:"cases"`
}

type exportedCase struct {
	ID               string       `json:"id"`
	MaterialRevision int          `json:"materialRevision"`
	Subchecks        []subcheckID `json:"subchecks"`
}

type subcheckID struct {
	RuleID   string `json:"ruleId"`
	Key      string `json:"key"`
	ScopeKey string `json:"scopeKey,omitempty"`
}

// catalogue 用途 读取备案审核正式规则目录的唯一标识。
// 参数 无。
// 返回值 可供独立评估与 Go 一致性核验的目录投影。
func catalogue() ruleCatalogue {
	rules := filingaudit.Rules()
	result := ruleCatalogue{RuleIDs: make([]string, 0, len(rules))}
	for _, rule := range rules {
		result.RuleIDs = append(result.RuleIDs, rule.ID)
	}
	return result
}

// createPlan 用途 从冻结的解析输出生成逐案独立义务，不发送模型请求。
// 参数 raw 为同一解析器版本产生的离线材料、单位和可核查的独立拓扑来源。
// 返回值 仅含审核子项身份的计划，非法或重复采集返回错误。
func createPlan(raw sourcePlan) (exportedPlan, error) {
	if strings.TrimSpace(raw.RuleVersion) == "" || len(raw.Cases) == 0 {
		return exportedPlan{}, errors.New("必须提供规则版本和案卷材料")
	}
	seen := make(map[string]bool, len(raw.Cases))
	plan := exportedPlan{Source: "go_audit_planner", RuleVersion: raw.RuleVersion}
	for _, row := range raw.Cases {
		revisionOK := row.MaterialRevision != nil && *row.MaterialRevision >= 0
		if strings.TrimSpace(row.ID) == "" || seen[row.ID] || !revisionOK {
			return exportedPlan{}, fmt.Errorf("案卷身份、材料版本无效或重复：%q", row.ID)
		}
		seen[row.ID] = true
		plan.Cases = append(plan.Cases, createCasePlan(row))
	}
	return plan, nil
}

// createCasePlan 用途 调用正式规划器并投影为范围身份，保留正交核验义务。
// 参数 row 为一份冻结的解析材料和独立来源。
// 返回值 不包含正文、图像和意见原文的义务列表。
func createCasePlan(row sourceCase) exportedCase {
	docs := make([]filingaudit.Document, 0, len(row.Documents))
	for _, source := range row.Documents {
		doc := source.Document
		doc.LocalTopologyText = source.LocalTopologyText
		docs = append(docs, doc)
	}
	checks := filingaudit.PlanAuditSubchecks(docs, row.Unit)
	checks = append(checks, filingaudit.PlanInterconnectionSubchecks(docs, row.TopologyObservations)...)
	output := exportedCase{ID: row.ID, MaterialRevision: *row.MaterialRevision,
		Subchecks: make([]subcheckID, 0, len(checks))}
	for _, check := range checks {
		output.Subchecks = append(output.Subchecks, subcheckID{
			RuleID: check.RuleID, Key: check.Key, ScopeKey: check.ScopeKey,
		})
	}
	return output
}

// readPlan 用途 解码冻结材料并拒绝不符合约定的多份输入。
// 参数 input 为解析结果的 JSON 字节流。
// 返回值 经过定义的原件义务计划或不含原文的输入错误。
func readPlan(input io.Reader) (exportedPlan, error) {
	var raw sourcePlan
	decoder := json.NewDecoder(input)
	if err := decoder.Decode(&raw); err != nil {
		return exportedPlan{}, fmt.Errorf("无法读取规划输入：%w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return exportedPlan{}, errors.New("规划输入只能包含一个 JSON 对象")
	}
	return createPlan(raw)
}

// main 用途 将当前 Go 规则目录或逐案义务计划输出到标准输出。
// 参数 无。使用 -catalog 选择规则目录，默认从标准输入读取计划材料。
// 返回值 无。输入或输出错误时以非零状态结束。
func main() {
	exportCatalogue := flag.Bool("catalog", false, "只输出正式审核规则编号")
	flag.Parse()
	var output any
	var err error
	if *exportCatalogue {
		output = catalogue()
	} else {
		output, err = readPlan(os.Stdin)
	}
	if err == nil {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(output)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
