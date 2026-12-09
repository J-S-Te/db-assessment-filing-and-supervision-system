package precheck

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
)

// assessContents 使用独立批次模型并区分进度写入失败与模型回退。
// 参数 ctx、docs、materials、unit 为任务、已解析材料、材料快照及名录，
// run、progress 为可选执行记录及进度回调。
// 返回值 内容结论、模型错误、进度写入错误。
func (s *Service) assessContents(ctx context.Context, docs []filingaudit.Document,
	materials []Material, unit filingaudit.Unit, run *aiExecution, progress filingaudit.BatchProgress,
) (filingaudit.BatchResult, error, error) {
	model, ok := s.assessor.(batchAssessor)
	if !ok {
		if err := progress(filingaudit.ReviewingMaterials, nil, 0); err != nil {
			return filingaudit.BatchResult{}, nil, err
		}
		modelContext, cancel := context.WithTimeout(ctx, s.assessor.Timeout())
		defer cancel()
		// 通用单件模型不负责图文续审，无需接收本机转写。
		docs = slices.Clone(docs)
		for i := range docs {
			docs[i].LocalTopologyText = nil
		}
		checks, err := s.assessor.Assess(modelContext, docs, unit)
		result := filingaudit.BatchResult{Checks: checks}
		s.attachSemanticQuality(modelContext, &result, docs)
		return result, err, nil
	}
	docs = includeUnreadableMaterials(docs, materials)
	// 长文案例的终审耗时接近单件之和：按每份材料三个请求估算并整批留两分钟余量，
	// 上限放宽到 30 分钟，避免 20 分钟内跑不完时整批重来。
	duration := batchReviewTimeout(s.assessor.Timeout(), len(docs))
	modelContext, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	var progressErr error
	recordProgress := func(stage string, reviews []filingaudit.MaterialReview, total int) error {
		progressErr = progress(stage, reviews, total)
		return progressErr
	}
	if resumable, ok := model.(checkpointedAssessor); ok && run != nil {
		var result filingaudit.BatchResult
		err := run.BeforeRequest(modelContext)
		if err == nil {
			modelContext = run.withModelObservations(modelContext)
			if run.authorized && run.targetImages {
				modelContext = filingaudit.WithTargetImageAuthorization(modelContext)
			}
			if limited, ok := model.(interface {
				ModelBatchLimits() filingaudit.ModelBatchLimits
			}); ok {
				if limit := limited.ModelBatchLimits(); limit.Calls > 0 || limit.Tokens > 0 {
					modelContext = filingaudit.WithModelRequestGate(modelContext, func(ctx context.Context, tokens int64) error {
						return run.reserveModelBudget(ctx, limit, tokens)
					})
				}
			}
			modelContext = filingaudit.WithPriorSummaryDuration(modelContext, run.summaryElapsed)
			modelContext = filingaudit.WithSummaryOutputResumeJob(modelContext, run.job)
			result, err = run.assessAuditSnapshot(modelContext, resumable, docs, materials, unit, recordProgress)
			s.attachSemanticQuality(modelContext, &result, docs)
		}
		if run.err != nil {
			if errors.Is(run.err, context.DeadlineExceeded) &&
				errors.Is(modelContext.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				if errors.Is(err, filingaudit.ErrSummaryIncomplete) {
					return result, err, progressErr
				}
				return result, run.err, nil
			}
			return filingaudit.BatchResult{}, nil, run.err
		}
		return result, err, progressErr
	}
	result, err := model.AssessBatch(modelContext, docs, unit, recordProgress)
	s.attachSemanticQuality(modelContext, &result, docs)
	return result, err, progressErr
}

// includeUnreadableMaterials 用途 记录因格式、体积或读取失败而缺失的审核附件。
// 参数 docs、materials 分别为解析结果和本次备案的原始附件快照。
// 返回值 含未能读取附件的批次输入。
// batchReviewTimeout 用途 按单次请求期限和材料数估算整批审核期限。
// 参数 request 为单次模型请求期限，documents 为参与终审的材料数。
// 返回值 每份材料按三个请求估算并留两分钟余量，上限 30 分钟。
func batchReviewTimeout(request time.Duration, documents int) time.Duration {
	if documents < 1 {
		documents = 1
	}
	return min(30*time.Minute, request*time.Duration(3*documents+2))
}

func includeUnreadableMaterials(docs []filingaudit.Document, materials []Material) []filingaudit.Document {
	seen := make(map[string]bool, len(docs))
	for _, doc := range docs {
		seen[doc.AttachmentID] = true
	}
	for _, item := range materials {
		if !seen[item.ID] && (item.Kind == "filing_form" || item.Kind == "classification_report" ||
			item.Kind == filingpolicy.PackageKind || item.Kind == filingpolicy.DirectDocumentKind) {
			docs = append(docs, filingaudit.Document{
				AttachmentID: item.ID, FileName: item.FileName, Kind: item.Kind,
				UnreadableReason: "未取得可读取的原件正文",
			})
		}
	}
	return docs
}

// attachSemanticQuality 用途 在合规批次结果上附加独立的语义质量审核。
// 参数 ctx、result、docs 为调用上下文、待补结果的批次和本批原件。
// 返回值 无；质量审核失败不改变合规审核结论。
func (s *Service) attachSemanticQuality(ctx context.Context, result *filingaudit.BatchResult, docs []filingaudit.Document) {
	quality, ok := s.assessor.(interface {
		ReviewQuality(context.Context, []filingaudit.Document) (filingaudit.QualityReview, error)
	})
	if !ok {
		return
	}
	qualityCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	review, err := quality.ReviewQuality(qualityCtx, docs)
	if err != nil {
		slog.Warn("语义质量审核未完成", "err", err)
		result.Quality = &filingaudit.QualityReview{Status: "partial"}
		return
	}
	if review.Status == "" || review.Status == "disabled" {
		return
	}
	result.Quality = &review
}
