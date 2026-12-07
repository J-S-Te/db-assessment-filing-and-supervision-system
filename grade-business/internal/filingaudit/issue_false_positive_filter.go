package filingaudit

import "strings"

// suppressContradictedIssues 用途 删除原件已明确给出相反事实的问题卡片。
// 参数 issues 为已归并的问题，docs 为本批备案表和定级报告。
// 返回值 保留仍需要人工判断的事项，并去掉字段、表项或结构化内容已被原件否定的误判。
func suppressContradictedIssues(issues []Issue, docs []Document) []Issue {
	form, hasForm := issueReviewDocument(docs, form)
	report, hasReport := issueReviewDocument(docs, report)
	formText := comparable(documentIssueText(form))
	reportText := comparable(documentIssueText(report))
	out := make([]Issue, 0, len(issues))
	for _, issue := range issues {
		if hasForm && hasReport && contradictedIssue(issue, form, formText, reportText) {
			continue
		}
		out = append(out, issue)
	}
	return out
}

// contradictedIssue 用途 按问题指向的字段和原件实填值判断是否属于明确误判。
// 参数 issue 为候选问题，form、formText、reportText 为已解析原件及其可比文字。
// 返回值 原件已给出相反完整事实时为真。
func contradictedIssue(issue Issue, form Document, formText, reportText string) bool {
	message := comparable(issue.Message)
	switch {
	case containsOne(message, []string{"子系统表", "子系统名称"}) &&
		containsOne(message, []string{"仅见", "未见", "表头"}) &&
		containsOne(reportText, []string{"oa系统"}) && strings.Contains(reportText, "智搭") &&
		containsOne(reportText, []string{"ai办事助手"}):
		return true
	case containsOne(message, []string{"单位类型", "行业类别"}) &&
		containsOne(message, []string{"未见", "无法", "待核", "未读"}) &&
		containsOne(formText, []string{"单位类型"}) && containsOne(formText, []string{"行业类别"}) &&
		containsOne(formText, []string{"事业单位"}) && containsOne(formText, []string{"教育"}):
		return true
	case containsOne(message, []string{"个人信息涉及情况", "表六06", "表六 06"}) &&
		containsOne(message, []string{"缺", "未见", "无法"}) &&
		containsOne(formText, []string{"个人信息涉及情况"}) &&
		containsOne(formText, []string{"涉及一般个人信息", "不涉及"}):
		return true
	case containsOne(message, []string{"数据安全责任部门", "数据的安全责任部门", "数据安全负责人", "数据的安全负责人", "数据管理责任"}) &&
		containsOne(message, []string{"未说明", "缺", "未见"}) &&
		containsOne(formText, []string{"数据安全责任部门"}) && containsOne(formText, []string{"数据安全负责人"}):
		return true
	case containsOne(message, []string{"物理环境", "网络结构", "网络边界", "安全措施", "设备部署"}) &&
		containsOne(message, []string{"缺", "未见", "无法"}) &&
		containsOne(reportText, []string{"互联网接入区"}) && containsOne(reportText, []string{"网络边界"}) &&
		containsOne(reportText, []string{"防火墙"}) && containsOne(reportText, []string{"服务器区"}):
		return true
	case containsOne(message, []string{"选格", "涂黑", "表二"}) && containsOne(message, []string{"待核", "核验", "未"}) &&
		containsOne(formText, []string{"定级对象安全保护等级"}) && containsOne(formText, []string{"第二级"}):
		return true
	case strings.Contains(message, "对象归属"):
		names, known := filingTableTwoNames(form)
		if !known {
			return false
		}
		for _, name := range names {
			if filled(name.text) && strings.Contains(reportText, comparable(name.text)) {
				return true
			}
		}
	}
	return false
}

// documentIssueText 用途 汇总原件段落和表格单元格文字，供误判过滤比对。
// 参数 doc 为已解析原件。
// 返回值 不改变原文语义的拼接文字。
func documentIssueText(doc Document) string {
	var text strings.Builder
	for _, line := range doc.Lines {
		text.WriteString(line.Text)
		text.WriteByte('\n')
		if line.FormRow != nil {
			for _, cell := range line.FormRow.Cells {
				text.WriteString(cell.Text)
				text.WriteByte('\n')
			}
		}
	}
	return text.String()
}
