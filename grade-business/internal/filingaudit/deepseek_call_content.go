package filingaudit

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

const modelCallTextLimit = 256 << 10

var modelCallSecret = regexp.MustCompile(
	`(?i)\b(?:sk-[a-z0-9_-]{16,}|bearer[ \t]+[a-z0-9._~-]{12,})\b|` +
		`(?:(?:api[_-]?key|access[_-]?token|password|密码)["']?[ \t]*[:=][ \t]*["']?)[^"'\s,;}]{6,}|` +
		`data:[^,\s]{1,96};base64,[a-z0-9+/_=-]{20,}`,
)

// ModelCallContent 保存与单次实发对应的脱敏消息及模型最终正文。
type ModelCallContent struct {
	Request           []ModelCallMessage `json:"request,omitempty"`
	Response          string             `json:"response,omitempty"`
	ImagesOmitted     bool               `json:"imagesOmitted,omitempty"`
	RequestTruncated  bool               `json:"requestTruncated,omitempty"`
	ResponseTruncated bool               `json:"responseTruncated,omitempty"`
}

// ModelCallMessage 保存发给模型的文本消息及其角色，保留原顺序。
type ModelCallMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// captureModelCallRequest 用途 从本次实际发送的 JSON 保留可公开的文本片段。
// 参数 wire 为最终 HTTP 请求体，credential 为同次调用使用的密钥，仅供遮盖。
// 返回值 脱敏消息、图像省略和截取状态。
func captureModelCallRequest(wire []byte, credential string) *ModelCallContent {
	var input struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(wire, &input) != nil || len(input.Messages) == 0 {
		return nil
	}
	call := &ModelCallContent{}
	remaining := modelCallTextLimit
	for _, message := range input.Messages {
		parts, hasImages := modelCallTextParts(message.Content)
		call.ImagesOmitted = call.ImagesOmitted || hasImages
		for _, part := range parts {
			text, truncated := boundedModelCallText(part, credential, remaining)
			call.RequestTruncated = call.RequestTruncated || truncated
			if text != "" {
				call.Request = append(call.Request, ModelCallMessage{Role: message.Role, Text: text})
				remaining -= len(text)
			}
		}
	}
	return call
}

// modelCallTextParts 用途 提取文本消息，保持多模态消息内的文字顺序。
// 参数 content 为一个实际发送的聊天消息内容。
// 返回值 文字片段和是否包含图像。图像本体和地址不进入台账。
func modelCallTextParts(content json.RawMessage) ([]string, bool) {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return []string{text}, false
	}
	var parts []aiContent
	if json.Unmarshal(content, &parts) != nil {
		return nil, false
	}
	var texts []string
	var hasImages bool
	for _, part := range parts {
		if part.Type == "text" {
			texts = append(texts, part.Text)
		}
		hasImages = hasImages || part.Type == "image_url"
	}
	return texts, hasImages
}

// captureModelCallResponse 用途 保存供应商返回的正文，早于截断处理和业务证据核验。
// 参数 text 为实际回复正文，credential 为只用于遮盖的同次调用密钥。
// 返回值 无。无内容采集上下文时沿用既有用量记录。
func (usage *Usage) captureModelCallResponse(text, credential string) {
	if usage.Content != nil {
		usage.Content.Response, usage.Content.ResponseTruncated =
			boundedModelCallText(text, credential, modelCallTextLimit)
	}
}

// boundedModelCallText 用途 遮盖已有个人号码、常见凭据和内嵌图像后限制存储量。
// 参数 text、credential、limit 为待保存文本、可识别的当前密钥及剩余字节上限。
// 返回值 有效 UTF-8 文本和是否达到字节上限。
func boundedModelCallText(text, credential string, limit int) (string, bool) {
	if credential != "" {
		text = strings.ReplaceAll(text, credential, "【已脱敏】")
	}
	text = strings.ReplaceAll(text, "\x00", "�")
	text = maskPersonalData(modelCallSecret.ReplaceAllString(text, "【已脱敏】"))
	if len(text) <= limit {
		return text, false
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit], true
}
