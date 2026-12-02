package cases

import (
	"errors"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"

	"grade-business/internal/httpx"
)

const maxReportImportFiles = 50

// registerReportImports 用途为接入监管备案匹配和机构实施计划匹配的报告上传。
// 参数 mux 为受原有监管和机构权限网关保护的业务路由。
// 返回值 无。
func (s *Service) registerReportImports(mux *http.ServeMux) {
	const path = "/api/v1/institution/reports"
	mux.HandleFunc("POST "+path+"/import-matches", withInstitution(s.matchReportImportsHTTP))
	mux.HandleFunc("POST "+path+"/import-drafts", s.reportImportHTTP(false))
	mux.HandleFunc("POST "+path+"/import-submissions", s.reportImportHTTP(true))
	mux.HandleFunc("POST /api/v1/reports/import-matches", func(w http.ResponseWriter, r *http.Request) {
		s.matchReportImportsHTTP(w, r, "")
	})
	mux.HandleFunc("POST /api/v1/reports/import-drafts", func(w http.ResponseWriter, r *http.Request) {
		s.createReportImportHTTP(w, r, "", false)
	})
}

// matchReportImportsHTTP 用途为批量精确匹配，或在单件原件名限定的范围内重新检索。
// 参数 w、r 为响应及名称和可选检索词，institution 为空时按监管办件匹配备案。
// 返回值 与原文件顺序一致的定位结果，失败时返回业务错误。
func (s *Service) matchReportImportsHTTP(w http.ResponseWriter, r *http.Request, institution string) {
	var form struct {
		FileNames []string `json:"fileNames"`
		Query     string   `json:"query,omitempty"`
	}
	if httpx.Decode(w, r, &form) != nil || len(form.FileNames) == 0 || len(form.FileNames) > maxReportImportFiles ||
		(form.Query != "" && (len(form.FileNames) != 1 || !validText(form.Query, 200))) {
		respondError(w, ErrInvalid)
		return
	}
	items := make([]reportImportMatch, len(form.FileNames))
	names := make([]reportFileIdentity, len(form.FileNames))
	valid := make([]reportFileIdentity, 0, len(form.FileNames))
	for i, file := range form.FileNames {
		identity, ok := reportFileNames(file)
		if !ok {
			items[i].State = "invalid_name"
			continue
		}
		names[i] = identity
		valid = append(valid, identity)
	}
	var matches map[reportFileIdentity]reportImportMatch
	var err error
	if institution == "" {
		matches, err = s.batchReportFilings(r.Context(), valid)
	} else {
		matches, err = s.batchReportPlans(r.Context(), institution, valid)
	}
	if err != nil {
		respondError(w, err)
		return
	}
	for i, identity := range names {
		if items[i].State == "invalid_name" {
			continue
		}
		match, found := matches[identity]
		if !found || (match.State != "ambiguous" && form.Query != "" && !matchesImportQuery(form.Query, identity, match)) {
			match = reportImportMatch{State: "unmatched"}
		}
		if institution != "" {
			match.FilingID = ""
		}
		items[i] = match
	}
	respond(w, http.StatusOK, itemResponse[reportImportMatch]{Items: items}, nil)
}

// matchesImportQuery 用途为按检索词收窄当前文件的最新精确匹配结果。
// 参数 query 为手工输入的词，identity 为文件名，match 为当前办理端可见的匹配记录。
// 返回值 单位、系统、备案编号或匹配标识命中时为真。
func matchesImportQuery(query string, identity reportFileIdentity, match reportImportMatch) bool {
	value := strings.ToLower(strings.TrimSpace(query))
	return strings.Contains(strings.ToLower(identity.organization), value) ||
		strings.Contains(strings.ToLower(identity.system), value) ||
		strings.Contains(strings.ToLower(match.FilingNumber), value) || strings.Contains(match.ImplementationID, value) ||
		strings.Contains(match.FilingID, value)
}

// reportImportHTTP 用途为将单份报告上传绑定到指定办理入口。
// 参数 sendForReview 表示登记原件后是否立即送审。
// 返回值 已校验会话机构范围的上传处理函数。
func (s *Service) reportImportHTTP(sendForReview bool) http.HandlerFunc {
	return withInstitution(func(w http.ResponseWriter, r *http.Request, institution string) {
		s.createReportImportHTTP(w, r, institution, sendForReview)
	})
}

// createReportImportHTTP 用途为接收单件报告上传，校验文件和所选备案或实施计划。
// 参数 w、r 为响应和限量表单，institution 为空时接收监管备案关联，sendForReview 表示是否送审。
// 返回值 无，成功提供办理回执或返回可逐行处理的错误。
func (s *Service) createReportImportHTTP(w http.ResponseWriter, r *http.Request, institution string, sendForReview bool) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxReportPDFSize+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			respondError(w, ErrFileSize)
			return
		}
		respondError(w, ErrInvalid)
		return
	}
	defer r.MultipartForm.RemoveAll()
	selectedField := "filingId"
	if institution != "" {
		selectedField = "implementationId"
	}
	part, selection, err := importUploadFields(r.MultipartForm, selectedField)
	if err != nil {
		respondError(w, err)
		return
	}
	identity, ok := reportFileNames(part.Filename)
	if !ok {
		respondError(w, errReportImportName)
		return
	}
	if part.Size == 0 || part.Size > MaxReportPDFSize {
		respondError(w, ErrFileSize)
		return
	}
	result, err := s.stageReportImport(r, part, institution, selection, identity, sendForReview)
	respond(w, http.StatusCreated, result, err)
}

// importUploadFields 用途为拒绝重复、缺失及不受支持的上传字段。
// 参数 form 为已解析表单，selectedField 为办理端要求的关联字段。
// 返回值 报告文件、请求及计划与人员的选择，或参数错误。
func importUploadFields(form *multipart.Form, selectedField string) (*multipart.FileHeader, reportImportSelection, error) {
	request, selected, file := form.Value["requestId"], form.Value[selectedField], form.File["file"]
	people, hasPerson := form.Value["assessmentPersonId"]
	fieldCount := 2
	var person string
	if hasPerson {
		if selectedField != "implementationId" || len(people) != 1 || !validID(people[0]) {
			return nil, reportImportSelection{}, ErrInvalid
		}
		fieldCount++
		person = strings.ToLower(people[0])
	}
	if len(form.Value) != fieldCount || len(form.File) != 1 || len(request) != 1 ||
		len(selected) != 1 || len(file) != 1 || !validID(request[0]) || !validID(selected[0]) {
		return nil, reportImportSelection{}, ErrInvalid
	}
	return file[0], reportImportSelection{requestID: strings.ToLower(request[0]),
		targetID: strings.ToLower(selected[0]), assessmentPersonID: person}, nil
}

// stageReportImport 用途为复用机构报告的内容校验及附件目录，失败时清理未入库文件。
// 参数 r、part 为导入请求及文件，institution、selection、identity 描述机构、关联选择及文件名。
// sendForReview 表示是否在登记后直接送审。
// 返回值 办理回执或校验、写入错误。
func (s *Service) stageReportImport(r *http.Request, part *multipart.FileHeader,
	institution string, selection reportImportSelection, identity reportFileIdentity, sendForReview bool,
) (mutation, error) {
	source, err := part.Open()
	if err != nil {
		return mutation{}, err
	}
	defer source.Close()
	h := endpoint{service: s, kind: report}
	file, err := h.stageCaseMaterial(attachmentRow{Attachment: Attachment{Kind: "report_file", FileName: part.Filename}}, source, true)
	if err != nil {
		return mutation{}, err
	}
	result, replayed, err := s.importReport(r.Context(), institution, selection, identity, file, sendForReview)
	if err != nil || replayed {
		if cleanup := s.discardUnreferenced(r.Context(), file.fileKey); cleanup != nil {
			slog.Warn("未登记的导入报告暂待清理")
		}
	}
	return result, err
}
