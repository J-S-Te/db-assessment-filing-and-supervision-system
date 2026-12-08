package filingaudit

import (
	"iter"
	"maps"
	"slices"
	"strings"
)

const ambiguousObjectOwner = "\x00"
const crossObjectReviewNote = "引用包含其他定级对象材料或对象归属无法确认，已转人工复核。"

type objectEvidenceIndex struct {
	byMaterial   map[materialKey]string
	byAttachment map[string]string
	byName       map[string]string
}

type documentAuditObject struct{ id, name string }

// materialObjectKeys 用途 按附件、成员和合订范围索引已识别的对象。
// 参数 docs 为同版本批次已经解析的原件。
// 返回值 对象索引，同附件有多对象时禁用仅附件标识的回退。
func materialObjectKeys(docs []Document) objectEvidenceIndex {
	keys := objectEvidenceIndex{byMaterial: make(map[materialKey]string, len(docs)),
		byAttachment: make(map[string]string, len(docs)), byName: make(map[string]string, len(docs))}
	objects := make([]documentAuditObject, len(docs))
	for i, doc := range docs {
		object := documentObjectIdentity(doc)
		objects[i] = object
		addObjectName(keys.byName, object)
	}
	paired := make(map[materialKey]string)
	pairedNames := make(map[string]string)
	for _, object := range semanticObjects(docs) {
		if len(object.documents) != 2 || !semanticSameNamedUnit(object.documents[0], object.documents[1]) {
			continue
		}
		for _, doc := range object.documents {
			paired[doc.materialKey()] = object.id
		}
		name, _ := uniqueSemanticCoreValue(object.documents[0], coreObjectNames(object.documents[0]), comparable)
		addObjectName(pairedNames, documentAuditObject{id: object.id, name: name})
	}
	for i, doc := range docs {
		owner := paired[doc.materialKey()]
		if owner == "" {
			owner = canonicalObjectOwner(objects[i].id, keys.byName)
		}
		keys.add(doc.materialKey(), owner)
	}
	for name, owner := range pairedNames {
		keys.byName[name] = owner
	}
	return keys
}

// addObjectName 用途 记录对象名称与唯一对象标识的对应关系。
// 参数 names 为同批名称索引，object 为已从原件读取的对象身份。
// 返回值 无，同一名称有冲突时标为不可推断。
func addObjectName(names map[string]string, object documentAuditObject) {
	if object.name == "" || object.id == "" {
		return
	}
	old := names[object.name]
	switch {
	case old == "" || old == object.name:
		names[object.name] = object.id
	case object.id != object.name && old != object.id:
		names[object.name] = ambiguousObjectOwner
	}
}

// canonicalObjectOwner 用途 用同名唯一编号统一有编号和仅有名称的同对象来源。
// 参数 owner 为直接读取的身份，names 为同批名称索引。
// 返回值 可以唯一对应的正式身份，或原身份、歧义标记。
func canonicalObjectOwner(owner string, names map[string]string) string {
	if matched := names[owner]; matched != "" {
		return matched
	}
	return owner
}

// add 用途 登记来源归属并记录同一附件中的不同对象。
// 参数 key 为原件范围，owner 为从该范围读取的对象标识。
// 返回值 无。
func (keys objectEvidenceIndex) add(key materialKey, owner string) {
	if key.attachmentID == "" || isGlobalObjectID(owner) {
		return
	}
	if old, exists := keys.byMaterial[key]; exists && old != owner {
		if old != "" && owner != "" {
			owner = ambiguousObjectOwner
		}
		if owner == "" {
			owner = old
		}
	}
	keys.byMaterial[key] = owner
	if old, exists := keys.byAttachment[key.attachmentID]; exists && old != owner {
		owner = ambiguousObjectOwner
	}
	keys.byAttachment[key.attachmentID] = owner
}

// evidenceOwner 用途 读取已核验引文的对象归属，优先使用完整材料范围。
// 参数 ref 为已绑定原件的引文。
// 返回值 对象标识、公共标识、存在歧义的标记或空值。
func (keys objectEvidenceIndex) evidenceOwner(ref Evidence) string {
	if globalPublicEvidence(ref) {
		return "GLOBAL"
	}
	if owner, ok := keys.byMaterial[ref.materialKey()]; ok {
		if owner == "" && keys.byAttachment[ref.AttachmentID] == ambiguousObjectOwner {
			return ambiguousObjectOwner
		}
		return owner
	}
	owner, known := keys.byAttachment[ref.AttachmentID]
	if known && (ref.ScopeID != "" || strings.Contains(ref.FileName, " / ")) {
		return ambiguousObjectOwner
	}
	return owner
}

// objectKeyForSubject 用途 把发现的对象标识匹配到本批唯一对象。
// 参数 subject 为返回的对象说明，owners 和 names 为已核的对象键和名称索引。
// 返回值 唯一匹配的对象键，缺失或歧义时为空。
func objectKeyForSubject(subject string, owners iter.Seq[string], names map[string]string) string {
	text := comparable(subject)
	if text == "" {
		return ""
	}
	match := ""
	conflict := false
	for owner := range owners {
		if owner == "" || owner == ambiguousObjectOwner || isGlobalObjectID(owner) {
			continue
		}
		if text == owner {
			return owner
		}
		if !strings.Contains(text, owner) && !strings.Contains(owner, text) {
			continue
		}
		conflict = conflict || match != "" && match != owner
		match = owner
	}
	if owner := names[text]; owner != "" {
		if owner == ambiguousObjectOwner {
			return ""
		}
		return owner
	}
	if conflict {
		return ""
	}
	return match
}

// filterObjectReferences 用途 在有越对象或歧义出处时移除不能支持当前对象的证据。
// 参数 refs 为待核对引用，ownerOf 读取单条来源归属，subject 为已匹配的目标对象，rejectMixed 表示未知主体是否拦截混合归属。
// 返回值 可保留引用和是否发生对象范围冲突。
func filterObjectReferences[T any](refs []T, ownerOf func(T) string, subject string, rejectMixed bool) ([]T, bool) {
	first := subject
	for _, ref := range refs {
		owner := ownerOf(ref)
		switch {
		case owner == "" || isGlobalObjectID(owner):
			continue
		case subject == "" && !rejectMixed:
			return refs, false
		case owner == ambiguousObjectOwner || first != "" && first != owner:
			kept := make([]T, 0, len(refs)-1)
			for _, candidate := range refs {
				key := ownerOf(candidate)
				if isGlobalObjectID(key) || subject != "" && (key == subject || key == "") {
					kept = append(kept, candidate)
				}
			}
			return kept, true
		default:
			first = owner
		}
	}
	return refs, false
}

// guardObjectFindings 用途 在终审发布链中限制结构化发现引用到自身对象范围。
// 参数 checks 为本批规则结论，docs 为原件，strict 为是否拦截未知主体的混合引文。
// 返回值 无，越界发现转为待核并保留可信原文。
func guardObjectFindings(checks []Result, docs []Document, strict bool) {
	keys := materialObjectKeys(docs)
	for i := range checks {
		for j := range checks[i].findings {
			finding := &checks[i].findings[j]
			if finding.Field == crossDataFlowKey && finding.Source == "local_rules" && finding.Kind == "cross_defect" {
				if _, ok := batchLocalFlowAnchors(finding.Subject, finding.Evidence, docs); ok {
					continue
				}
			}
			subject := objectKeyForSubject(finding.Subject, maps.Values(keys.byMaterial), keys.byName)
			keep, crossing := filterObjectReferences(finding.Evidence, keys.evidenceOwner, subject,
				strict || strings.TrimSpace(finding.Subject) == "")
			if crossing {
				finding.Kind, finding.Evidence = "pending", keep
				finding.Text = objectReviewMessage(finding.Text, crossObjectReviewNote)
			}
		}
		reconcileRejectedObjectSummary(&checks[i])
	}
}

// reconcileRejectedObjectSummary 用途 防止唯一的规则结论在对应的串台发现降级后继续显示通过或缺陷。
// 参数 check 为包含独立发现的模型规则结果。
// 返回值 无，独立缺陷或其他事项仍随原结果保留。
func reconcileRejectedObjectSummary(check *Result) {
	if check.Status != "fail" && check.Status != "pass" {
		return
	}
	lines := protectionMessageLines(check.Message)
	if len(lines) != 1 || slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Kind == "defect" || finding.Kind == "cross_defect"
	}) {
		return
	}
	for _, finding := range check.findings {
		original, rejected := strings.CutSuffix(finding.Text, "；"+crossObjectReviewNote)
		if rejected && auditIssueTextKey(original) == auditIssueTextKey(lines[0]) {
			check.Status, check.Message, check.Evidence = "manual", finding.Text, finding.Evidence
			return
		}
	}
}

// enforceObjectScopedFindings 用途 为兼容的中间发现检查校验有已知对象或缺省主体的证据。
// 参数 checks 为中间结论，docs 为同批原件。
// 返回值 无，识别出的串台转待核。
func enforceObjectScopedFindings(checks []Result, docs []Document) {
	guardObjectFindings(checks, docs, false)
}

// documentObjectID 用途 读取材料的定级对象编号，缺失时以对象名称作为来源标识。
// 参数 doc 为已解析且具备原件范围的材料。
// 返回值 规范化对象键，无法识别时为空。
func documentObjectID(doc Document) string {
	return documentObjectIdentity(doc).id
}

// documentObjectIdentity 用途 从同一原件范围读取对象编号和无歧义的对象名称。
// 参数 doc 为已解析且带范围标记的原件。
// 返回值 对象身份，编号缺失时以唯一名称作为键。
func documentObjectIdentity(doc Document) documentAuditObject {
	fields := doc.proof.loadFields()
	if fields == nil {
		fields = reportedLevelFields(doc)
	}
	var object documentAuditObject
	for _, value := range fields["system"] {
		name := comparable(value.text)
		if name == "" {
			continue
		}
		if object.name != "" && object.name != name {
			object.name = ""
			break
		}
		object.name = name
	}
	object.id = object.name
	if values := fields["object"]; len(values) != 0 {
		if key := comparable(values[0].text); key != "" {
			object.id = key
		}
	}
	return object
}

// scopeEvidenceByObject 用途 兼容地按已知对象过滤已经核验、或由规则补入的原文。
// 参数 subject 为发现主体，evidence 为已核验引文，index 为请求来源索引。
// 返回值 仍可用的引文及是否丢弃了越界引用。
func scopeEvidenceByObject(subject string, evidence []Evidence, index map[string]preparedSource) ([]Evidence, bool) {
	keys := objectEvidenceIndex{byMaterial: make(map[materialKey]string), byAttachment: make(map[string]string)}
	for _, source := range index {
		keys.add(source.Ref.materialKey(), source.Prompt.ObjectID)
	}
	target := objectKeyForSubject(subject, maps.Values(keys.byMaterial), nil)
	return filterObjectReferences(evidence, keys.evidenceOwner, target, false)
}

// guardObjectIssues 用途 在问题发布时拦截串台证据并标注需要复核的事项。
// 参数 issues 为本次生成的问题，docs 为同版本原件，strict 为是否拒绝未知主体的混合引文。
// 返回值 合法证据已保留、越界问题已降级的问题列表。
func guardObjectIssues(issues []Issue, docs []Document, strict bool) []Issue {
	keys := materialObjectKeys(docs)
	for i := range issues {
		issue := &issues[i]
		if issue.Field == crossDataFlowKey && issue.Source == "local_rules" && issue.Kind == "cross_defect" {
			if _, ok := batchLocalFlowAnchors(issue.Subject, issue.Evidence, docs); ok {
				continue
			}
		}
		subject := objectKeyForSubject(issue.Subject, maps.Values(keys.byMaterial), keys.byName)
		keep, crossing := filterObjectReferences(issue.Evidence, keys.evidenceOwner, subject,
			strict || strings.TrimSpace(issue.Subject) == "")
		if crossing {
			issue.Kind, issue.Status, issue.Evidence = "pending", "pending", keep
			issue.Message = objectReviewMessage(issue.Message, crossObjectReviewNote)
		}
		if strict && len(issue.ReviewLocations) != 0 {
			if crossing && subject == "" {
				// 复核入口也不能把已拒绝的对象证据带回问题卡。
				issue.ReviewLocations = nil
			} else if subject != "" {
				issue.ReviewLocations, _ = filterObjectReferences(issue.ReviewLocations,
					func(ref IssueReviewLocation) string { return keys.evidenceOwner(ref.Evidence) }, subject, true)
			}
		}
	}
	return issues
}

// enforceObjectScopedIssues 用途 为兼容的中间问题检查保留未能匹配的旧主体说明。
// 参数 issues 为中间问题，docs 为同批材料。
// 返回值 已降级可识别越界问题的列表。
func enforceObjectScopedIssues(issues []Issue, docs []Document) []Issue {
	return guardObjectIssues(issues, docs, false)
}

// objectReviewMessage 用途 在保留原发现内容时补充一次对象歧义说明。
// 参数 message 为原说明，reason 为应追加的具体原因。
// 返回值 带复核原因的说明。
func objectReviewMessage(message, reason string) string {
	if strings.Contains(message, reason) {
		return message
	}
	return strings.TrimRight(strings.TrimSpace(message), "。") + "；" + reason
}
