package precheck

import (
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestJobSchemaMatchesOpenAPI 验证预审响应字段与 OpenAPI 契约双向一致。
// 参数 t 为单元测试上下文。
// 返回值 无；代码新增或删减字段却未同步契约时失败。
func TestJobSchemaMatchesOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("读取 OpenAPI 契约失败：%v", err)
	}
	var document struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatalf("解析 OpenAPI 契约失败：%v", err)
	}
	schema, ok := document.Components.Schemas["Precheck"]
	if !ok {
		t.Fatal("OpenAPI 契约缺少 Precheck 模式")
	}
	documented := make(map[string]bool, len(schema.Properties))
	for name := range schema.Properties {
		documented[name] = true
	}
	emitted := make(map[string]bool)
	typ := reflect.TypeOf(Job{})
	for index := 0; index < typ.NumField(); index++ {
		name := strings.Split(typ.Field(index).Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		emitted[name] = true
		if !documented[name] {
			t.Errorf("字段 %s 未写入 OpenAPI 契约", name)
		}
	}
	var stale []string
	for name := range documented {
		if !emitted[name] {
			stale = append(stale, name)
		}
	}
	sort.Strings(stale)
	if len(stale) != 0 {
		t.Errorf("契约中的字段未在响应中输出：%v", stale)
	}
}
