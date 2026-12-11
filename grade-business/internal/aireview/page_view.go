package aireview

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

type pageQuote struct {
	Page  int    `json:"page_no"`
	Quote string `json:"quote"`
}

type numericSummary struct {
	PrintedTotal string `json:"printed_total,omitempty"`
	Computed     string `json:"computed,omitempty"`
	Difference   string `json:"difference,omitempty"`
	Formula      string `json:"formula,omitempty"`
}

type pageItem struct {
	ID                 string          `json:"item_id"`
	Type               string          `json:"item_type"`
	Category           string          `json:"category,omitempty"`
	Source             string          `json:"source,omitempty"`
	Domain             string          `json:"domain,omitempty"`
	Code               string          `json:"code,omitempty"`
	Title              string          `json:"title"`
	Priority           string          `json:"priority,omitempty"`
	Reason             string          `json:"reason,omitempty"`
	Observed           string          `json:"observed,omitempty"`
	Expected           string          `json:"expected,omitempty"`
	Action             string          `json:"suggested_action,omitempty"`
	VerificationStatus string          `json:"verification_status,omitempty"`
	VerificationNote   string          `json:"verification_note,omitempty"`
	NumericSummary     *numericSummary `json:"numeric_summary,omitempty"`
	Primary            *int            `json:"primary_page"`
	Pages              []int           `json:"pages"`
	Quotes             []pageQuote     `json:"page_quotes"`
	Decision           *humanDecision  `json:"human_decision,omitempty"`
}

type pageSummary struct {
	SubstantiveErrors int `json:"substantive_errors"`
	QualityDefects    int `json:"quality_defects"`
	Advisories        int `json:"advisories"`
}

type pageView struct {
	RunID             string          `json:"run_id"`
	AttachmentID      string          `json:"attachment_id"`
	ReportSHA256      string          `json:"report_sha256"`
	Status            string          `json:"status"`
	FailureCode       string          `json:"failure_code,omitempty"`
	Items             []pageItem      `json:"items"`
	Limitations       []string        `json:"limitations"`
	Summary           *pageSummary    `json:"summary,omitempty"`
	MarkdownAvailable bool            `json:"markdown_available,omitempty"`
	Progress          *reviewProgress `json:"progress,omitempty"`
}

type reportAnchor struct {
	Locator string  `json:"artifact_locator"`
	ID      string  `json:"id"`
	Kind    string  `json:"source_kind"`
	SHA256  string  `json:"source_sha256"`
	Page    *int    `json:"page_no_1based"`
	Quote   *string `json:"quote"`
}

type sourceRefs struct {
	Primary []string `json:"source_refs"`
	Counter []string `json:"counter_evidence_refs"`
}

// pageViewHTTP 用途：读取当前任务的执行状态与页级问题。
// 参数：w、r 为已鉴权的响应和请求，报告和任务均取自路由。
// 返回值：无。仅为通过正式校验的完成任务投影问题。
func (s *Service) pageViewHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	reportID, runID := r.PathValue("id"), r.PathValue("runId")
	job, err := s.currentReview(r.Context(), reportID, runID)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if job.ID == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	view := pageView{RunID: job.ID, AttachmentID: job.AttachmentID, ReportSHA256: job.SourceSHA256,
		Status: job.Status, FailureCode: job.FailureCode, Items: []pageItem{}, Limitations: []string{}}
	progress, err := s.readReviewProgress(r.Context(), job)
	if err == nil {
		view.Progress = progress
	} else if r.Context().Err() == nil {
		slog.Warn("无法读取审核阶段时间", "error_type", fmt.Sprintf("%T", err))
	}
	if job.Status == "COMPLETED" || job.Status == "COMPLETED_WITH_GAPS" {
		if !job.hasResult {
			reply(w, 0, nil, ErrConflict)
			return
		}
		if err := s.readPageItems(r.Context(), job, &view); err != nil {
			reply(w, 0, nil, sourceError(err))
			return
		}
		if err := s.readDecisions(r.Context(), &view); err != nil {
			reply(w, 0, nil, sourceError(err))
			return
		}
		view.MarkdownAvailable = true
	}
	reply(w, 200, view, nil)
}

// readPageItems 用途：读取已鉴权批次的结果，生成页面和导出共用的问题清单。
// 参数：ctx 控制查询，job 提供批次和冻结原件身份，view 接收问题与摘要。
// 返回值：结果读取或投影失败时返回错误。
func (s *Service) readPageItems(ctx context.Context, job Job, view *pageView) error {
	var raw []byte
	err := s.db.QueryRow(ctx, `SELECT result FROM report_ai_review_runs
        WHERE id=$1 AND COALESCE(report_id,upload_id)=$2 AND result IS NOT NULL`, job.ID, job.ReportID).Scan(&raw)
	if err != nil {
		return err
	}
	var titles map[string]string
	if engine, ok := s.engine.(*CLIEngine); ok {
		titles = engine.ruleTitles
	}
	return projectPageItems(raw, job, view, titles)
}

// renderPageMarkdown 用途：以线上问题清单生成可下载的 Markdown。
// 参数：items 为已完成展示过滤的问题及其页级证据。
// 返回值：含问题、依据和物理页定位的 Markdown，空清单返回对应说明。
func renderPageMarkdown(items []pageItem) string {
	var out strings.Builder
	out.WriteString("# 审核问题清单\n\n")
	if len(items) == 0 {
		out.WriteString("本次审核未发现正式问题。\n")
		return out.String()
	}
	fmt.Fprintf(&out, "正式问题共 %d 条。\n", len(items))
	inline := strings.NewReplacer(
		"\\", "\\\\", "`", "\\`", "*", "\\*", "_", "\\_", "#", "\\#", "[", "\\[", "]", "\\]",
		"&", "&amp;", "<", "&lt;", ">", "&gt;", "\r\n", " ", "\r", " ", "\n", " ",
	)
	type detail struct{ label, text string }
	for i, item := range items {
		fmt.Fprintf(&out, "\n## %d. %s\n\n", i+1, inline.Replace(item.Title))
		details := []detail{
			{"级别", item.Priority},
			{"章节", item.Domain},
			{"规则", item.Code},
			{"来源", item.Source},
			{"问题说明", item.Reason},
			{"报告记录", item.Observed},
			{"核对预期", item.Expected},
			{"核证说明", item.VerificationNote},
			{"整改建议", item.Action},
		}
		if n := item.NumericSummary; n != nil {
			details = append(details, detail{"报告值", n.PrintedTotal}, detail{"复算值", n.Computed},
				detail{"差额", n.Difference}, detail{"复算公式", n.Formula})
		}
		for _, field := range details {
			if field.text != "" {
				fmt.Fprintf(&out, "- **%s** %s\n", field.label, inline.Replace(field.text))
			}
		}
		if len(item.Pages) > 0 {
			pages := make([]string, len(item.Pages))
			for j, page := range item.Pages {
				pages[j] = strconv.Itoa(page)
			}
			fmt.Fprintf(&out, "- **PDF 物理页** %s\n", strings.Join(pages, "、"))
		}
		for _, quote := range item.Quotes {
			fmt.Fprintf(&out, "- **第 %d 页原文** %s\n", quote.Page, inline.Replace(quote.Quote))
		}
	}
	return out.String()
}

// projectPageItems 用途：筛选可展示的审核发现，并绑定原件证据。
// 参数：raw 为已验证的审核结果，job 提供冻结原件与物理页，view 接收投影，titles 提供规则的中文标题。
// 返回值：无效 JSON 或范围错误；只采用原件同摘要的页级锚点。
func projectPageItems(raw []byte, job Job, view *pageView, titles map[string]string) error {
	if isV2ReviewPayload(raw) {
		return projectV2PageItems(raw, job, view)
	}
	var result struct {
		Evidence struct {
			Anchors []reportAnchor `json:"anchors"`
		} `json:"evidence_index"`
		Findings []struct {
			ID       string          `json:"finding_id"`
			Instance string          `json:"instance_id"`
			Rule     string          `json:"rule_id"`
			Title    string          `json:"title"`
			Priority string          `json:"priority"`
			Reason   string          `json:"reason"`
			Observed json.RawMessage `json:"observed"`
			Expected json.RawMessage `json:"expected"`
			Action   string          `json:"suggested_action"`
			sourceRefs
		} `json:"findings"`
		Checks []struct {
			ID            string   `json:"instance_id"`
			Rule          string   `json:"rule_id"`
			Result        string   `json:"result"`
			Applicability string   `json:"applicability"`
			Reasons       []string `json:"reason_codes"`
			Planning      struct {
				UnitID    string `json:"unit_id"`
				Kind      string `json:"unit_kind"`
				Component string `json:"component"`
				Scope     struct {
					Section      string `json:"section"`
					ControlPoint string `json:"control_point"`
					Item         string `json:"item"`
				} `json:"parser_scope"`
				Inputs struct {
					Labels map[string]string `json:"matrix_axis_labels"`
				} `json:"inputs"`
			} `json:"planning"`
			Relation json.RawMessage `json:"relation_evidence"`
		} `json:"checks"`
	}
	if len(raw) > maxResultBytes || json.Unmarshal(raw, &result) != nil {
		return ErrConflict
	}
	pages, _, err := ParsePages(job.Pages, 10000)
	if err != nil {
		return err
	}
	selected := make(map[int]bool, len(pages))
	for _, page := range pages {
		selected[page] = true
	}
	anchors := make(map[string]reportAnchor)
	for _, anchor := range result.Evidence.Anchors {
		switch anchor.Kind {
		case "REPORT_NATIVE", "REPORT_OBSERVATION", "REPORT_DOSSIER":
			if anchor.SHA256 == job.SourceSHA256 && anchor.Page != nil && selected[*anchor.Page] {
				anchors[anchor.ID] = anchor
			}
		}
	}
	add := func(item pageItem, refs sourceRefs) {
		item.Pages, item.Quotes = []int{}, []pageQuote{}
		seenPages := map[int]bool{}
		seenQuotes := map[pageQuote]bool{}
		for _, ref := range slices.Concat(refs.Primary, refs.Counter) {
			anchor, ok := anchors[ref]
			if !ok {
				continue
			}
			page := *anchor.Page
			if item.Primary == nil && slices.Contains(refs.Primary, ref) {
				item.Primary = anchor.Page
			}
			if !seenPages[page] {
				seenPages[page] = true
				item.Pages = append(item.Pages, page)
			}
			if anchor.Quote != nil && *anchor.Quote != "" {
				characters := []rune(*anchor.Quote)
				quote := pageQuote{Page: page, Quote: string(characters[:min(160, len(characters))])}
				if !seenQuotes[quote] {
					seenQuotes[quote] = true
					item.Quotes = append(item.Quotes, quote)
				}
			}
		}
		slices.Sort(item.Pages)
		view.Items = append(view.Items, item)
	}
	checksByID := make(map[string]int, len(result.Checks))
	matrixSlots := make(map[string]json.RawMessage)
	for i, check := range result.Checks {
		if check.ID != "" {
			checksByID[check.ID] = i
		}
		if check.Rule == "LP-XREF-002.01" && check.Planning.Kind == "C/UNIQUE" {
			if check.Result == "NO_FINDING" && check.Planning.UnitID != "" {
				if _, exists := matrixSlots[check.Planning.UnitID]; exists {
					matrixSlots[check.Planning.UnitID] = nil
				} else {
					matrixSlots[check.Planning.UnitID] = check.Relation
				}
			}
		}
	}
	for _, finding := range result.Findings {
		if finding.ID == "" || hiddenPageReason(finding.Reason) {
			continue
		}
		i, hasCheck := checksByID[finding.Instance]
		component := ""
		if hasCheck {
			check := result.Checks[i]
			if check.Result == "NOT_APPLICABLE" || check.Applicability == "NOT_APPLICABLE" ||
				slices.ContainsFunc(check.Reasons, hiddenPageReason) {
				continue
			}
			component = check.Planning.Component
			scope := check.Planning.Scope
			if component == "SEMANTIC" && (scope.Section == "D" || finding.Rule == "LP-JUDGE-009.01") &&
				hiddenSemanticObjectFinding(scope.ControlPoint, scope.Item, finding.Reason, finding.Observed, finding.Expected) {
				continue
			}
		}
		priority := finding.Priority
		if component == "DETERMINISTIC" || (component == "" && job.Mode == modeDeterministic) {
			priority = "P0"
		}
		title, cause := findingExplanation(finding.Title, titles[finding.Rule], finding.Reason,
			finding.Observed, finding.Expected)
		refs := finding.sourceRefs
		if hasCheck && finding.Reason == matrixCountMismatch {
			check := result.Checks[i]
			if check.Rule == "LP-XREF-002.01" && check.Result == "FINDING" &&
				check.Planning.Kind == "C/MATRIX_DETAIL_FOUR_STATE" {
				var relation struct {
					Members []matrixViewMember `json:"members"`
				}
				if data := matrixSlots[check.Planning.UnitID]; len(data) != 0 && json.Unmarshal(data, &relation) != nil {
					relation.Members = nil
				}
				title, cause, refs = matrixFindingView(title, cause, finding.Observed, finding.Expected,
					check.Planning.Inputs.Labels, relation.Members, anchors, refs)
			}
		}
		add(pageItem{ID: "finding:" + finding.ID, Type: "FINDING", Title: title,
			Priority: priority, Reason: cause, Action: finding.Action}, refs)
	}
	return nil
}
