package filingaudit

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func dagNode(id string, local bool, execute func(context.Context) (DAGResult, error), depends ...string) DAGNode {
	return DAGNode{ID: id, Local: local, DependsOn: depends, Execute: execute}
}

func TestDAGSchedulerTopologicalParallelExecution(t *testing.T) {
	var active, peak atomic.Int32
	run := func(ctx context.Context) (DAGResult, error) {
		current := active.Add(1)
		for {
			prior := peak.Load()
			if current <= prior || peak.CompareAndSwap(prior, current) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		active.Add(-1)
		return DAGResult{Status: "checked"}, nil
	}
	nodes := []DAGNode{
		dagNode("local-a", true, run),
		dagNode("local-b", true, run),
		dagNode("ai-a", false, run, "local-a"),
		dagNode("ai-b", false, run, "local-b"),
		dagNode("summary", true, run, "ai-a", "ai-b"),
	}
	nodes[2].AI, nodes[3].AI = true, true
	scheduler, err := NewDAGScheduler(nodes, 2)
	if err != nil {
		t.Fatal(err)
	}
	result, err := scheduler.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Completed) != 5 || len(result.Skipped) != 0 || len(result.Failures) != 0 {
		t.Fatalf("完整 DAG 应全部执行：%+v", result)
	}
	if result.AICalls != 2 || peak.Load() < 2 {
		t.Fatalf("拓扑层应至少两路并行：peak=%d aiCalls=%d", peak.Load(), result.AICalls)
	}
}

func TestDAGSchedulerBlockingPrunesAIWithoutModelCall(t *testing.T) {
	var aiCalls, skippedCalls atomic.Int32
	blocking := dagNode("object-check", true, func(context.Context) (DAGResult, error) {
		return DAGResult{Status: "issue_found", Defect: true, Message: "定级对象名称跨表不一致"}, nil
	})
	ai := dagNode("semantic-bundle", false, func(context.Context) (DAGResult, error) {
		aiCalls.Add(1)
		return DAGResult{Status: "checked"}, nil
	}, "object-check")
	ai.AI = true
	downstream := dagNode("vision-check", false, func(context.Context) (DAGResult, error) {
		skippedCalls.Add(1)
		return DAGResult{Status: "checked"}, nil
	}, "semantic-bundle")
	downstream.AI = true
	independent := dagNode("independent-local", true, func(context.Context) (DAGResult, error) {
		return DAGResult{Status: "checked"}, nil
	})
	blocking.Blocking = true
	nodes := []DAGNode{blocking, ai, downstream, independent}
	scheduler, err := NewDAGScheduler(nodes, 4)
	if err != nil {
		t.Fatal(err)
	}
	result, err := scheduler.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if aiCalls.Load() != 0 || skippedCalls.Load() != 0 || result.AICalls != 0 {
		t.Fatalf("被剪枝的 AI 节点不得调用模型：ai=%d downstream=%d trace=%d", aiCalls.Load(), skippedCalls.Load(), result.AICalls)
	}
	if result.Skipped["semantic-bundle"] == "" || result.Skipped["vision-check"] == "" {
		t.Fatalf("下游节点必须记录跳过原因：%+v", result.Skipped)
	}
	if result.Completed["semantic-bundle"].Status != DAGStatusSkipped ||
		!strings.Contains(result.Completed["vision-check"].Message, "已跳过") {
		t.Fatalf("跳过状态应进入检查点快照：%+v", result.Completed)
	}
	if result.Completed["independent-local"].Status != "checked" {
		t.Fatalf("无依赖节点不应当被误剪枝：%+v", result.Completed)
	}
}

func TestDAGSchedulerMathPrefilterDisabledRunsAll(t *testing.T) {
	var calls atomic.Int32
	blocking := dagNode("object-check", true, func(context.Context) (DAGResult, error) {
		return DAGResult{Status: "issue_found", Defect: true}, nil
	})
	blocking.Blocking = true
	ai := dagNode("semantic-bundle", false, func(context.Context) (DAGResult, error) {
		calls.Add(1)
		return DAGResult{Status: "checked"}, nil
	}, "object-check")
	ai.AI = true
	scheduler, err := NewDAGScheduler([]DAGNode{blocking, ai}, 2)
	if err != nil {
		t.Fatal(err)
	}
	scheduler.SetMathPrefilter(false)
	result, err := scheduler.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || result.AICalls != 1 || len(result.Skipped) != 0 {
		t.Fatalf("关闭数学预过滤后应平滑回退全量执行：calls=%d result=%+v", calls.Load(), result)
	}
}

func TestDAGSchedulerRejectsCycleAndMissingDependency(t *testing.T) {
	node := func(id string, depends ...string) DAGNode {
		return DAGNode{ID: id, DependsOn: depends, Execute: func(context.Context) (DAGResult, error) {
			return DAGResult{Status: "checked"}, nil
		}}
	}
	if _, err := NewDAGScheduler([]DAGNode{node("A", "B"), node("B", "A")}, 2); err == nil ||
		!strings.Contains(err.Error(), "循环") {
		t.Fatalf("环依赖必须在启动时拒绝：%v", err)
	}
	if _, err := NewDAGScheduler([]DAGNode{node("A", "missing")}, 2); err == nil ||
		!strings.Contains(err.Error(), "不存在") {
		t.Fatalf("缺失前置节点必须在启动时拒绝：%v", err)
	}
	cycle := []matrixRule{
		{ID: "A", DependsOn: []string{"B"}},
		{ID: "B", DependsOn: []string{"A"}},
	}
	if err := validateRuleDAG(cycle); err == nil || !strings.Contains(err.Error(), "环") {
		t.Fatalf("audit_matrix 规则环必须被启动校验拦截：%v", err)
	}
}
