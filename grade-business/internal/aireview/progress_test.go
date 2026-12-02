package aireview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadParserBatchKeepsLatestCompleteRecord(t *testing.T) {
	tests := []struct {
		name string
		log  string
		want *parserBatchProgress
	}{
		{name: "当前一组", log: "补全批次进度 66/66\n内部诊断\n补全批次进度 2/4\n", want: &parserBatchProgress{Done: 2, Total: 4}},
		{name: "未写完及异常记录", log: "补全批次进度 3/8\n补全批次进度 9/8\n补全批次进度 4/8", want: &parserBatchProgress{Done: 3, Total: 8}},
		{name: "有界窗口", log: strings.Repeat("x", 16<<10) + "\n补全批次进度 4/9\n", want: &parserBatchProgress{Done: 4, Total: 9}},
		{name: "日志没有回执", log: "未知批次进度 12/12\n补全批次进度 0/0\n补全批次进度 -1/5\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "parser.log")
			if err := os.WriteFile(path, []byte(tt.log), 0600); err != nil {
				t.Fatal(err)
			}
			got := readParserBatch(path)
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Fatalf("进度 = %+v，期望 %+v", got, tt.want)
			}
		})
	}
	if got := readParserBatch(filepath.Join(t.TempDir(), "parser.log")); got != nil {
		t.Fatalf("尚未创建日志时不应返回进度: %+v", got)
	}
}
