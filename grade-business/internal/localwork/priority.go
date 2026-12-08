package localwork

import (
	"context"
	"os/exec"
)

type priorityKey struct{}

// LowPriority 用途 将后台预热任务的外部工具标记为低 CPU 调度优先级。
// 参数 ctx 为后台预热生命周期上下文。
// 返回值 保留取消和截止时间并携带优先级的上下文。
func LowPriority(ctx context.Context) context.Context {
	return context.WithValue(ctx, priorityKey{}, true)
}

// CommandContext 用途 让后台预热派生的外部进程降低调度优先级，交互式任务沿用系统默认优先级。
// 参数 ctx 控制执行和优先级，executable、args 为已定位的程序及独立参数。
// 返回值 尚未运行的命令；未安装 nice 时由后台池并发限制继续保障资源。
func CommandContext(ctx context.Context, executable string, args ...string) *exec.Cmd {
	if ctx.Value(priorityKey{}) == true {
		if nice, err := exec.LookPath("nice"); err == nil {
			return exec.CommandContext(ctx, nice, append([]string{"-n", "10", executable}, args...)...)
		}
	}
	return exec.CommandContext(ctx, executable, args...)
}
