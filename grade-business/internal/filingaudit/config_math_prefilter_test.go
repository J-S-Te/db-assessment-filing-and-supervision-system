package filingaudit

import (
	"strings"
	"testing"
)

// TestMathPrefilterConfigDefaultAndOverride 用途 验证 enable_math_prefilter 默认开启且可显式关闭。
// 参数 t 为配置解析测试上下文。
// 返回值 无。
func TestMathPrefilterConfigDefaultAndOverride(t *testing.T) {
	defaults, err := readDeepSeekConfig(strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !defaults.EnableMathPrefilter {
		t.Fatal("enable_math_prefilter 应默认开启")
	}
	if !defaults.IncludeImages {
		t.Fatal("include_images 应默认开启，显式 false 才关闭")
	}
	off, err := readDeepSeekConfig(strings.NewReader(`{"enable_math_prefilter":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if off.EnableMathPrefilter {
		t.Fatal("enable_math_prefilter=false 应保留显式关闭")
	}
}

// TestVisionConfigFields 用途 验证视觉模型和 include_images 能从配置文件读取。
// 参数 t 为配置解析测试上下文。
// 返回值 无。
func TestVisionConfigFields(t *testing.T) {
	config, err := readDeepSeekConfig(strings.NewReader(`{"vision_model":"fixture-vl","include_images":true}`))
	if err != nil || config.VisionModel != "fixture-vl" || !config.IncludeImages {
		t.Fatalf("视觉配置未生效：%+v，%v", config, err)
	}
}
