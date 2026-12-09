package filingaudit

import "strings"

// fallbackFieldEvidence 用途 在模型未回传字段坐标时，用原件行文定位候选位置，避免只给泛化待核。
// 参数 field 为检查点，docs 为当前对象材料。
// 返回值 找到的候选证据；未找到时为空。
func fallbackFieldEvidence(field string, docs []Document) Evidence {
	keywords := fallbackFieldKeywords[field]
	if len(keywords) == 0 {
		return Evidence{}
	}
	for _, doc := range docs {
		if doc.Kind != report && doc.Kind != form {
			continue
		}
		for _, line := range doc.Lines {
			text := strings.TrimSpace(line.Text)
			if text == "" || line.Location == "" {
				continue
			}
			for _, keyword := range keywords {
				if strings.Contains(text, keyword) {
					return Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
						Location: line.Location, Quote: text}
				}
			}
		}
	}
	return Evidence{}
}

var fallbackFieldKeywords = map[string][]string{
	"report_system_name":          {"系统名称", "定级对象名称"},
	"report_data_classification":  {"数据分类", "数据级别", "重要数据", "一般数据"},
	"report_classification_date":  {"定级日期", "定级时间"},
	"report_commission_date":      {"投入运行", "上线运行"},
	"responsibility_contact_name": {"主管", "负责人", "联系人"},
	"report_duty_consistency":     {"定级责任单位", "责任单位"},
	"report_technology_usage":     {"新技术", "技术应用"},
	"report_actual_final_grade":   {"最终", "保护等级"},
	"business_report_grade":       {"业务信息", "安全保护等级"},
	"service_report_grade":        {"系统服务", "安全保护等级"},
}
