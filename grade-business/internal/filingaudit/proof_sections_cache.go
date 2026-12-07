package filingaudit

import (
	"slices"
	"sync"
)

// proofSections 在单次请求或同一材料快照内缓存分节、脱敏行、字段出处及派生的逐行扫描结果。
// 参数 doc 为创建该缓存时的材料视图；各结果由首次访问计算，读取方只读。
type proofSections struct {
	sectionOnce  sync.Once
	sections     []string
	maskedOnce   sync.Once
	masked       []string
	refsOnce     sync.Once
	refs         []filingSourceReference
	fieldsOnce   sync.Once
	fields       map[string][]value
	entriesOnce  sync.Once
	entries      entries
	levelsOnce   sync.Once
	levels       map[int]bool
	businessOnce sync.Once
	business     []businessPassage
	numbersOnce  sync.Once
	numbers      []string
	doc          Document
}

// load 用途 按需计算并返回分节结果。
func (cached *proofSections) load() []string {
	if cached == nil {
		return nil
	}
	cached.sectionOnce.Do(func() { cached.sections = proofSourceSections(cached.doc) })
	return cached.sections
}

// loadMasked 用途 按需计算并返回同一材料的脱敏行。
func (cached *proofSections) loadMasked() []string {
	if cached == nil {
		return nil
	}
	cached.maskedOnce.Do(func() { cached.masked = maskedLineTexts(cached.doc.Lines) })
	return cached.masked
}

// loadRefs 用途 按需计算并返回同一材料的字段出处，避免每个规则组重复扫描原件。
func (cached *proofSections) loadRefs() []filingSourceReference {
	if cached == nil {
		return nil
	}
	cached.refsOnce.Do(func() { cached.refs = filingSourceReferences(cached.doc) })
	return cached.refs
}

// loadFields 用途 按需计算并返回同一材料的字段视图，供审核计划复用。
func (cached *proofSections) loadFields() map[string][]value {
	if cached == nil {
		return nil
	}
	cached.fieldsOnce.Do(func() { cached.fields = protectionFieldsWithFilingChecks(cached.doc, nil) })
	return cached.fields
}

// loadEntries 用途 按需计算并返回同一材料的标签字段索引，供回执核验复用。
func (cached *proofSections) loadEntries() entries {
	if cached == nil {
		return nil
	}
	cached.entriesOnce.Do(func() { cached.entries = collect([]Document{cached.doc}) })
	return cached.entries
}

// loadReportLevels 用途 按需计算报告中的等级行位置，避免每个规则组重复扫描。
func (cached *proofSections) loadReportLevels() map[int]bool {
	if cached == nil {
		return nil
	}
	cached.levelsOnce.Do(func() { cached.levels = reportLevelLines(cached.doc) })
	return cached.levels
}

// loadBusinessPassages 用途 按需提取业务描述段落，避免每个规则组重复扫描。
func (cached *proofSections) loadBusinessPassages() []businessPassage {
	if cached == nil {
		return nil
	}
	cached.businessOnce.Do(func() { cached.business = businessPassages(cached.doc) })
	return cached.business
}

// loadPlatformNumbers 用途 按需提取本机平台编号，避免每个规则组重复扫描。
func (cached *proofSections) loadPlatformNumbers() []string {
	if cached == nil {
		return nil
	}
	cached.numbersOnce.Do(func() { cached.numbers = documentPlatformNumbers(cached.doc) })
	return cached.numbers
}

// cloneProtectionFields 用途 返回可安全修改的字段视图副本，避免调用方改动共享缓存。
func cloneProtectionFields(fields map[string][]value) map[string][]value {
	if fields == nil {
		return nil
	}
	cloned := make(map[string][]value, len(fields))
	for key, values := range fields {
		cloned[key] = slices.Clone(values)
	}
	return cloned
}

// collectedFields 用途 优先复用缓存的标签字段索引，未绑定时保持原计算路径。
// 参数 doc 为当前材料视图。
// 返回值 按材料类别分组的标签字段索引，读取方只读。
func collectedFields(doc Document) entries {
	if doc.proof != nil {
		return doc.proof.loadEntries()
	}
	return collect([]Document{doc})
}

// proofSectionsFor 用途 优先复用已缓存的分节，未绑定时保持原计算路径。
func proofSectionsFor(doc Document) []string {
	if doc.proof != nil {
		return doc.proof.load()
	}
	return proofSourceSections(doc)
}

// maskedLinesFor 用途 优先复用已缓存的脱敏行，未绑定时保持原计算路径。
func maskedLinesFor(doc Document) []string {
	if doc.proof != nil {
		return doc.proof.loadMasked()
	}
	return maskedLineTexts(doc.Lines)
}
