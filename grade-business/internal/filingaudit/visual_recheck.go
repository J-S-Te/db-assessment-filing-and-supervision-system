package filingaudit

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
)

const visualRecheckProtocol = "filing-topology-gap-recheck-v1"

var errVisualRecheckSent = errors.New("图像补审曾经派发，但未保存可复用回执")

// ErrVisualRecheckUnavailable 表示当前原件无法确认仍有唯一的已批准裁切。
var ErrVisualRecheckUnavailable = errors.New("图像补审范围已变化或无法确认")

// VisualRecheckTarget 保存监管端选中的原件及待核位置。
type VisualRecheckTarget struct {
	AttachmentID string `json:"attachmentId"`
	FileName     string `json:"fileName,omitempty"`
	ScopeID      string `json:"scopeId,omitempty"`
	Location     string `json:"location"`
}

// VisualRecheckResult 保存目标区域取得的完整图像证据及其同报告资产规则核对。
type VisualRecheckResult struct {
	Observation Evidence
	Assets      *Result
	Compared    bool
}

// MatchesGap 用途 核对用户选择是否与批次保存的批准拓扑图缺口完全一致。
// 参数 gap 为原批次公开的未覆盖范围。
// 返回值 具有相同附件、文件、分册和裁切位置的批准拓扑缺口时为真。
func (target VisualRecheckTarget) MatchesGap(gap CoverageGap) bool {
	return target.AttachmentID != "" && target.Location != "" &&
		(gap.VisualRecheck == "" || gap.VisualRecheck == "topology") &&
		gap.Reason == approvedImageCoverageReason && strings.Contains(gap.Location, " · assets 图像区域 (") &&
		target.AttachmentID == gap.AttachmentID && target.FileName == gap.FileName &&
		target.ScopeID == gap.ScopeID && target.Location == gap.Location
}

// matchesEvidence 用途 核对一条观察或待核记录是否属于当前补审指定的原件位置。
// 参数 ref 为已有证据或补审生成的观察。
// 返回值 确切匹配原件、分册和裁切位置时为真。
func (target VisualRecheckTarget) matchesEvidence(ref Evidence) bool {
	return target.AttachmentID == ref.AttachmentID && target.FileName == maskPersonalData(ref.FileName) &&
		target.ScopeID == ref.ScopeID && target.Location == maskPersonalData(ref.Location)
}

// RecheckVisualGap 用途 只重核冻结快照中的一个批准拓扑区域及相应的同报告资产图文。
// 参数 ctx、docs、unit 为执行上下文、已读取的目标附件和名录，target 为当前缺口，
// jobID、store 为补审批次标识及可保护外送的检查点。
// 返回值 完整观察及可独立核对的资产事项，局部线索继续待核。
func (d *DeepSeek) RecheckVisualGap(ctx context.Context, docs []Document, unit Unit,
	target VisualRecheckTarget, jobID string, store ReviewCheckpoints,
) (VisualRecheckResult, error) {
	if store == nil || jobID == "" {
		return VisualRecheckResult{}, ErrVisualRecheckUnavailable
	}
	doc, image, ok := approvedRecheckImage(docs, target)
	if !ok {
		return VisualRecheckResult{}, ErrVisualRecheckUnavailable
	}
	visualKey, cached, err := d.visualCheckpoint(ctx, store, doc, image, true)
	if err != nil {
		return VisualRecheckResult{}, err
	}
	scope, err := fingerprint(visualRecheckProtocol, jobID, visualKey)
	if err != nil {
		return VisualRecheckResult{}, err
	}
	ref, err := d.recheckTopologyObservation(ctx, doc, image, cached, visualKey, scope, store)
	if err != nil || !topologyImageObservation(ref) {
		return VisualRecheckResult{}, err
	}
	check, err := d.recheckTopologyAssets(ctx, doc, image, ref, unit, scope, store)
	return VisualRecheckResult{Observation: ref, Assets: check, Compared: check != nil &&
		slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
			return (finding.Kind == "checked" || finding.Kind == "defect") &&
				len(recheckedAssetEvidence(finding, ref)) != 0
		})}, err
}

// HasApprovedVisualRecheckTarget 用途 在旧批次未保存可补审类型时复核其原件中的批准裁切。
// 参数 docs、target 为已读取的附件和旧批次所选位置。
// 返回值 有且仅有一个实际获准的拓扑原图区域时为真。
func HasApprovedVisualRecheckTarget(docs []Document, target VisualRecheckTarget) bool {
	_, _, ok := approvedRecheckImage(docs, target)
	return ok
}

// approvedRecheckImage 用途 从原始附件而非请求参数确定当前获准外送的唯一区域。
// 参数 docs、target 为加载的原件和用户选择的缺口。
// 返回值 匹配的原件及已装载图像，找不到或有歧义时为假。
func approvedRecheckImage(docs []Document, target VisualRecheckTarget) (Document, Image, bool) {
	var foundDoc Document
	var foundImage Image
	found := false
	for _, doc := range docs {
		for _, image := range doc.Images {
			if !image.Approved || !isReportTopology(doc, image) || len(image.Data) == 0 ||
				!target.matchesEvidence(doc.evidenceAt(image.Location, "")) {
				continue
			}
			if found {
				return Document{}, Image{}, false
			}
			foundDoc, foundImage, found = doc, image, true
		}
	}
	return foundDoc, foundImage, found
}

// recheckTopologyObservation 用途 复用可信的当前图像观察或仅外送指定裁切。
// 参数 ctx、doc、image、cached 为本轮原件及已核回执，visualKey、scope、store 定位常规和补审检查点。
// 返回值 本区域的证据，无法确认已派发调用的结果时保留待核。
func (d *DeepSeek) recheckTopologyObservation(ctx context.Context, doc Document, image Image,
	cached *visualObservation, visualKey, scope string, store ReviewCheckpoints,
) (Evidence, error) {
	if cached != nil && cached.Status == topologyObserved {
		return imageObservationSource(doc, image, 0, *cached).Ref, nil
	}
	result, err := runVisualRecheckStage(ctx, store, scope, "image", func(ctx context.Context) (Result, error) {
		ctx = withUsageScope(withUsageImage(ctx, image, "topology-visual-recheck"), scope, "")
		observed, err := d.readVisualValue(ctx, image, store, topologyFormatRefocusPrompt)
		if err != nil {
			return Result{}, err
		}
		source := imageObservationSource(doc, image, 0, observed)
		return Result{RuleID: "assets", Status: "manual",
			TopologyStatus: observed.Status, Evidence: []Evidence{source.Ref}}, nil
	})
	if err != nil || result.TopologyStatus != topologyObserved || len(result.Evidence) != 1 {
		return Evidence{}, err
	}
	ref := result.Evidence[0]
	source := imageObservationSource(doc, image, 0, visualObservation{Status: topologyObserved, Value: ref.Quote})
	return ref, saveVisualObservation(ctx, store, visualKey, source, topologyFocusFinished)
}

// recheckTopologyAssets 用途 使用一张有效图像和同一报告原文重核资产图文。
// 参数 ctx、doc、image、ref、unit 为当前证据和名录，scope、store 为隔离的补审执行记录。
// 返回值 此区域独立的核验结果，正文缺证时保留原有规则结论。
func (d *DeepSeek) recheckTopologyAssets(ctx context.Context, doc Document, image Image, ref Evidence,
	unit Unit, scope string, store ReviewCheckpoints,
) (*Result, error) {
	texts := topologyAssetTextSources(doc, 0)
	if len(texts) == 0 {
		return nil, nil
	}
	source := imageObservationSource(doc, image, 0, visualObservation{Status: topologyObserved, Value: ref.Quote})
	sources := append(texts, *source)
	rule := Rule{ID: "assets", Title: "被测对象资产",
		Method: "仅核对当前报告及所给的一个拓扑裁切中的设备、连接和边界。只核对双方均可定位的内容。" +
			topologyAssetComparisonPrompt}
	result, err := runVisualRecheckStage(ctx, store, scope, "assets", func(ctx context.Context) (Result, error) {
		ctx = withUsageScope(ctx, scope, "topology-asset-recheck")
		ctx = context.WithValue(ctx, summaryStopAfterTimeoutKey, true)
		items, err := d.requestSummary(ctx, nil, sources, []Rule{rule}, nil, unit, nil)
		if err != nil || len(items) != 1 || !slices.ContainsFunc(items[0].Evidence, func(other Evidence) bool {
			return sameTopologyObservation(other, ref)
		}) {
			return Result{}, err
		}
		return items[0], nil
	})
	if err != nil || result.RuleID == "" {
		return nil, err
	}
	return &result, nil
}

// runVisualRecheckStage 用途 保存外送开始及结果，防止租约回收后重复发送同一补审阶段。
// 参数 ctx、store、scope、stage 为执行上下文及批次阶段，execute 只执行该阶段的模型请求。
// 返回值 已保存或本轮核验的结果，无法证明未发送时交给人工确认。
func runVisualRecheckStage(ctx context.Context, store ReviewCheckpoints, scope, stage string,
	execute func(context.Context) (Result, error),
) (Result, error) {
	key, err := fingerprint(visualRecheckProtocol, scope, stage)
	if err != nil {
		return Result{}, err
	}
	saved, hit, err := store.Load(ctx, key)
	if err != nil {
		return Result{}, err
	}
	if hit {
		if len(saved.Checks) == 1 {
			return saved.Checks[0], nil
		}
		return Result{}, errVisualRecheckSent
	}
	markSent := sync.OnceValue(func() error { return store.Save(ctx, key, BatchResult{}) })
	modelCtx := withModelBeforeSend(ctx, func() error {
		if err := store.BeforeRequest(ctx); err != nil {
			return err
		}
		return markSent()
	})
	result, err := execute(modelCtx)
	if err != nil {
		return Result{}, err
	}
	if err = store.Save(ctx, key, BatchResult{Checks: []Result{result}}); err != nil {
		return Result{}, err
	}
	return result, nil
}

// sameTopologyObservation 用途 核对两条证据是否指向同一处已确认的原图裁切。
// 参数 a、b 为补审与模型结果中的原图引用。
// 返回值 两者都是真实图像观察且原件与裁切相同为真。
func sameTopologyObservation(a, b Evidence) bool {
	return topologyImageObservation(a) && topologyImageObservation(b) && a.materialKey() == b.materialKey() &&
		a.Location == b.Location && a.VisualRegionID == b.VisualRegionID
}
