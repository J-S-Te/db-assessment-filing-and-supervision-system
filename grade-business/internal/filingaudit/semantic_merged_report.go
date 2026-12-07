package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var mergedReportFacts = map[string]*regexp.Regexp{
	"report_data_system_scope": regexp.MustCompile(
		`(?:系统(?:主要)?(?:承载|处理|产生)(?:的)?(?:业务)?数据(?:主要)?(?:包括|包含|分为)[：:]?[^。；;
]{2,120}|(?:所有|全部|上述)数据仅(?:由|供|在)?(?:本|该)系统(?:自身|本身)?(?:处理|使用|存储))`),
	"report_data_categories": regexp.MustCompile(
		`(?:承载的数据|处理的数据|业务数据)(?:主要)?(?:包括|包含|分为)[：:]?[^。；;\n]{2,120}`),
	"report_data_classification": regexp.MustCompile(
		`[^。；;\n，,]{2,100}(?:均为|均属于|均划分为)(?:一般数据|重要数据|核心数据)`),
	"report_data_exchange": regexp.MustCompile(
		`(?:所有数据|全部数据|上述数据)仅[^。；;\n]{2,28}(?:自身|本身)使用[，,](?:与|同)(?:其他|其它)系统(?:不存在|无)数据(?:交换|流转)(?:情况)?`),
}

// mergedReportReceipt 用途 补齐通过原句可确定、但被模型漏掉的合写报告字段回执。
// 参数 spec、job 为当前检查点和本轮已冻结的同对象来源。
// 返回值 精确可定位的报告自身事实。独立的跨文件或证书判断不参与复用。
func mergedReportReceipt(spec checkpointRegistration, job semanticJob) (Result, bool) {
	if spec.CheckpointID == "report_data_storage_location" {
		refs := mergedReportStorage(spec, job)
		if len(refs) != 0 {
			return Result{RuleID: spec.RuleID, Status: "pass", CheckKeys: []string{spec.CheckpointID},
				Message: "已核对报告 R02 所载云平台及该环境内实际部署的数据库服务器", Evidence: refs}, true
		}
	}
	pattern := mergedReportFacts[spec.CheckpointID]
	var ref Evidence
	switch {
	case pattern != nil:
		for _, source := range job.sources {
			if !semanticTargetSource(spec, source, job.sources) || source.Ref.Kind != "" ||
				source.Prompt.Metadata.ObjectID != job.owner || nonActualProtectionText.MatchString(source.Prompt.Text) {
				continue
			}
			for _, quote := range pattern.FindAllString(source.Prompt.Text, -1) {
				if ref.Quote != "" && comparable(ref.Quote) != comparable(quote) {
					return Result{}, false
				}
				ref = source.Ref
				ref.Quote = quote
			}
		}
	case spec.CheckpointID == "report_interconnection":
		for _, doc := range job.docs {
			if doc.Kind == report {
				ref = mergedReportInterconnection(spec, job, doc)
				break
			}
		}
	}
	if ref.Quote == "" {
		return Result{}, false
	}
	return Result{RuleID: spec.RuleID, Status: "pass", Message: "已核对报告原文所载实填事实",
		CheckKeys: []string{spec.CheckpointID}, Evidence: []Evidence{ref}}, true
}

var reportCloudDeployment = regexp.MustCompile(
	`(?:^|[，,。；;\n])\s*((?:本系统|该系统|系统)?部署在[^，,。；;\n]{1,90}(?:云平台|云环境))`)
var reportDatabaseDeployment = regexp.MustCompile(
	`(?:^|[，,。；;\n])\s*(部署了[^，,。；;\n]{0,58}数据库服务器)`)
var reportSeparateStorage = regexp.MustCompile(
	`(?:数据(?:库)?(?:备份)?(?:存储|存放)(?:在|于|位置|地点)|(?:主库|备份库)(?:设在|位于|存放|存储))`)

// mergedReportStorage 用途 在报告无独立存储地点时核验同一处明确的云环境与数据库部署。
// 参数 spec、job 为存储地点检查点及同对象已发送的原文。
// 返回值 同一或相邻原段的引文。多处候选、独立存储说明或不能确认物理归属时为空。
func mergedReportStorage(spec checkpointRegistration, job semanticJob) []Evidence {
	var site, database Evidence
	for _, src := range job.sources {
		meta := src.Prompt.Metadata
		if meta == nil || meta.DocType != report || meta.ObjectID != job.owner || src.Ref.Kind != "" {
			continue
		}
		line := src.Prompt.Text
		if meta.SectionCode == "R04" && reportSeparateStorage.MatchString(line) {
			return nil
		}
		if !semanticCrossSectionSource(spec, src) || src.Ref.WordAnchor.Paragraph == 0 ||
			src.Ref.WordAnchor.Table != 0 || nonActualProtectionText.MatchString(line) {
			continue
		}
		if match := reportCloudDeployment.FindStringSubmatch(line); match != nil {
			if site.Quote != "" {
				return nil
			}
			site = src.Ref
			site.Quote = match[1]
		}
		if match := reportDatabaseDeployment.FindStringSubmatch(line); match != nil {
			if database.Quote != "" {
				return nil
			}
			database = src.Ref
			database.Quote = match[1]
		}
	}
	if site.Quote == "" || database.Quote == "" || site.materialKey() != database.materialKey() ||
		database.WordAnchor.Paragraph < site.WordAnchor.Paragraph ||
		database.WordAnchor.Paragraph > site.WordAnchor.Paragraph+1 {
		return nil
	}
	return []Evidence{site, database}
}

// mergedReportInterconnection 用途 复用已有实际互联识别，锁定当前报告同章中的明确陈述。
// 参数 spec、job、doc 为互联子项、已送审出处和同对象原件。
// 返回值 唯一事实方向下可定位的原文，正反冲突或只有旁证时返回空值。
func mergedReportInterconnection(spec checkpointRegistration, job semanticJob, doc Document) Evidence {
	claims := reportInterconnectionClaims(doc)
	if (len(claims.present) == 0) == (len(claims.absent) == 0) {
		return Evidence{}
	}
	for _, ref := range slices.Concat(claims.present, claims.absent) {
		for _, src := range job.sources {
			if src.Ref.materialKey() != ref.materialKey() || src.Ref.Location != ref.Location ||
				!strings.Contains(src.Prompt.Text, ref.Quote) || !semanticTargetSource(spec, src, job.sources) {
				continue
			}
			anchored := src.Ref
			anchored.Quote = ref.Quote
			return anchored
		}
	}
	return Evidence{}
}
