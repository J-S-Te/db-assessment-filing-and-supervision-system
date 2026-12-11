package aireview

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type reviewStageEvent struct {
	Stage string    `json:"stage"`
	At    time.Time `json:"occurredAt"`
}

type parserBatchProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

type reviewProgress struct {
	Events      []reviewStageEvent   `json:"events"`
	ObservedAt  time.Time            `json:"observedAt"`
	ParserBatch *parserBatchProgress `json:"parserBatch,omitempty"`
}

// readRunEvents 按持久化顺序读取已授权任务的有限阶段记录。
func (s *Service) readRunEvents(ctx context.Context, id string) ([]reviewStageEvent, error) {
	rows, err := s.db.Query(ctx, `SELECT stage,occurred_at FROM report_ai_review_events
		WHERE run_id=$1 ORDER BY id LIMIT 100`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []reviewStageEvent{}
	for rows.Next() {
		var item reviewStageEvent
		if err := rows.Scan(&item.Stage, &item.At); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// readReviewProgress 合并已持久化的阶段和当前解析批次，阶段间不推算任务百分比。
func (s *Service) readReviewProgress(ctx context.Context, job Job) (*reviewProgress, error) {
	events, err := s.readRunEvents(ctx, job.ID)
	if err != nil {
		return nil, err
	}
	value := &reviewProgress{Events: events, ObservedAt: time.Now().UTC()}
	if job.Status == "PARSING" && s.root != "" && validID(job.ID) {
		value.ParserBatch = readParserBatch(filepath.Join(s.root, job.ID, "parser.log"))
	}
	return value, nil
}

// readParserBatch 用途：从解析器的有界日志尾部提取最近一组完整批次计数。
// 参数：path 为服务创建且已获准读取的任务日志路径。
// 返回值：已验证的计数，日志尚未出现或没有有效回执时返回空值。
func readParserBatch(path string) *parserBatchProgress {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	const window = 8 << 10
	start := max(0, info.Size()-window)
	raw := make([]byte, info.Size()-start)
	n, err := file.ReadAt(raw, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	lines := bytes.Split(raw[:n], []byte{'\n'})
	first := 0
	if start > 0 {
		first = 1 // 日志窗口的首行可能只包含后半段。
	}
	for i := len(lines) - 2; i >= first; i-- {
		value, ok := strings.CutPrefix(string(lines[i]), "补全批次进度 ")
		if !ok {
			continue
		}
		doneText, totalText, ok := strings.Cut(value, "/")
		if !ok {
			continue
		}
		done, doneErr := strconv.Atoi(doneText)
		total, totalErr := strconv.Atoi(totalText)
		if doneErr == nil && totalErr == nil && total > 0 && 0 <= done && done <= total {
			return &parserBatchProgress{Done: done, Total: total}
		}
	}
	return nil
}
