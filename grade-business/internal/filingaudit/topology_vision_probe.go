package filingaudit

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

//go:embed testdata/synthetic-topology-vision.png
var syntheticTopologyVision []byte

// VerifySyntheticTopologyVision 用途 在部署机以只包含合成数据的图文验证真实备案视觉通道。
// 参数 ctx 为手动验收的执行上下文。
// 返回值 读出只在图中出现的设备编号且通过图文引文验收时为空，否则为失败原因。
func (d *DeepSeek) VerifySyntheticTopologyVision(ctx context.Context) error {
	if reason := d.VisionDiagnostic(); reason != "" {
		return errors.New(reason)
	}
	if !d.TargetVisionEnabled() {
		return errors.New("备案拓扑视觉微任务未启用")
	}
	ctx, cancel := context.WithTimeout(WithTargetImageAuthorization(ctx), 30*time.Second)
	defer cancel()
	outcome, err := d.runTargetVision(ctx, syntheticTopologyVisionJob(), nil)
	if err != nil {
		return err
	}
	var deviceRead, paired bool
	for _, check := range append(outcome.details, outcome.AuditSubcheck) {
		var hasImage bool
		for _, ref := range check.Evidence {
			if ref.Kind == "image" {
				hasImage = true
				deviceRead = deviceRead || strings.Contains(strings.ToUpper(ref.Quote), "FW-8264")
			}
		}
		hasText := slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.Kind == "" && ref.Location != "" && ref.Quote != ""
		})
		paired = paired || check.Status == "checked" && hasImage && hasText
	}
	if deviceRead && paired {
		return nil
	}
	return fmt.Errorf("合成拓扑未获得带图中设备编号和 R02 原文的核验回执：%s",
		firstNonEmpty(outcome.failure, "缺少图文双边依据"))
}

// syntheticTopologyVisionJob 用途 构造不用业务数据库和真实附件的验收任务。
// 参数 无。
// 返回值 合成拓扑图片及同报告 R02 原文，设备编号仅存在于图片中。
func syntheticTopologyVisionJob() targetVisionJob {
	doc := Document{Kind: report, AttachmentID: "synthetic-topology", FileName: "合成定级报告.docx"}
	image := Image{RuleID: "assets", Topology: true, Location: "第 5 段 · 内嵌图像 synthetic.png",
		MIME: "image/png", Data: syntheticTopologyVision}
	job := targetVisionJob{doc: doc, image: image}
	for i, text := range []string{
		"系统划分为业务区和安全管理区两个安全域。",
		"核心交换机与边界防火墙相连，边界防火墙连接安全管理服务器。",
		"边界防火墙隔离业务区和安全管理区。",
		"业务服务器和核心交换机部署在业务区，安全管理服务器部署在安全管理区。",
	} {
		location := fmt.Sprintf("第 %d 段", i+1)
		doc.Lines = append(doc.Lines, Line{Location: location, Text: text})
		job.sources = append(job.sources, preparedSource{
			Prompt: promptSource{ID: fmt.Sprintf("R02-%d", i+1), Text: text, Location: location,
				Metadata: &sourceMetadata{DocType: report, SectionCode: "R02"}},
			Ref: doc.evidenceAt(location, text),
		})
	}
	job.doc = doc
	return job
}
