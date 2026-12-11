package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadSettingsAllowsUnavailableReportReviewer 用途 验证第三方运行器配置缺失时平台仍可启动。
// 参数 t 为隔离的环境变量和不存在的配置文件。
// 返回值 无，平台配置解析失败或启用了不可用的运行器时测试失败。
func TestLoadSettingsAllowsUnavailableReportReviewer(t *testing.T) {
	t.Setenv("GRADE_BUSINESS_DSN", "postgres://fixture@127.0.0.1/fixture")
	t.Setenv("GRADE_BUSINESS_AI_REVIEW_CONFIG", filepath.Join(t.TempDir(), "missing.json"))
	cfg, err := loadSettings()
	if err != nil || cfg.reportAI != nil {
		t.Fatalf("外部运行器不可用时应保留平台配置：%v，运行器为 %v", err, cfg.reportAI)
	}
}

// TestPlatformReportReviewAllowsUnavailableStorage 用途 验证独立工件目录无效时仍提供平台查询服务。
// 参数 t 为以普通文件模拟无效工件目录的隔离测试。
// 返回值 无，初始化平台查询服务失败时测试失败。
func TestPlatformReportReviewAllowsUnavailableStorage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "unavailable")
	if err := os.WriteFile(root, nil, 0600); err != nil {
		t.Fatal(err)
	}
	review, err := newPlatformReportReview(nil, nil, nil, root)
	if err != nil || review == nil {
		t.Fatalf("工件目录不可用时应保留审核查询服务：%v", err)
	}
}
