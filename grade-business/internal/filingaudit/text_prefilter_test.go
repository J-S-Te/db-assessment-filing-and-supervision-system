package filingaudit

import (
	"strings"
	"testing"
)

func TestTextPrefilterIdenticalAndStopwordOnlyIsLocal(t *testing.T) {
	left := SplitTextSentences("form", "本系统严格按照网络安全等级保护基本要求，提供医保线上结算服务。")
	right := SplitTextSentences("report", "提供医保线上结算服务。")
	result := PrefilterSentences(left, right, DefaultPrefilterThreshold)
	if !result.LocalPass || len(result.Gray) != 0 || len(result.Matched) != 1 {
		t.Fatalf("完全一致或仅含套话差异应本地拦截：%+v", result)
	}
	if result.SavedTokensEst <= 0 {
		t.Fatalf("本地拦截应估算节省 token：%+v", result)
	}
	if result.NeedsModel() {
		t.Fatalf("本地拦截不应触发模型：%+v", result)
	}
}

func TestTextPrefilterShortFormMatchesLongReportExpansion(t *testing.T) {
	left := SplitTextSentences("form", "提供医保线上结算服务。")
	right := SplitTextSentences("report", "本系统为参保人员提供医保线上结算服务，支持住院、门诊和药店购药等场景。")
	result := PrefilterSentences(left, right, DefaultPrefilterThreshold)
	if len(result.Gray) != 1 {
		t.Fatalf("短句与长段扩写应形成一条灰区句对：%+v", result)
	}
	pair := result.Gray[0]
	if pair.Left.Text == "" || pair.Right.Text == "" ||
		!strings.Contains(pair.Right.Text, "医保线上结算") {
		t.Fatalf("Overlap 应把长报告句匹配到短备案句，而不是判为缺失：%+v", pair)
	}
	if pair.Similarity < 0.7 {
		t.Fatalf("长短句相似度不应过低：%v", pair.Similarity)
	}
	if !result.NeedsModel() {
		t.Fatal("灰区句对应触发语义模型")
	}
}

func TestTextPrefilterNewBusinessGoesToGray(t *testing.T) {
	left := SplitTextSentences("form", "提供医保线上结算服务。")
	right := SplitTextSentences("report", "提供医保线上结算服务。\n新增对外互联网招聘门户，面向社会发布岗位。")
	result := PrefilterSentences(left, right, DefaultPrefilterThreshold)
	if result.LocalPass || len(result.Gray) == 0 {
		t.Fatalf("报告新增未申报业务必须进入灰区：%+v", result)
	}
	if !strings.Contains(result.Gray[0].Right.Text, "新增对外互联网招聘门户") {
		t.Fatalf("灰区应保留新增业务原句：%+v", result.Gray)
	}
	if len(result.Matched) != 1 {
		t.Fatalf("已匹配的医保句应继续作为本地依据：%+v", result.Matched)
	}
}

func TestTextPrefilterUsesPhysicalLocations(t *testing.T) {
	sentences := SplitTextSentencesAt("report", "第一句。第二句。", []string{"第 108 段", "第 109 段"})
	if len(sentences) != 2 || sentences[0].Location != "第 108 段" || sentences[1].Location != "第 109 段" {
		t.Fatalf("分句必须保留物理坐标：%+v", sentences)
	}
}
