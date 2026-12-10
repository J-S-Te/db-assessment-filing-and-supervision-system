package aireview

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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

type pageGap struct {
	GapID  string `json:"gap_id"`
	Kind   string `json:"kind"`
	Domain string `json:"domain,omitempty"`
	Code   string `json:"code,omitempty"`
	Pages  []int  `json:"pages,omitempty"`
	Reason string `json:"reason"`
}

type pageSummary struct {
	SubstantiveErrors   int `json:"substantive_errors"`
	QualityDefects      int `json:"quality_defects"`
	Advisories          int `json:"advisories"`
	ReviewQueueItems    int `json:"review_queue_items"`
	ParserGaps          int `json:"parser_gaps"`
	ParserNotRun        int `json:"parser_not_run"`
	ExternalContextGaps int `json:"external_context_gaps"`
	ExecutionSkipped    int `json:"execution_skipped"`
	LedgerUnits         int `json:"ledger_units"`
}

type pageView struct {
	RunID             string          `json:"run_id"`
	AttachmentID      string          `json:"attachment_id"`
	ReportSHA256      string          `json:"report_sha256"`
	Status            string          `json:"status"`
	FailureCode       string          `json:"failure_code,omitempty"`
	Items             []pageItem      `json:"items"`
	Limitations       []string        `json:"limitations"`
	Gaps              []pageGap       `json:"gaps,omitempty"`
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

// pageViewHTTP 读取指定任务或最新任务的公开执行状态与页级结果。
// 参数 w、r 为已鉴权响应与请求，报告和任务均取自路由。
// 返回值 无，仅为通过正式校验的完成任务投影机器结果。
func (s *Service) pageViewHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		reply(w, 0, nil, ErrInput)
		return
	}
	reportID, runID := r.PathValue("id"), r.PathValue("runId")
	var job Job
	if runID == "" {
		page, err := s.List(r.Context(), reportID, "")
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		if len(page.Items) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		job = page.Items[0]
	} else {
		var err error
		job, err = s.Get(r.Context(), reportID, runID)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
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
		var raw []byte
		err := s.db.QueryRow(r.Context(), `SELECT result
			FROM report_ai_review_runs WHERE id=$1 AND COALESCE(report_id,upload_id)=$2 AND result IS NOT NULL`, job.ID, job.ReportID).Scan(&raw)
		if err == nil {
			var titles map[string]string
			if engine, ok := s.engine.(*CLIEngine); ok {
				titles = engine.ruleTitles
			}
			err = projectPageItems(raw, job, &view, titles)
		}
		if err == nil {
			err = s.readDecisions(r.Context(), &view)
		}
		if err == nil && s.root != "" && validID(job.ID) {
			if info, statErr := os.Stat(filepath.Join(s.directory(job.ID), "result", "review-zh.md")); statErr == nil && info.Mode().IsRegular() {
				view.MarkdownAvailable = true
			}
		}
		if err != nil {
			reply(w, 0, nil, sourceError(err))
			return
		}
	}
	reply(w, 200, view, nil)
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
		Limitations []string `json:"limitations"`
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
	view.Limitations = result.Limitations
	return nil
}
