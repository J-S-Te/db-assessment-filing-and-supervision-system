package localwork

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestCommandContextUsesNiceOnlyForBackground 用途 验证低优先级标记只作用于后台子进程。
// 参数 t 为隔离程序搜索路径及命令参数测试上下文。
// 返回值 无，后台命令未设置优先级或交互命令被降级时失败。
func TestCommandContextUsesNiceOnlyForBackground(t *testing.T) {
	directory := t.TempDir()
	priorityTool := filepath.Join(directory, "nice")
	if err := os.WriteFile(priorityTool, nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	program := filepath.Join(directory, "fixture-ocr")
	foreground := CommandContext(t.Context(), program, "stdin")
	if foreground.Path != program || !slices.Equal(foreground.Args, []string{program, "stdin"}) {
		t.Fatalf("交互式命令优先级应独立：%v", foreground.Args)
	}
	background := CommandContext(LowPriority(t.Context()), program, "stdin")
	if background.Path != priorityTool || !slices.Equal(background.Args, []string{priorityTool, "-n", "10", program, "stdin"}) {
		t.Fatalf("后台进程未使用低调度优先级：%v", background.Args)
	}
}
