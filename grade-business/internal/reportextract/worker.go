package reportextract

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"grade-business/internal/cases"
	"grade-business/internal/jobqueue"
)

const (
	workerInterval = 500 * time.Millisecond
	workerDBLimit  = 5 * time.Second
)

// Run 在应用生命周期内运行两个提取工作循环，限制同一服务内的解析并发。
// 参数 ctx 为应用生命周期和在途解析的取消信号。
// 返回值 无。
func (s *Service) Run(ctx context.Context) {
	jobqueue.Run(ctx, 2, workerInterval, s.runOne, func(err error) {
		slog.Warn("测评报告提取队列处理失败", "error_type", fmt.Sprintf("%T", err))
	})
}

// runOne 在有限租约内处理一份报告，关闭应用时由其他工作循环回收任务。
// 参数 ctx 为应用生命周期和解析取消信号。
// 返回值 数据库错误，正常完成、已记录解析失败或没有任务时返回空值。
func (s *Service) runOne(ctx context.Context) error {
	claimCtx, cancelClaim := context.WithTimeout(ctx, workerDBLimit)
	claim, err := s.claimJob(claimCtx)
	cancelClaim()
	if err != nil || claim.token == "" {
		return err
	}
	fields, parseErr := s.extractClaim(ctx, claim)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	finishCtx, cancel := context.WithTimeout(ctx, workerDBLimit)
	defer cancel()
	if parseErr == nil {
		err = s.completeJob(finishCtx, claim, fields)
		if !errors.Is(err, cases.ErrNotFound) {
			return err
		}
		parseErr = err
	}
	_, failure := describeError(parseErr)
	return s.failJob(finishCtx, claim, failure)
}

// extractClaim 打开已授权提交的原始报告附件，再按格式执行本地解析。
// 参数 ctx 为应用及 PDF 工具的取消上下文，claim 携带任务中的原始报告与附件绑定。
// 返回值 报告结构化字段，或归属、正文格式、工具与资源错误。
func (s *Service) extractClaim(ctx context.Context, claim jobClaim) ([]field, error) {
	file, source, err := s.cases.OpenReportSource(ctx, claim.report, claim.attachment)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if strings.EqualFold(filepath.Ext(source.FileName), ".pdf") {
		return extractPDF(ctx, file, source.Size)
	}
	return extractDOCX(file, source.Size)
}
