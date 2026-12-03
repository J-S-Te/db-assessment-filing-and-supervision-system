package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var ocrTextRegion = regexp.MustCompile(`(?s)<｜ref｜>(.*?)<｜/ref｜>`)
var ocrMarkup = regexp.MustCompile(`(?s)<｜box｜>.*?<｜/box｜>|<｜[^｜]{1,60}｜>`)

// readTopologyOCR 用途为在 Vision 读不清标签时补读同一张已批准的脱敏裁切图。
// 参数 ctx、image、store 为任务上下文、已经脱敏的区域和任务租约。
// 返回值 可归属到当前区域的短文字，或固定的供应商错误与任务中断原因。
func (d *DeepSeek) readTopologyOCR(ctx context.Context, image Image, store ReviewCheckpoints) (string, error) {
	if !image.Approved || image.RuleID != "assets" || image.MIME != "image/png" ||
		len(image.Data) == 0 || len(image.Data) > maxVisionImageBytes {
		return "", nil
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "topology.png")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(image.Data); err != nil {
		return "", err
	}
	if err := form.WriteField("purpose", "text_recognition"); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	return d.requestTopologyOCR(withUsageImage(ctx, image, "topology-ocr"),
		&body, form.FormDataContentType(), store)
}

// requestTopologyOCR 用途为向同一 DeepSeek 服务提交一次有界补识别请求并记录耗时。
// 参数 ctx、body、contentType、store 为任务、已构造表单、媒体类型和租约。
// 返回值 已清理的可见标签或固定执行错误。
func (d *DeepSeek) requestTopologyOCR(ctx context.Context, body io.Reader, contentType string, store ReviewCheckpoints) (string, error) {
	endpoint, err := url.Parse(d.endpoint)
	if err != nil {
		return "", err
	}
	endpoint.Path, endpoint.RawPath, endpoint.RawQuery = "/v1/tools/ocr", "", ""
	waiting := time.Now()
	select {
	case d.slots <- struct{}{}:
		defer func() { <-d.slots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	waited := time.Since(waiting)
	if store != nil {
		if err := store.BeforeRequest(ctx); err != nil {
			return "", err
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint.String(), body)
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+d.key)
	request.Header.Set("Content-Type", contentType)
	ctx, err = reserveModelRequest(ctx, 0)
	if err != nil {
		return "", err
	}
	usage := Usage{Model: "deepseek-ocr", Stage: ObservingImages, Outcome: "transport_error"}
	started := time.Now()
	if observer, _ := ctx.Value(usageObserverKey).(func(context.Context, Usage)); observer != nil {
		usage.Trace = modelCallTrace(withUsageAttempt(ctx, nil, 1, "", waited), nil, ObservingImages, started)
		defer func() {
			usage.DurationMS = time.Since(started).Milliseconds()
			observer(ctx, usage)
		}()
	}
	return d.readTopologyOCRResponse(request, &usage)
}

// readTopologyOCRResponse 用途为验证补识别的单图结果并丢弃原始版面标记。
// 参数 request、usage 为实际请求和本次用量记录。
// 返回值 有界且脱敏的图像标签或供应商错误。
func (d *DeepSeek) readTopologyOCRResponse(request *http.Request, usage *Usage) (string, error) {
	response, err := d.client.Do(request)
	if err != nil {
		return "", classifyModelIOError(err, usage, modelUnavailable)
	}
	defer response.Body.Close()
	usage.HTTPStatus = response.StatusCode
	if response.StatusCode != http.StatusOK {
		usage.Outcome = "http_error"
		return "", modelUnavailable
	}
	const maxResponse = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil {
		return "", classifyModelIOError(err, usage, modelInvalid)
	}
	var document struct {
		PageCount int `json:"page_count"`
		Pages     []struct {
			Index        int    `json:"index"`
			Text         string `json:"text"`
			FinishReason string `json:"finish_reason"`
		} `json:"pages"`
	}
	usage.Outcome = "invalid_response"
	if len(raw) > maxResponse || json.Unmarshal(raw, &document) != nil ||
		document.PageCount != 1 || len(document.Pages) != 1 || document.Pages[0].Index != 0 {
		return "", modelInvalid
	}
	page := document.Pages[0]
	if page.FinishReason != "stop" && page.FinishReason != "length" {
		return "", modelInvalid
	}
	usage.Outcome, usage.FinishReason = "success", page.FinishReason
	return topologyOCRLabels(page.Text), nil
}

// topologyOCRLabels 用途为提取实际识别的标签，限制进入终审的摘录长度。
// 参数 raw 为提供方返回的图像文字及可能出现的版面标记。
// 返回值 紧凑、脱敏的标签文字，不含坐标标记。
func topologyOCRLabels(raw string) string {
	matches := ocrTextRegion.FindAllStringSubmatch(raw, 16)
	if len(matches) > 0 {
		var labels []string
		for _, match := range matches {
			labels = append(labels, match[1])
		}
		raw = strings.Join(labels, "、")
	}
	return evidenceQuote(ocrMarkup.ReplaceAllString(raw, " "))
}
