package filingaudit

import (
	"maps"
	"strings"
)

// globalPublicFields 是可跨对象共享的公共单位信息字段。
var globalPublicFields = []string{"单位名称", "统一社会信用代码", "行政区划", "隶属关系", "单位类型", "行业类别"}

// globalPublicSource 用途 判断来源是否仅在陈述可共享的公共单位字段。
// 参数 source 为根据原件构建的模型来源。
// 返回值 可标注为 GLOBAL 时为真。
func globalPublicSource(source preparedSource) bool {
	return globalPublicText(source.Prompt.Text)
}

// globalPublicEvidence 用途 识别可共享的公共单位引文，单独的定位说明不构成公共事实。
// 参数 ref 为已定位的原件引文。
// 返回值 引文仅陈述公共字段时为真。
func globalPublicEvidence(ref Evidence) bool {
	return globalPublicText(ref.Quote)
}

// globalPublicText 用途 匹配独立公共字段，只提及单位字段的对象专属段落不能跨对象共享。
// 参数 raw 为已取证的来源文本或原文摘录。
// 返回值 明确匹配公开字段标签及实填内容时为真。
func globalPublicText(raw string) bool {
	raw = strings.TrimSpace(raw)
	if strings.ContainsAny(raw, "；;。，,\r\n") {
		return false
	}
	for _, field := range globalPublicFields {
		value, ok := strings.CutPrefix(strings.TrimLeft(raw, "0123456789０１２３４５６７８９ ．.、"), field)
		if !ok {
			continue
		}
		clean := strings.TrimSpace(value)
		if after := strings.TrimLeft(clean, "：:"); after != clean || clean != value {
			return strings.TrimSpace(after) != ""
		}
	}
	return false
}

// markSourceObjectID 用途 为模型来源写入对象标识，公共单位字段统一标记。
// 参数 source 为待标记的已定位来源，objectID 为服务端解析出的对象。
// 返回值 无，无法解析对象时沿用原来源。
func markSourceObjectID(source *preparedSource, objectID string) {
	if objectID == "" {
		return
	}
	if globalPublicSource(*source) {
		source.Prompt.ObjectID = "GLOBAL"
		return
	}
	source.Prompt.ObjectID = objectID
}

// isGlobalObjectID 用途 判断对象标识是否为公共 GLOBAL。
// 参数 id 为请求内的对象标识。
// 返回值 标识公共事实时为真。
func isGlobalObjectID(id string) bool {
	return strings.EqualFold(strings.TrimSpace(id), "GLOBAL")
}

// filterCitationsByObject 用途 按已知主体过滤引文，兼容旧来源直接检查。
// 参数 subject 为发现的对象说明，citations 为引用列表，index 为原文索引。
// 返回值 可保留的引文，以及是否发现外部对象引文。
func filterCitationsByObject(subject string, citations []aiCitation, index map[string]preparedSource) ([]aiCitation, bool) {
	return filterObjectCitations(subject, citations, index, false)
}

// filterReviewObjectCitations 用途 对本次审核的模型回包执行严格对象校验。
// 参数 subject 为发现的主体说明，citations 为回包引文，index 为服务端来源索引。
// 返回值 可用于复核的引文，以及是否存在需要降级的归属冲突。
func filterReviewObjectCitations(subject string, citations []aiCitation, index map[string]preparedSource) ([]aiCitation, bool) {
	return filterObjectCitations(subject, citations, index, true)
}

// filterObjectCitations 用途 将请求中的来源标识还原为本机识别的对象键，再过滤不相符引用。
// 参数 subject、citations、index 为待核发现和原文索引，strict 表示是否启用本机归属及混合对象门禁。
// 返回值 仍可用的引用与越界标记。
func filterObjectCitations(subject string, citations []aiCitation, index map[string]preparedSource, strict bool) ([]aiCitation, bool) {
	owners := make(map[string]string, len(index))
	materialOwners := make(map[*proofSections]documentAuditObject)
	names := make(map[string]string)
	for id, source := range index {
		owner := source.Prompt.ObjectID
		if strict && source.proof != nil && source.proof.doc.materialKey() == source.Ref.materialKey() {
			object, known := materialOwners[source.proof]
			if !known {
				object = documentObjectIdentity(source.proof.doc)
				materialOwners[source.proof] = object
				addObjectName(names, object)
			}
			if owner == "" {
				owner = object.id
			}
			if owner != "" && globalPublicSource(source) {
				owner = "GLOBAL"
			}
		}
		if owner != "" {
			owners[id] = owner
		}
	}
	for id, owner := range owners {
		owners[id] = canonicalObjectOwner(owner, names)
	}
	if strict {
		associateUnidentifiedSourceScopes(index, owners)
	}
	target := objectKeyForSubject(subject, maps.Values(owners), names)
	return filterObjectReferences(citations, func(ref aiCitation) string {
		return owners[ref.SourceID]
	}, target, strict)
}

// associateUnidentifiedSourceScopes 用途 补齐请求内可唯一确认的原件范围，隔离同附件中未识别的来源。
// 参数 index 为实际送审来源，owners 为已经由本机确认的来源归属。
// 返回值 无，按完整原件范围补全或标记为歧义来源。
func associateUnidentifiedSourceScopes(index map[string]preparedSource, owners map[string]string) {
	keys := objectEvidenceIndex{byMaterial: make(map[materialKey]string), byAttachment: make(map[string]string)}
	for id, owner := range owners {
		keys.add(index[id].Ref.materialKey(), owner)
	}
	for id, source := range index {
		if owners[id] == "" {
			owners[id] = keys.evidenceOwner(source.Ref)
		}
	}
}
