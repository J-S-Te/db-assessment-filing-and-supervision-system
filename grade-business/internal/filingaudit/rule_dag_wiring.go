package filingaudit

import (
	"context"
	"slices"
	"strings"
)

// ruleDAGBlocked 用途 按 audit_matrix 的规则依赖和 blocking 标记计算本对象下游阻断规则。
// 参数 docs、plan、extra 为对象材料、本地子项和数学前置子项。
// 返回值 规则 ID 到跳过原因的映射；配置不可用或未启用时为空。
func ruleDAGBlocked(docs []Document, plan, extra []AuditSubcheck) map[string]string {
	specs, err := ruleDAGSpecifications()
	if err != nil || len(specs) == 0 {
		return nil
	}
	checks := append(append([]AuditSubcheck(nil), plan...), extra...)
	nodes := make([]DAGNode, 0, len(specs))
	for _, spec := range specs {
		ruleID := spec.ID
		blocking := spec.Blocking
		nodes = append(nodes, DAGNode{ID: ruleID, DependsOn: spec.DependsOn, Blocking: blocking, Local: true,
			Execute: func(context.Context) (DAGResult, error) {
				return DAGResult{Status: "checked", Defect: ruleHasDefect(ruleID, checks, docs),
					Message: ruleID}, nil
			}})
	}
	scheduler, err := NewDAGSchedulerWithOptions(nodes, DAGSchedulerOptions{MaxConcurrency: 1, EnableMathPrefilter: true})
	if err != nil {
		return nil
	}
	run, err := scheduler.Run(context.Background())
	if err != nil {
		return nil
	}
	if len(run.Skipped) == 0 {
		return nil
	}
	return run.Skipped
}

// AttachSkippedRuleExecutions 用途 把 DAG 前置剪枝记录到覆盖账本，便于终审解释为何未请求模型。
func AttachSkippedRuleExecutions(coverage *Coverage, blocked map[string]string) {
	if coverage == nil || len(blocked) == 0 {
		return
	}
	for ruleID, reason := range blocked {
		if slices.ContainsFunc(coverage.RuleExecutions, func(item RuleExecution) bool { return item.RuleID == ruleID }) {
			continue
		}
		coverage.RuleExecutions = append(coverage.RuleExecutions, RuleExecution{RuleID: ruleID,
			Title: "前置规则未通过，已跳过：" + reason, Status: string(DAGStatusSkipped)})
	}
}

func ruleHasDefect(ruleID string, checks []AuditSubcheck, docs []Document) bool {
	for _, check := range checks {
		if check.RuleID != ruleID || check.Status != "issue_found" || check.partial {
			continue
		}
		// object_number 只在材料缺失/无法解析时阻断；编号或名称写错本身不应阻断后续语义审核。
		if ruleID == "object_number" && !objectNumberMaterialBlocked(check.Message) {
			continue
		}
		if len(check.Evidence) == 0 && check.target.AttachmentID == "" {
			continue // 无原件归属的本地回执不能阻断其他对象或造成误剪。
		}
		if len(check.Evidence) == 0 || evidenceBelongsToDocuments(check.Evidence, docs) {
			return true
		}
	}
	return false
}

func objectNumberMaterialBlocked(message string) bool {
	for _, cue := range []string{"缺少", "缺失", "无法解析", "未提供", "未能读取", "未上传", "未提交"} {
		if strings.Contains(message, cue) {
			return true
		}
	}
	return false
}

func evidenceBelongsToDocuments(refs []Evidence, docs []Document) bool {
	for _, ref := range refs {
		for _, doc := range docs {
			if ref.AttachmentID != "" && ref.AttachmentID == doc.AttachmentID {
				return true
			}
			if ref.FileName != "" && ref.FileName == doc.FileName {
				return true
			}
		}
	}
	return false
}
