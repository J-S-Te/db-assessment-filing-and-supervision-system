package access

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type Role string

const (
	SystemAdmin Role = "ROLE_SYS_ADMIN"
	Regulator   Role = "ROLE_REGULATOR"
	OrgAdmin    Role = "ROLE_ORG_ADMIN"
	Operator    Role = "ROLE_OPERATOR"
)

type Principal struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Role       Role   `json:"roleCode"`
	AreaCode   string `json:"areaCode,omitempty"`
	SubjectID  string `json:"subjectId,omitempty"`
	Subject    string `json:"subjectName,omitempty"`
	MustChange bool   `json:"mustChangePassword"`
}

type principalKey struct{}

// Current 从已验证的会话上下文读取账号身份。
// 参数 ctx 为业务请求上下文。
// 返回值 可信身份以及会话是否已由权限网关验证。
func Current(ctx context.Context) (Principal, bool) {
	value, ok := ctx.Value(principalKey{}).(Principal)
	return value, ok
}

const aiReviewContextPattern = "GET /api/v1/ai-review/context"
const reportAuditRoute = "/reports/{id}/review-actions"
const reportAuditPattern = "POST /api/v1" + reportAuditRoute
const reportAuditPermission = "admin.grade.report.audit"

// isAIReviewPattern 仅匹配固定的审核入口、任务及结果接口。
func isAIReviewPattern(pattern string) bool {
	switch pattern {
	case aiReviewContextPattern, "GET /api/v1/reports/{id}/attachments/{attachmentId}/pdf-stream",
		"GET /api/v1/ai-review/uploads", "GET /api/v1/ai-review/uploads/{id}", "GET /api/v1/ai-review/uploads/{id}/pdf",
		"GET /api/v1/reports/{id}/ai-review/runs/latest",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/page-view", "GET /review/{$}", "GET /review/{asset...}", "GET /review",
		"GET /api/v1/ai-review/capabilities",
		"GET /api/v1/reports/{id}/ai-review/runs", "POST /api/v1/reports/{id}/ai-review/runs",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}",
		"POST /api/v1/reports/{id}/ai-review/runs/{runId}/cancel",
		"POST /api/v1/reports/{id}/ai-review/runs/{runId}/decisions",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/result",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/findings",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/checks",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/gaps",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/evidence/{sourceId}",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/original",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/markdown",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/events":
		return true
	default:
		return false
	}
}

const directoryOptions = "/api/v1/directory/options"

// allowed 按实际匹配的服务端路由与方法判断角色授权。
// 参数 actor 为当前会话身份，pattern 为 ServeMux 解析的路由模式。
// 返回值 当前角色能进入该业务路由时为真。
func allowed(actor Principal, pattern string) bool {
	role := actor.Role
	if pattern == "POST /api/v1/ai-review/uploads" {
		return role == SystemAdmin
	}
	if isAIReviewPattern(pattern) {
		pattern = reportAuditPattern
	}
	if pattern == institutionAccountPattern {
		return role == SystemAdmin
	}
	if pattern == registrationListPattern || pattern == registrationReviewPattern {
		return role == SystemAdmin || role == Regulator
	}
	method, path, ok := strings.Cut(pattern, " ")
	if !ok || !strings.HasPrefix(path, "/api/v1/") {
		return false
	}
	if path == directoryOptions {
		return method == "GET" && (role == SystemAdmin || role == OrgAdmin || role == Operator)
	}
	switch {
	case strings.HasPrefix(path, "/api/v1/institution/"):
		if strings.HasSuffix(path, "/review-actions") {
			return role == OrgAdmin && (path == "/api/v1/institution/filings/{id}/review-actions" ||
				path == "/api/v1/institution/filing-applications/{id}/review-actions")
		}
		return role == OrgAdmin
	case strings.HasPrefix(path, "/api/v1/operator/"):
		return role == Operator
	case role == SystemAdmin:
		return true
	case role == Regulator:
		if pattern == "GET /api/v1/dashboard/district-response" ||
			pattern == "GET /api/v1/dashboard/risk-by-district" {
			return slices.Contains(cityDistricts[quzhouCityCode], actor.AreaCode)
		}
		return regulatorAllowed(method, path)
	default:
		return false
	}
}

// regulatorAllowed 用途为开放已接通辖区筛选的业务接口和共享知识条目。
// 参数 method、path 为实际匹配的接口方法和路径。
// 返回值 确认具备辖区校验或属于共享知识数据时为真。
func regulatorAllowed(method, path string) bool {
	switch method + " " + strings.TrimPrefix(path, "/api/v1") {
	case "PUT /filings/{id}/prechecks/review/{ruleId}",
		"PUT /filings/{id}/prechecks/{jobId}/issues/{issueId}/review",
		"PUT /filings/{id}/prechecks/{jobId}/conclusions/{conclusionId}/review",
		"POST /filings/{id}/prechecks/{jobId}/issues",
		"POST /filings/{id}/review-actions",
		"POST /filings/{id}/prechecks",
		"POST /filings/{id}/prechecks/{jobId}/cancel",
		"POST /filings/{id}/prechecks/{jobId}/visual-recheck",
		"POST /filings/{id}/withdrawal/decision",
		"POST " + reportAuditRoute,
		"POST /filing-applications/{id}/review-actions",
		"POST /filing-applications/{id}/withdrawal/decision",
		"POST /implementations/{id}/actions",
		"POST /remediations/{id}/review-actions",
		"POST /remediations/reminders",
		"POST /hazards",
		"POST /hazards/{target}/{operation}",
		"POST /alerts/{id}/actions",
		"POST /supervisions",
		"POST /supervisions/batches",
		"POST /supervisions/batches/preview",
		"POST /supervisions/{id}/actions",
		"POST /supervisions/{id}/attachments",
		"POST /supervisions/{id}/site-inspection/actions",
		"POST /supervisions/{id}/site-inspection/attachments":
		return true
	case "GET /filings", "GET /filings/{id}", "GET /filings/{id}/review-history",
		"GET /filings/{id}/prechecks/{jobId}", "GET /filings/{id}/prechecks/review",
		"GET /filings/{id}/prechecks/{jobId}/stage-detail",
		"GET /filings/{id}/prechecks/{jobId}/stage-detail/{callId}",
		"GET /filings/{id}/prechecks/{jobId}/issues",
		"GET /filings/{id}/prechecks/{jobId}/conclusions",
		"GET /filings/{id}/prechecks/{jobId}/material-comparison",
		"GET /filings/{id}/withdrawal",
		"GET /reports", "GET /reports/{id}", "GET /reports/{id}/review-history",
		"GET /filings/{id}/attachments", "GET /filings/{id}/attachments/{attachmentId}",
		"GET /filings/{id}/attachments/{attachmentId}/text",
		"GET /reports/{id}/attachments", "GET /reports/{id}/attachments/{attachmentId}",
		"GET /filing-applications", "GET /filing-applications/{id}",
		"GET /filing-applications/{id}/review-history", "GET /filing-applications/{id}/withdrawal",
		"GET /filing-applications/{id}/attachments", "GET /filing-applications/{id}/attachments/{attachmentId}",
		"GET /implementations", "GET /implementations/{id}", "GET /implementations/{id}/history",
		"GET /implementations/{id}/precheck",
		"GET /remediations", "GET /remediations/statistics", "GET /remediations/export",
		"GET /remediations/{id}", "GET /remediations/{id}/review-history",
		"GET /remediations/{id}/attachments", "GET /remediations/{id}/attachments/{attachmentId}",
		"GET /hazards", "GET /hazards/filing-options", "GET /hazards/export",
		"GET /hazards/{id}", "GET /hazards/{id}/history",
		"GET /hazards/{id}/attachments", "GET /hazards/{id}/attachments/{attachmentId}",
		"GET /alerts", "GET /alerts/summary", "GET /alerts/supervision-leads", "GET /alerts/{id}",
		"GET /supervisions/batches/template-options",
		"GET /supervisions", "GET /supervisions/filing-options", "GET /supervisions/{id}",
		"GET /supervisions/{id}/history", "GET /supervisions/{id}/attachments/{attachmentId}",
		"GET /supervisions/{id}/site-inspection", "GET /supervisions/{id}/site-inspection/attachments/{attachmentId}",
		"GET /review-feedback/{resource}/{id}",
		"GET /knowledge", "GET /knowledge/{id}",
		"GET /knowledge/{id}/versions", "GET /knowledge/{id}/versions/{version}":
		return true
	}
	return false
}

// bindSubject 将已认证的主体名称绑定到迁移前已实现数据隔离的接口。
// 参数 r 为待处理的请求，actor 为当前账号，pattern 为匹配接口。
// 返回值 请求范围与可信主体一致或已从会话自动补齐时为真。
func bindSubject(r *http.Request, actor Principal, pattern string) bool {
	if actor.Role != OrgAdmin && actor.Role != Operator {
		return true
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || actor.Subject == "" {
		return false
	}
	key, other := "institution", "organization"
	if actor.Role == Operator {
		key, other = other, key
	}
	if query.Has(other) || query.Has(key) &&
		(len(query[key]) != 1 || query.Get(key) != actor.Subject) {
		return false
	}
	if pattern == "GET "+directoryOptions && actor.Role == Operator {
		return !query.Has(key) && len(query["kind"]) == 1 && query.Get("kind") == "institution"
	}
	if actor.Role == OrgAdmin && query.Get("review") == "assigned" {
		return pattern == "GET /api/v1/institution/filings" ||
			pattern == "GET /api/v1/institution/filing-applications"
	}
	query.Set(key, actor.Subject)
	r.URL.RawQuery = query.Encode()
	return true
}

type sessionView struct {
	Principal
	Portal      string         `json:"portal"`
	DataScope   string         `json:"dataScope"`
	Home        string         `json:"home"`
	Pages       []string       `json:"pages"`
	Menu        []string       `json:"menu"`
	Permissions []string       `json:"permissions"`
	Dashboard   *dashboardArea `json:"dashboardArea,omitempty"`
}

// view 提供当前角色可用的数据范围、页面、菜单和操作权限。
// 参数 actor 为已验证的账号信息。
// 返回值 三端路由守卫与导航可直接使用的会话权限视图。
func view(actor Principal) sessionView {
	data := sessionView{Principal: actor, Portal: "admin", DataScope: "ALL", Home: "/",
		Permissions: []string{}}
	switch actor.Role {
	case SystemAdmin:
		data.Menu = []string{"home", "grade", "archive", "monitor", "agent", "screen", "system"}
		data.Pages = []string{"/", "/flow", "/filings", "/filing-applications", "/filing-material-policy",
			"/implementations", "/reports", "/remediations", "/hazards", "/archives", "/alerts",
			"/supervisions", "/material-expiries", "/assessment-dues", "/monitor/publications",
			"/knowledge", "/dashboard", "/audit", "/workday-calendar", "/tag-catalog", "/institution-accounts", "/operator-registrations"}
		data.Permissions = []string{"admin.agent.kb.edit", "admin.monitor.rule.config",
			"admin.grade.case.edit", "admin.grade.filing.audit", "admin.sys.user.edit", registrationPermission}
	case Regulator:
		data.DataScope, data.Home = "AREA", "/filings"
		data.Menu = []string{"grade", "archive", "monitor", "agent", "system"}
		data.Pages = []string{"/filings", "/filing-applications", "/implementations", "/reports",
			"/remediations", "/hazards", "/alerts", "/supervisions", "/knowledge", "/flow", "/operator-registrations"}
		if data.Dashboard = quzhouDashboard(actor.AreaCode); data.Dashboard != nil {
			data.Menu = append(data.Menu, "screen")
			data.Pages = append(data.Pages, "/dashboard")
		}
		data.Permissions = []string{"admin.grade.filing.audit", registrationPermission}
	case OrgAdmin:
		data = scopedView(data, "institution", "ORG", []string{"workbench", "filings", "implementations",
			"reports", "hazards", "directory", "publications", "alerts", "feedback"},
			[]string{"filing-applications", "material-expiries", "assessment-dues"})
	case Operator:
		data = scopedView(data, "operator", "UNIT", []string{"workbench", "filings",
			"hazards", "remediations", "assessment-history", "supervisions", "feedback", "alerts",
			"publications"}, []string{"filing-applications", "material-expiries", "assessment-dues"})
	}
	if allowed(actor, reportAuditPattern) {
		data.Menu = append(data.Menu, "ai-review")
		data.Pages = append(data.Pages, "/review")
		data.Permissions = append(data.Permissions, reportAuditPermission, "admin.ai-review.view")
	}
	return data
}

// scopedView 生成主体端的首页及有权进入的办事页面。
// 参数 data 为会话视图，portal、scope 为办理端及范围，menu、extra 为导航和关联页。
// 返回值 当前主体端的完整导航权限。
func scopedView(data sessionView, portal, scope string, menu, extra []string) sessionView {
	data.Portal, data.DataScope, data.Home = portal, scope, "/"+portal+"/workbench"
	data.Menu = menu
	for _, key := range append(append([]string{}, menu...), extra...) {
		data.Pages = append(data.Pages, "/"+portal+"/"+key)
	}
	return data
}
