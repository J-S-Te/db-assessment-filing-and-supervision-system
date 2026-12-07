package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var ocrTextRegion = regexp.MustCompile(`(?s)<｜ref｜>(.*?)<｜/ref｜>`)
var ocrMarkup = regexp.MustCompile(`(?s)<｜box｜>.*?<｜/box｜>|<｜[^｜]{1,60}｜>`)

const maxTopologyOCRResponse = 256 << 10
const originalImageTextProtocol = "approved-original-image-text-v1"

var imageTextVersionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// WithImageTextRecognizer 用途 配置可替换的单图文字识别实现，供图像识别分支按需调用。
// 参数 version 为用于调用计量和检查点隔离的稳定实现版本，例如 mineru-v1。
// recognize 为遵循上下文期限的识别函数，接收明确批准用于 OCR 的原始 PNG 或 JPEG 字节副本，返回纯文本。
// 返回值 配置后的客户端副本，或无客户端、版本无效或识别函数为空时的错误。
func (d *DeepSeek) WithImageTextRecognizer(version string,
	recognize func(context.Context, []byte) (string, error),
) (*DeepSeek, error) {
	if d == nil || recognize == nil || !imageTextVersionPattern.MatchString(version) {
		return nil, errors.New("图片文字识别需要已启用的预审客户端、有效版本和识别函数")
	}
	configured := *d
	configured.imageTextVersion = version
	configured.recognizeImageText = recognize
	return &configured, nil
}

// readTopologyOCR 用途 按用途选择已批准原图或视觉裁切图补读文字。
// 参数 ctx、image、store 为任务上下文、同一原件的图像输入和任务租约。
// 返回值 可归属到当前区域的文字线索，或固定的供应商错误与任务中断原因。
func (d *DeepSeek) readTopologyOCR(ctx context.Context, image Image, store ReviewCheckpoints) (string, error) {
	if !image.Approved || image.RuleID != "assets" {
		return "", nil
	}
	useOriginal := d.recognizeImageText != nil && len(image.originalOCRImage) != 0
	if useOriginal {
		image.Data = image.originalOCRImage
	}
	if len(image.Data) == 0 || len(image.Data) > maxVisionImageBytes ||
		!useOriginal && image.MIME != "image/png" {
		return "", nil
	}
	return d.stableTopologyOCR(withUsageImage(ctx, image, "topology-ocr"), store, image, useOriginal)
}

// executeTopologyOCR 用途 让默认和注入的文字识别共用并发、租约、预算和计量。
// 参数 ctx、data、store 为带输入摘要的任务、批准图片和可选租约，useOriginal 表示调用原图适配器。
// 返回值 可供人机复核的短文字及中断原因。
func (d *DeepSeek) executeTopologyOCR(ctx context.Context, data []byte, store ReviewCheckpoints,
	useOriginal bool,
) (string, error) {
	waited := time.Duration(0)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if d.provider == nil && store != nil {
		if err := store.BeforeRequest(ctx); err != nil {
			return "", err
		}
	}
	ctx, release, err := d.providerAdmit(withUsageStage(ctx, ObservingImages), store)
	if err != nil {
		return "", err
	}
	defer release()
	ctx, err = reserveModelRequest(ctx, 0)
	if err != nil {
		return "", err
	}
	model := "deepseek-ocr"
	if useOriginal {
		model = d.imageTextVersion
	}
	usage := Usage{Model: model, Stage: ObservingImages, Outcome: "transport_error"}
	started := time.Now()
	if observer, _ := ctx.Value(usageObserverKey).(func(context.Context, Usage)); observer != nil {
		usage.Trace = modelCallTrace(withUsageAttempt(ctx, nil, 1, "", waited), nil, ObservingImages, started)
		defer func() {
			usage.DurationMS = time.Since(started).Milliseconds()
			observer(ctx, usage)
		}()
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if !useOriginal {
		return d.requestDeepSeekTopologyOCR(callCtx, data, &usage)
	}
	text, err := d.readCustomTopologyText(callCtx, data, &usage)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return text, err
}

// readCustomTopologyText 用途 将接入实现返回的原始文字转换为有界的脱敏线索。
// 参数 ctx、data、usage 为识别期限、已获准的原始图片字节和本次调用记录。
// 返回值 经复核的短文字或固定错误。供应商的原始错误不进入审核记录。
func (d *DeepSeek) readCustomTopologyText(ctx context.Context, data []byte, usage *Usage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	text, err := d.recognizeImageText(ctx, bytes.Clone(data))
	if stopped := ctx.Err(); stopped != nil {
		err = stopped
	}
	if err != nil {
		return "", classifyModelIOError(err, usage, modelUnavailable)
	}
	if len(text) > maxTopologyOCRResponse || !utf8.ValidString(text) {
		usage.Outcome = "invalid_response"
		return "", modelInvalid
	}
	usage.Outcome = "success"
	return evidenceQuote(text), nil
}

// requestDeepSeekTopologyOCR 用途 用内置 DeepSeek 适配器提交同一张批准区域。
// 参数 ctx、png、usage 为调用期限、批准的 PNG 和本次用量记录。
// 返回值 已清理的可见标签或执行错误。
func (d *DeepSeek) requestDeepSeekTopologyOCR(ctx context.Context, png []byte, usage *Usage) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "topology.png")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(png); err != nil {
		return "", err
	}
	if err := form.WriteField("purpose", "text_recognition"); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	endpoint, err := url.Parse(d.endpoint)
	if err != nil {
		return "", err
	}
	endpoint.Path, endpoint.RawPath, endpoint.RawQuery = "/v1/tools/ocr", "", ""
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), &body)
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+d.key)
	request.Header.Set("Content-Type", form.FormDataContentType())
	if usage.Trace != nil {
		usage.Content = &ModelCallContent{ImagesOmitted: true}
		var sentAt func() int64
		request, sentAt = observeModelRequestWrite(request)
		defer func() {
			usage.Trace.RequestSentUnixMS = sentAt()
			if usage.Trace.RequestSentUnixMS == 0 && usage.HTTPStatus == 0 {
				usage.Content = nil
			}
		}()
	}
	return d.readTopologyOCRResponse(request, usage)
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
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxTopologyOCRResponse+1))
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
	if len(raw) > maxTopologyOCRResponse || json.Unmarshal(raw, &document) != nil ||
		document.PageCount != 1 || len(document.Pages) != 1 || document.Pages[0].Index != 0 {
		return "", modelInvalid
	}
	page := document.Pages[0]
	usage.captureModelCallResponse(page.Text, d.key)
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
