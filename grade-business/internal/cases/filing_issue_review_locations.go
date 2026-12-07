package cases

import (
	"context"
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
)

// issueReviewWordLines 用途 从同一备案的原附件按需恢复历史批次 Word 段落。
// 参数 ctx、id、doc 分别为审阅会话、备案标识和从批次快照确认的原件。
// 返回值 匹配当前快照的原段，文件或归属不可核实时为空。
func (s *Service) issueReviewWordLines(ctx context.Context, id string, doc filingaudit.Document) []filingaudit.Line {
	item, err := s.readAttachment(ctx, filing, id, doc.AttachmentID, "")
	if err != nil {
		return nil
	}
	isPackage := item.Kind == "filing_package"
	member, found := strings.CutPrefix(doc.FileName, item.FileName+" / ")
	if isPackage && !found || !isPackage && doc.FileName != item.FileName {
		return nil
	}
	file, err := openAttachment(s.attachmentDir, item.fileKey)
	if err != nil {
		return nil
	}
	defer file.Close()
	input, err := filingLayoutInput(file, item.Attachment, isPackage, member)
	if err != nil {
		return nil
	}
	doc.Lines, err = filingaudit.Parse(ctx, input.name, input, input.size, nil)
	if err != nil {
		return nil
	}
	if item.Kind != filingpolicy.DirectDocumentKind {
		return doc.Lines
	}
	raw := doc
	raw.Kind, raw.ScopeID = item.Kind, ""
	for _, section := range routeDirectAuditDocument(raw, 2) {
		if section.Kind == doc.Kind && section.ScopeID == doc.ScopeID {
			return section.Lines
		}
	}
	return nil
}

// issueReviewDocuments 用途 恢复历史批次能够确认的文件级导航。
// 参数 materials、reviews 分别为该批次保存的附件快照及逐件识别结果。
// 返回值 属于同批次的已确认主材料，不携带未经核验的段落信息。
func issueReviewDocuments(materials []filingpolicy.Material, reviews []filingaudit.MaterialReview) []filingaudit.Document {
	var docs []filingaudit.Document
	for _, item := range materials {
		if item.Kind == directAuditForm || item.Kind == directAuditReport {
			docs = append(docs, filingaudit.Document{AttachmentID: item.ID, FileName: item.FileName, Kind: item.Kind})
			continue
		}
		for _, review := range reviews {
			if review.AttachmentID != item.ID {
				continue
			}
			kind := review.ScopeID
			if item.Kind == "filing_package" && strings.HasPrefix(review.FileName, item.FileName+" / ") {
				kind = auditMaterialKind("", review.FileName)
			} else if review.FileName != item.FileName {
				continue
			}
			if kind == directAuditForm || kind == directAuditReport {
				docs = append(docs, filingaudit.Document{AttachmentID: item.ID, FileName: review.FileName,
					Kind: kind, ScopeID: review.ScopeID})
			}
		}
	}
	return docs
}
