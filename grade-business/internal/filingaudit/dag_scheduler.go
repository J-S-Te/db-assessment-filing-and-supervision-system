package filingaudit

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// DAGStatusSkipped 表示节点因前置阻断条件未执行。
const DAGStatusSkipped = "SKIPPED_BY_PRECONDITION"

// DAGResult 是一个规则节点的执行结果。
// Defect 为 true 时，只有节点声明 Blocking 才会剪枝下游。
type DAGResult struct {
	Status  string `json:"status"`
	Defect  bool   `json:"defect,omitempty"`
	Message string `json:"message,omitempty"`
}

// DAGNode 是 DAG 调度器可执行的最小规则节点。
// Execute 与 Run 二选一，保留 Run 便于把旧规则处理器直接接入。
type DAGNode struct {
	ID        string
	DependsOn []string
	Blocking  bool
	AI        bool
	Local     bool
	Execute   func(context.Context) (DAGResult, error)
	Run       func(context.Context) (DAGResult, error)
}

// DAGSchedulerOptions 控制拓扑并发和数学预过滤开关。
type DAGSchedulerOptions struct {
	// MaxConcurrency 是同一时刻允许执行的节点数；小于等于 0 时使用 4。
	MaxConcurrency int
	// EnableMathPrefilter 为 false 时保留全量执行，不因 blocking 缺陷剪枝。
	EnableMathPrefilter bool
}

// DAGScheduleResult 是调度后的可持久化检查点快照。
type DAGScheduleResult struct {
	Completed map[string]DAGResult `json:"completed"`
	Skipped   map[string]string    `json:"skipped,omitempty"`
	Failures  map[string]string    `json:"failures,omitempty"`
	Order     []string             `json:"order,omitempty"`
	AICalls   int                  `json:"aiCalls"`
}

// DAGScheduler 按单案规则 DAG 拓扑执行节点。
// 调度器不直接持有模型客户端；AI 节点只有在实际执行时才会调用 Execute。
type DAGScheduler struct {
	nodes          map[string]DAGNode
	order          []string
	dependents     map[string][]string
	indegree       map[string]int
	maxConcurrency int
	mathPrefilter  bool
}

// NewDAGScheduler 创建默认开启数学预过滤的调度器。
// 参数 nodes 为节点定义，maxConcurrency 为并发上限。
// 返回值 已校验的调度器或 DAG 配置错误。
func NewDAGScheduler(nodes []DAGNode, maxConcurrency int) (*DAGScheduler, error) {
	return NewDAGSchedulerWithOptions(nodes, DAGSchedulerOptions{
		MaxConcurrency: maxConcurrency, EnableMathPrefilter: true,
	})
}

// NewDAGSchedulerWithOptions 创建带显式选项的调度器。
func NewDAGSchedulerWithOptions(nodes []DAGNode, options DAGSchedulerOptions) (*DAGScheduler, error) {
	limit := options.MaxConcurrency
	if limit <= 0 {
		limit = 4
	}
	scheduler := &DAGScheduler{
		nodes: make(map[string]DAGNode, len(nodes)), order: make([]string, 0, len(nodes)),
		dependents: make(map[string][]string), indegree: make(map[string]int),
		maxConcurrency: limit, mathPrefilter: options.EnableMathPrefilter,
	}
	for _, node := range nodes {
		if node.ID == "" || scheduler.nodes[node.ID].ID != "" {
			return nil, fmt.Errorf("DAG 节点 ID 为空或重复：%q", node.ID)
		}
		if node.Execute == nil && node.Run == nil {
			return nil, fmt.Errorf("DAG 节点 %q 缺少执行函数", node.ID)
		}
		scheduler.nodes[node.ID] = node
		scheduler.order = append(scheduler.order, node.ID)
	}
	for _, node := range nodes {
		seen := make(map[string]bool, len(node.DependsOn))
		for _, dependency := range node.DependsOn {
			if dependency == node.ID || seen[dependency] {
				return nil, fmt.Errorf("DAG 节点 %q 依赖自身或重复依赖 %q", node.ID, dependency)
			}
			seen[dependency] = true
			if _, ok := scheduler.nodes[dependency]; !ok {
				return nil, fmt.Errorf("DAG 节点 %q 依赖不存在的前置节点 %q", node.ID, dependency)
			}
			scheduler.dependents[dependency] = append(scheduler.dependents[dependency], node.ID)
			scheduler.indegree[node.ID]++
		}
	}
	if err := scheduler.detectCycle(); err != nil {
		return nil, err
	}
	return scheduler, nil
}

// SetMathPrefilter 用途 在运行前切换 enable_math_prefilter。
func (s *DAGScheduler) SetMathPrefilter(enabled bool) *DAGScheduler {
	if s != nil {
		s.mathPrefilter = enabled
	}
	return s
}

// NewRuleDAGScheduler 用途 用当前 DeepSeek 总控开关和单案并发创建规则 DAG。
// 参数 nodes 为规则节点。
// 返回值 已按 enable_math_prefilter 配置的调度器。
func (d *DeepSeek) NewRuleDAGScheduler(nodes []DAGNode) (*DAGScheduler, error) {
	limit := 4
	if d != nil && d.config.CaseModelConcurrency > 0 {
		limit = d.config.CaseModelConcurrency
	}
	return NewDAGSchedulerWithOptions(nodes, DAGSchedulerOptions{
		MaxConcurrency: limit, EnableMathPrefilter: d != nil && d.config.EnableMathPrefilter,
	})
}

// Run 按拓扑层级并行执行节点。
// 返回结果中的 Skipped 明确列出未执行节点及原因；AI 跳过节点不会调用 Execute。
func (s *DAGScheduler) Run(ctx context.Context) (DAGScheduleResult, error) {
	result := DAGScheduleResult{
		Completed: make(map[string]DAGResult), Skipped: make(map[string]string),
		Failures: make(map[string]string),
	}
	if s == nil {
		return result, fmt.Errorf("DAG 调度器为空")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	indegree := make(map[string]int, len(s.indegree))
	for id, degree := range s.indegree {
		indegree[id] = degree
	}
	settled := make(map[string]bool, len(s.nodes))
	ready := make([]string, 0, len(s.nodes))
	for _, id := range s.order {
		if indegree[id] == 0 {
			ready = append(ready, id)
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		sort.SliceStable(ready, func(i, j int) bool {
			left, right := s.nodes[ready[i]], s.nodes[ready[j]]
			if left.Local != right.Local {
				return left.Local
			}
			return left.ID < right.ID
		})
		batch := make([]DAGNode, 0, len(ready))
		next := ready[:0]
		for _, id := range ready {
			if settled[id] {
				continue
			}
			batch = append(batch, s.nodes[id])
		}
		ready = next
		if len(batch) == 0 {
			break
		}
		outcomes := s.runBatch(ctx, batch)
		for _, outcome := range outcomes {
			node := s.nodes[outcome.id]
			settled[node.ID] = true
			if outcome.err != nil {
				result.Failures[node.ID] = outcome.err.Error()
				if s.mathPrefilter {
					s.skipDownstream(node, fmt.Sprintf("前置规则[%s]执行失败", node.ID), settled, result)
				} else {
					addReadyDependents(node.ID, s.dependents, indegree, settled, &ready)
				}
				continue
			}
			result.Completed[node.ID] = outcome.value
			if node.AI {
				result.AICalls++
			}
			result.Order = append(result.Order, node.ID)
			if s.mathPrefilter && node.Blocking && outcome.value.isDefect() {
				s.skipDownstream(node, fmt.Sprintf("因前置规则[%s]不通过，已跳过本项深度语义比对", node.ID), settled, result)
				continue
			}
			addReadyDependents(node.ID, s.dependents, indegree, settled, &ready)
		}
	}
	return result, nil
}

type dagNodeOutcome struct {
	id    string
	value DAGResult
	err   error
}

func (s *DAGScheduler) runBatch(ctx context.Context, batch []DAGNode) []dagNodeOutcome {
	outcomes := make([]dagNodeOutcome, len(batch))
	sem := make(chan struct{}, s.maxConcurrency)
	var wait sync.WaitGroup
	for index, node := range batch {
		wait.Add(1)
		sem <- struct{}{}
		go func(index int, node DAGNode) {
			defer wait.Done()
			defer func() { <-sem }()
			execute := node.Execute
			if execute == nil {
				execute = node.Run
			}
			value, err := execute(ctx)
			outcomes[index] = dagNodeOutcome{id: node.ID, value: value, err: err}
		}(index, node)
	}
	wait.Wait()
	return outcomes
}

func (s *DAGScheduler) skipDownstream(node DAGNode, reason string, settled map[string]bool,
	result DAGScheduleResult,
) {
	for _, child := range s.dependents[node.ID] {
		if settled[child] {
			continue
		}
		settled[child] = true
		result.Skipped[child] = reason
		result.Completed[child] = DAGResult{Status: DAGStatusSkipped, Message: reason}
		s.skipDownstream(s.nodes[child], reason, settled, result)
	}
}

// isDefect 兼容旧调度器常用的 issue_found/confirmed 状态，不要求调用方同时填 Defect。
func (r DAGResult) isDefect() bool {
	return r.Defect || r.Status == "issue_found" || r.Status == "confirmed" || r.Status == "defect"
}

func addReadyDependents(id string, dependents map[string][]string, indegree map[string]int,
	settled map[string]bool, ready *[]string,
) {
	for _, child := range dependents[id] {
		if settled[child] {
			continue
		}
		indegree[child]--
		if indegree[child] == 0 {
			*ready = append(*ready, child)
		}
	}
}

func (s *DAGScheduler) detectCycle() error {
	state := make(map[string]uint8, len(s.nodes))
	var visit func(string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			return fmt.Errorf("DAG 存在循环依赖，入口节点 %q", id)
		case 2:
			return nil
		}
		state[id] = 1
		for _, child := range s.dependents[id] {
			if err := visit(child); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for _, id := range s.order {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}
