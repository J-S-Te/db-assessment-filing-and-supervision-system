package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"sync"
)

const (
	ReviewingMaterials = "deepseek"
	SummarizingReview  = "deepseek_summary"
)

const documentReviewPrompt = `

【逐份审核】
本轮只审核当前文件。区分本件可确认的事实、本件已证实的问题和需要其他材料才能判断的事项。
本件有原件证据支持的明确缺陷时使用 fail，待跨材料确认不抵消已证实的缺陷。当前材料不承担该项检查时用 manual 并写【本件无对应内容】。
只有本件可承担且已有充分证据、无需跨材料确认时，才给该规则 pass。主管人员姓名及职责使用文字证据。
需跨材料比对的规则用【待比对】。单件结论为 manual 时也保留已核对字段的原文。优先记录对象、单位、日期和各类等级，
以及本件承载的网络性质、业务或服务范围、数据及流转、责任主体、新技术和备案证明字段。写清待比对的文件和字段。
报告自身的正文、图像、矩阵等尚未核实的事项用【待核实】。只有确认相关范围已完整覆盖，才可根据未出现的内容判定缺项。
textExcerptTruncated 为 true 时，按实际可见范围审查并指出未覆盖的内容。
可见空项、确属未填的占位或直接矛盾可以作为明确缺陷。摘录截断、未提供图像或表格不可读时，具体说明待核验范围。
审核备案表时，在本件完成行政区划代码的位数校验及隶属关系的勾选计数。` + filingDistrictCodeRule + `核对隶属关系全部选项，包括换行的县和其他。
仅列出选项、抽取结果出现普通括号或图像看不清时，视为勾选状态不明。单位类型、行业类别等其他栏的勾选不计入。
按同一个表三核对定级时间和填表日期，清晰且日期不同就判本件缺陷。两栏一致时记录已核对事实。缺少其他材料不影响这项表内核对。
投入运行日期和审核日期不得代替填表日期。` + filingCoverDatesRule + `
备案表分别保留第 06 栏单位负责人、第 08 栏网络安全责任部门联系人和第 10 栏数据安全管理部门联系人的姓名，定级报告保留 R05 直接负责的主管人员姓名，各自引用姓名和所在栏或句子。
跨材料姓名一致性留给汇总核对。职务称谓、部门写法和身份证号码不作为本项姓名一致性的前提。
备案表表二 05 只分别核对地理服务范围框和服务对象框是否填写。
服务范围是地理范围，按它自己的选中项单独记录。确认不了勾选符号时只说明读不到标记，不从选项排版猜测未勾选。
对表四云计算、大数据的「是／否」以及责任主体、服务模式、部署模式，逐栏读取明确选中的记号并分别保留引文。
来源 certificateImageFor 为 cloud 或 bigdata 时，表示对应证明栏的原件内嵌图位置。含文字的该类来源只证明图片存在；带图像的来源可继续核对内容。
仅当本件原文足以判断云计算和大数据均未采用时，备案证明规则才可给 not_applicable。`

const summaryReviewPrompt = `
本轮终审汇总定级报告和备案表，按 rules 输出列明的结论。fileReviews 是单件和跨材料核对结果，sources 是本轮可引用的已脱敏摘录及结构证据。
kind=image 是经过批准的图像区域的可见观察，只能用于其 ruleId 对应的核对，图像真实性继续交人工确认。
fileReviews 的 topologyStatus 是系统记录的图像核验状态。image_location 仅说明本地发现了内嵌图。certificateImageFor 标记原件证明栏内已附图片，只用于证明提供情况，图片内容另按经过批准的图像观察或对应独立证明核对。OCR 补读标签只说明文字线索，图文结论引用实际图像观察及报告原文。
已发现图像时依据实际状态写待送检、部分可读、未读清或请求失败。已取得观察时使用实际观察，原件存在时不要建议重新上传拓扑图。保留未验证的具体图文关系。
先用 sources 核对单件摘要中的事实，再判断跨材料是否一致。摘要、模板说明、选项标签和文件名不能替代实际填报值。
无标签的单件意见按实际文字及原件证据判断，证据不足时保留具体疑点和原位置。已证实的缺陷始终保留。
跨材料字段一致只能结清对应比对项。定级报告内部的明确缺陷、尚未核实的图像和不适用条件须分别保留。
同一字段、同一对象和材料范围只写一条待核。通用建议和补正动作并入对应发现，保留已核实的原文和位置。
补正动作随同触发它的发现输出，沿用对应的 field 和引文；正文范围或图像内容确实无法核实时，单列实际缺少的证据。
同一原图已有可引用观察时，禁止再沿用该图未读取的旧意见。正文范围无法核对时，只说明具体正文字段和欠缺的依据。
对建议完善、明确缺陷及待核实事项分别判断。同一缺陷且一次补正能解决时合并并保留全部关联 R 编号和证据。
仅“描述不够详尽、建议补充说明、模板或措辞优化”等非原则性问题不得使用 defect/fail，只能写入 advisory 或 pending；只有明确事实冲突、硬性字段缺失或违反强制条款才使用 defect。 
只引用本轮 sources 的标识。unit 是系统名录，可用于已知值对照，在 message 说明其来源，不当作材料原文引用。
confirmedFindings 列出服务端已经保留的问题。本轮只核对尚未覆盖的子项，发现其他矛盾或证据缺口时明确写出位置。服务端负责合并原有问题。本轮写 pass 时仍须有足够依据支持其余适用子项。

每条新增缺陷或待核实发现的 text，以及无 findings 时相应的 message，先用一句话给出审核结论，再列依据与补正动作。
首句写清哪份材料的哪个字段缺失、哪里不符合要求、哪两份材料对同一字段记载不一致，或哪些内容因证据不足仍待核实。
不一致时优先在首句并列材料与实填值，缺项须有可核验范围支持，待核实事项单列并写明原因。避免只写“材料不符合”或“请核对”。
例如“备案表表三填写最终等级为第三级，定级报告结论表填写第二级，二者不一致。”或“报告盖章页图像不清，印章待核实。”

【先关联对象，再比较字段】
按同一定级对象关联表二、表三和定级报告。优先使用实际对象全称和同口径编号，结合责任单位、表次和明确上下文确认对象。
同一法人可能申报多个系统。附件同名不能证明是同一个对象，名称近似、同一模板或表格顺序也不能单独作为关联依据。
按已确认的对象关联适用的表四、表五，并按数据类别关联表六。对象、角色、时间、版本或统计范围不一致时，先核实是否可比。
关联不清时写明涉及的表、报告和缺少的关联字段，标为 manual。仍可核对各自已提供内容及其他已确认对象。
主材料中的附件声明按该字段可见内容核对，审核结论只涉及定级报告及备案表。

【逐项核对】
object_number。` + filingObjectCountRule + `
本次对象数、历史累计数和数据表张数分别核对。区分封面备案表编号和表二 02 的定级对象编号。` + filingObjectSerialRule + `
报告已有同口径编号时按同一对象对照。顺序号只核对表内实填数字。已证实的合计、唯一性或等级冲突判 fail。
system_information。按同一定级对象核对备案表表二 01、定级报告标题、正文和结论表中的系统名称。
` + reportConclusionNameRule + `
unit_information。按同一定级对象分别核对同一角色的单位名称。备案表封面备案单位、表一 01 与报告 R01 定级责任单位、系统绑定单位 unit.Name 按可证明的同一法人关系比对。简称、曾用名或下属部门有实际关联依据时视为一致。
` + filingIndustrySelectionRule + `
单位类型、行业类别可从实际选项确认填报状态。缺少法人登记或行业归属依据时，把选项是否正确单列为 pending。
已证实的漏选、多选或其他字段差异各自记录，不能作为判断类型或行业选错的依据。
核验有明确对应字段的单位属地。表一 02 信用代码逐一比较填报值、unit.Code 及本轮实际提供且能核实同一主体的登记查询值。缺查询结果仍做名录比对；三方不一致时写明差异来源，不猜测正确值。
` + filingDistrictCodeRule + `表一 11 只核对五项中恰好勾选一项。按名称、类型、行业、信用代码、代码位数及实际勾选分别说明结论，保留已证实差异和准确原文位置，单列待核的值或依据。系统名录、查询值与材料原文须标明各自来源，只把实际原文放入 evidence。
classification_date。按同一对象分别核对表三 04 定级时间、表二 08 实际投入运行日期及填表日期。系统可以先投入运行、后定级。同一表三 04 定级时间与填表日期必须为同一公历日期。不同日期判 fail，首先写明错误位置和两个实填日期。书写格式和空格差异不影响比对。
定级报告明确记载同口径的定级日期时与备案表比对。报告只有明确记载实际投运日期时才比较投运日期。备案表表三两个日期独立核对，报告缺失只影响跨材料比较。报告只写建设时间或落款、缺少模板未要求重复填报的日期时，不据此判不一致或要求补写。若所需日期不可读，明确指出该字段及无法核验的关系。` + filingCoverDatesRule + `
seals。检查定级报告和备案表的适用签章。按文件性质、阶段及明确等级条件判断，缺少适用依据或仅有占位时列人工复核，真实性由人工判断。
responsible_person。以定级报告 R05 直接负责的主管人员为一方，备案表表一 06“单位负责人”、08“网络安全责任部门联系人”、10“数据安全管理部门联系人”三处姓名为另一方，只比对姓名。直接负责的主管人员姓名写在 R05 叙述句中时，引用关联该角色的实际原文。
R05 姓名与三处中任意一处相同即满足本项姓名比对，通过时引用相同的两处。职务、部门称谓和身份证号码的写法不得导致本项转人工。
R05 姓名与三处已填姓名均明确不同时判 fail，引用 R05 及表一各处的真实位置并分别写明姓名，未填写的栏目如实说明。仅在对应人员无法识别或真实归属有疑问时标明具体待核点。
三处联系人的职务、办公电话和电子邮件等按各自字段独立审核，表六数据安全负责人按其字段独立审核。其他岗位在 R05 未出现，不影响已通过的人员一致性结论。
responsible_entity。对 R01 保留责任主体、角色及职责对应子项。
表一网络安全、数据安全部门与 R01、R05 按同一角色比对。建设、运维、安全主管、定级责任分别核对，不能因单位不同直接判冲突。
assets。` + topologyAssetReviewRule + `
结合表二 06、07 与表四，分别审核实际部署、互联、边界和采用技术。局域网、专网和公有云可并存。表四“公有云”包含政务云、行业云等第三方云平台部署方式，报告写“政务云部署”与表四勾选“公有云”不矛盾。表六存储位置仅供分辨数据存储与系统部署，不是部署模式，数据位置差异归 carried_data，不能仅凭它与表四部署模式不同判不一致。
无可用图像依据时写“拓扑图无法核验，需人工进行图文对照”，保留可定位的报告原文，不推定图未送检或原件缺图。
表二 03、表四与报告 R02-08 比较适用技术，不能依据报告反推表内勾选。分别核对平台和本对象的实际使用场景与等级。
business_description。对 R03 保留业务独立性的判断依据、正文与子系统表的差异，以及系统互联和 R03-06 数据调用的独立核对结果。
` + filingInterconnectionComparisonRule + `
按 R10 区分平台提供的云服务和具体业务系统提供的业务服务。仅平台或基础支撑对象核对实际或预期承载的其他定级对象，不因使用云平台要求业务系统填报云平台的全部租户和等级。
重点把表二 04 的业务描述当作可能较简短的摘要，按同一定级对象逐项对照报告 R03 承载业务及 R10 系统服务描述。
摘要概括、同义表述和例举详略可视为一致。报告写了更多功能、服务对象或支撑细节时，不因表二少列举就判不一致。R10 用服务场景解释主要用途即可，不要求重复 R03 的功能清单。
` + filingServicePresenceRule + `报告 R03 和 R10 分别描述的内部人员、公众或各自功能可以互补。分别与表二 05 的实际服务对象与覆盖范围比对。03「两者均包括」覆盖单位内部人员和社会公众。只在同对象、同口径的原文明示互相排斥时列为矛盾，优先引用 R03、R10 或 businessSection 标记的出处。
carried_data。对 R04 保留数据类别、存储位置、数据责任、级别及使用和流转范围的核对结果，与 R03 的数据调用交叉核对，并结合 R06 核对规模。
以同一对象及数据类别比对表六的个人信息标记、级别、存储和职责。“重要及以上”可对应报告中的重要或核心数据，不能借此推断具体级别。
分别关联同一数据的主库存储、备份及其他用途。公有云和本单位机房可以同时存储不同数据，也可以承担同一数据的不同用途。仅在同口径的明确原文互相排斥时列出冲突，并引用双方实际位置。
表六（10）单位间数据流转与第 11 项分别核对。` + filingDataExchangeRule + filingDataResponsibilityRule + `
按原模板第二级及以上核对表六，表五仍为第三级及以上。实填文件改动固定适用门槛时指出两份文字。核对数据最小分类单元及个人信息条数。GB／TB 不能代替万条。` + filingDataCaptionRule + `
按具体数据核对原始数据调取、修改记录、实际存储和外发。正文说“仅涉及”时核对其他原文或图中已确认的处理环节。SSO、同步推送或内部互联不能单独认定跨单位流转。
protection_level。按表三 01、02、03 对照报告 R07 至 R09、R11 至 R14，分别比较客体、程度、正文等级与结论表分项及最终等级。
同一对象的等级按业务信息、系统服务、最终等级三种口径分别归集。复核报告全文实际声明，包括封面、正文、矩阵及结论表，再对照备案表表三和其他同口径实际填报。平台、其他对象、历史等级和模板预印值单独识别。
已证实的同一对象、同一分项等级或判定依据在不同位置互相矛盾时，归为“前后不一致”，使用 fail。每个独立原因只写一条，以“【前后不一致】”开头，直接列出异常位置及实际值、相关对照位置及实际值。
矩阵错标同时与正文、结论表和备案表矛盾时，把这些对照值写进同一问题。已在 confirmedFindings 中列出的同一处错标只补充有原文支持的新对照位置，不重新叙述已有问题。分别保留其他独立问题。
调整底纹时只按该分项已经核实的客体和程度修改选中格。业务信息、系统服务和最终等级分别核对，最终等级按规则取较高者。仅有一处分项矩阵错标时，无需建议把三项改成相同等级。
例如报告表一底纹标在“一般损害”交叉格（X=1、Y=1，第一级），报告正文及结论表业务信息均为第二级时，以第二级为该分项的复核主值，一条说明底纹位置差异。` + protectionGradeFrequencyRule + `
先按同一分项明确的正文客体和对应程度取模板交叉值，再比对报告分项结论、矩阵底纹行列和 R14，并核对备案表的实际选项及等级。即使其中一份材料缺少可比字段也保留可完成的复算和已证实的内部矛盾。
注明缺的是备案表表三的哪一项，还是报告的客体、程度、正文等级、矩阵底纹或最终结论。分别写清模板计算值、材料明示值和标记坐标。
仅据已引用的结构证据保留两张报告矩阵的坐标、底纹和固定文字差异。缺少底纹时不从文字反推标记，缺少勾选证据时不从等级反推选项。
两分项可核实时核对最终等级是否取较高者，同时保留单件中已证实的分项矛盾和待复核事项。
侵害客体论证以本对象的实际数据、服务和因果关系判断。有可用对照语料时文本相似度仅作复核线索，单件不生成虚构百分比。
filing_certificate。用表四实际选项和资产规则已核验的采用情况确定证明适用性。核对对应证明是否提供，证明上的平台名称、等级、编号及归属。适用条件不明时列证明适用性待核。仅当云计算与大数据均明确未采用时可选 not_applicable。
` + filingUnusedBigDataRule + filingCertificateRule + certificateEvidencePrompt + `
表四勾选以与本栏选项直接对应的原件标记为准。两类技术及证明分别核对，已定位到同一证明栏的内嵌图片认定已提供；附件名称空白无需补填，另核对内容和平台归属。按实际角色核对表四。云服务商核对平台侧信息。云服务客户核对所用平台证明字段，平台编号和等级不能代替本系统的编号和等级。私有云仅自用按模板核对两侧，角色不清时列明待核依据。
已核实同对象未达到表五适用等级时，表五为不适用，其下的附件栏无需逐项生成待核。等级或对象归属矛盾时核对适用性。
确认适用时，表五各行保留有／无状态和附件名称问题的实际位置。上级部门存在、是否审核及有无指导文件各自核对。不判断单独上传的附件内容。

【结论与修改建议】
保留备案表的模板依据定位、表号、字段、对象、补填或改选建议及勾选待核验事项。
保留定级报告的章节定位、缺项和可替换句、R 编号和模板依据。建议完善不得升级为缺陷，条件不明不得判为不适用。
同一规则存在已证实缺陷时使用 fail，即使仍有别的字段待核对。证实跨材料矛盾必须引用两份材料的原文依据，说明各自值及比较口径。
可信的单件缺项或内部矛盾可单独形成 fail。只凭终审未看到摘录不能新增原件缺项，另一份材料有对应值也不能抵消单件缺陷。
没有明确问题但仍缺对象关联、字段原文、勾选或其他必要依据时使用 manual，写清已核对内容和待证实的问题。
仅当适用检查有充分原文支持时使用 pass。单件通过不能代替跨材料核对，表内明确空白、无法读到字段和明确不适用分别处理。
逐一核对适用子项，区分已核对、未覆盖、缺失、不可读和不适用。每项 message 最多 800 字。
有逐条发现时，用 findings 单独写每项新发现、待核事实和真实出处。message 只概括规则的结论，不重复逐条发现或给出批次总数。` + conciseAuditFindingRule + `
message 优先写一句结论，必要时加一条可操作的修改建议。多处同口径冲突仍逐一指明位置和值，省略已核实的重复说明。
证据每项最多 8 条。` + reviewEvidenceQuotePrompt + `无法证实哪个值正确时，请核实真实值后同步修改，用占位符表达未知内容。`

// MaterialReview 保存一份原件的处理状态和需要处理的规则项数量。
type MaterialReview struct {
	AttachmentID   string `json:"attachmentId"`
	FileName       string `json:"fileName"`
	ScopeID        string `json:"scopeId,omitempty"`
	Status         string `json:"status"`
	FailureReason  string `json:"failureReason,omitempty"`
	FailedChecks   int    `json:"failedChecks,omitempty"`
	ManualChecks   int    `json:"manualChecks,omitempty"`
	ActiveGroup    string `json:"activeGroup,omitempty"`
	CompletedRules int    `json:"completedRules,omitempty"`
	TotalRules     int    `json:"totalRules,omitempty"`
}

// BatchResult 承载同一次审核的原件处理记录和终审结论。
type BatchResult struct {
	Materials             []MaterialReview
	Checks                []Result
	Coverage              *Coverage
	IndustryType          string                 `json:"industryType,omitempty"`
	WindowCoverage        documentWindowCoverage `json:"windowCoverage,omitempty"`
	WindowCoverageVersion string                 `json:"windowCoverageVersion,omitempty"`
	WindowLedger          []WindowReviewCoverage `json:"windowLedger,omitempty"`
	GradeSubchecks        []AuditSubcheck        `json:"gradeSubchecks,omitempty"`
	SubcheckPlan          []AuditSubcheck        `json:"-"`
	ActualRead            []string               `json:"actualRead,omitempty"`
	Quality               *QualityReview         `json:"quality,omitempty"`
	TopologyObservations  []Evidence             `json:"topologyObservations,omitempty"`
	ocrText               string
	comparisonFinished    bool
	recoverableGap        error
}

// RecoverableReviewGap 用途 公开终审成功时仍需补查的前序模型缺项。
// 参数 无。
// 返回值 本轮可恢复的执行错误，终审已结清且无技术缺项时为空。
func (batch BatchResult) RecoverableReviewGap() error { return batch.recoverableGap }

// BatchProgress 被同步调用，用于记录当前批次处理阶段和逐件结果。
type BatchProgress func(stage string, reviews []MaterialReview, total int) error

type reviewedDocument struct {
	semanticOwner    string
	doc              Document
	checks           []Result
	industryType     string
	industryConflict bool
	windowCoverage   documentWindowCoverage
}

type summaryFile struct {
	attachmentID   string
	Name           string   `json:"fileName"`
	Category       string   `json:"category"`
	ScopeID        string   `json:"scopeId,omitempty"`
	Checks         []aiItem `json:"checks"`
	TopologyStatus string   `json:"topologyStatus,omitempty"`
}

// AssessBatch 每份材料独立审核，随后仅以本批次已验证的证据和结果执行终审。
// 参数 ctx、docs、unit、progress 为批次上下文、材料、可信名录和可选持久化回调。
// 返回值 当前批次的逐份记录、终审检查项及可能导致规则回退的错误。
func (d *DeepSeek) AssessBatch(ctx context.Context, docs []Document, unit Unit,
	progress BatchProgress,
) (BatchResult, error) {
	return d.AssessWithCheckpoints(ctx, docs, unit, progress, nil)
}

// AssessWithCheckpoints 用途 用本批次的独立请求名额逐件审核、续审和汇总。
// 参数 ctx、docs、unit 为批次上下文、原件与单位名录，progress 记录进度，
// store 为本备案的可选检查点存储。
// 返回值 本次材料状态、终审结论及任何中断原因。
func (d *DeepSeek) AssessWithCheckpoints(ctx context.Context, docs []Document, unit Unit,
	progress BatchProgress, store ReviewCheckpoints,
) (published BatchResult, modelErr error) {
	var batch BatchResult
	scopeDocs := docs
	docs = slices.DeleteFunc(slices.Clone(docs), func(doc Document) bool {
		return doc.Kind != form && doc.Kind != report
	})
	if len(docs) == 0 {
		return batch, ErrNoReviewMaterials
	}
	var sourceReads *sourceReadRecorder
	if d.config.ObserveSourceReads {
		ctx, sourceReads = withSourceReadRecorder(ctx)
		defer func() {
			if len(published.ActualRead) == 0 {
				published.ActualRead = sourceReads.Keys()
			}
		}()
	}
	batchModel := *d
	batchModel.responseCache = newModelResponseCache()
	batchModel.windowWork = &exactReviewWork[BatchResult]{}
	batchModel.gradeWork = &exactReviewWork[gradeDependencyDecision]{}
	batchModel.ocrWork = &exactReviewWork[string]{}
	batchModel.auditSubcheckPlan = PlanAuditSubchecks(scopeDocs, unit)
	if d.config.EnableMathPrefilter {
		if math := MathPrefilterFromContext(ctx); len(math.Subchecks) != 0 {
			batchModel.mathSubchecks = math.Subchecks
			batchModel.ruleBlocked = math.BlockedRules
			batchModel.prunedRulesCount = int64(math.PrunedRulesCount)
			batchModel.savedTokensEst = int64(math.SavedTokensEst)
			batchModel.auditSubcheckPlan = append(batchModel.auditSubcheckPlan, math.Subchecks...)
			ctx = WithUsageMetrics(ctx, batchModel.prunedRulesCount, batchModel.savedTokensEst)
		}
	}
	if d.config.PruneLocalRules || d.config.SemanticSectionBundles {
		batchModel.auditSubcheckPlan = phase2LocalPlan(docs, batchModel.auditSubcheckPlan)
		batchModel.board = newCheckpointBoard(batchModel.auditSubcheckPlan, docs)
		if batchModel.provider == nil {
			batchModel.provider = newProviderAdmissionForCase(0, 2)
		}
	}
	batchModel.localAuditPlan = settledLocalAuditPlan(batchModel.auditSubcheckPlan)
	docs = suppressIndustryRemarksForModel(docs)
	d = &batchModel
	if d.board != nil {
		defer func() { publishPhase2GradeCoverage(&published, d.auditSubcheckPlan) }()
	}
	ctx = d.providerJobContext(ctx)
	if d.board != nil {
		ctx = withProviderRequestLimit(ctx, d.semanticSlots())
	}
	ctx = serializedModelUsage(ctx)
	ctx = withAuditDependencyCapture(ctx)
	if d.config.ReuseVerifiedGradeEvidence || d.config.RequireGradeObligationReceipts {
		ctx = withGradePairing(ctx, docs)
	}
	// 超时和直接复用检查点时也须使用当前来源范围复核。
	objectScopeChecked := false
	defer func() {
		if !objectScopeChecked {
			guardObjectFindings(published.Checks, docs, true)
		}
	}()
	if len(d.auditSubcheckPlan) != 0 {
		defer func() {
			ApplyProvenDateSubchecks(published.Checks, d.auditSubcheckPlan, docs)
			ApplyProvenFieldSubchecks(published.Checks, d.auditSubcheckPlan)
			if d.board != nil {
				publishCheckpointPending(published.Checks, d.auditSubcheckPlan, d.board)
			}
			if d.config.SemanticSectionBundles {
				enforceSemanticCoverage(published.Checks, published.Coverage, docs)
			}
		}()
	}
	store = serializeReviewCheckpoints(store)
	if progress == nil {
		progress = func(string, []MaterialReview, int) error { return nil }
	}
	if d.config.SemanticSectionBundles {
		return d.assessSemanticBundles(ctx, docs, unit, progress, store)
	}
	ctx, closeOverlap := d.withComparisonOverlap(ctx, docs)
	defer closeOverlap()
	var batchKey string
	var docKeys []string
	if store != nil {
		var err error
		batchKey, docKeys, err = d.checkpointKeys(docs, unit)
		if err != nil {
			return batch, err
		}
		if d.board != nil {
			batchKey, docKeys, err = checkpointBoardKeys(batchKey, docKeys)
			if err != nil {
				return batch, err
			}
		}
		cached, hit, err := store.Load(ctx, batchKey)
		if err != nil {
			return batch, err
		}
		if hit && len(cached.Materials) == len(docs) && reusableChecks(cached.Checks) {
			return cached, progress(ReviewingMaterials, cached.Materials, len(docs))
		}
	}
	reviewed, err := d.reviewDocuments(ctx, docs, unit, progress, &batch, store, docKeys)
	var gradePlan []AuditSubcheck
	if d.config.RequireGradeObligationReceipts {
		gradePlan = gradeCoveragePlan(docs)
		defer func() {
			if published.GradeSubchecks == nil {
				published.GradeSubchecks = collectGradeCoverage(gradePlan, reviewed)
			}
		}()
	}

	if err == nil || errors.Is(err, ErrNoEvidence) {
		batch.IndustryType = reviewedFilingIndustry(reviewed)
	}
	if IsReviewTimeout(err) {
		batch.Checks = retainedTimedOutChecks(reviewed)
		return batch, errors.Join(ErrSummaryIncomplete, err)
	}
	hasReviewedChecks := slices.ContainsFunc(reviewed, func(item reviewedDocument) bool { return len(item.checks) != 0 })
	hasWindowFallback := err != nil && !hasReviewedChecks && slices.ContainsFunc(docs, needsDocumentWindowReview)
	partialFormat := (hasReviewedChecks || hasWindowFallback) && ctx.Err() == nil &&
		!errors.Is(err, ErrReviewCheckpoint) && (recoverableGroupError(err) || canNarrowModelRequest(err))
	if partialFormat {
		batch.recoverableGap = err
		batch.Coverage = &Coverage{Status: "complete"}
		batch.Coverage.AddKind(GapKindModelIncomplete, Document{}, "主材料及附件独立审核", "部分独立审核规则仍未完成，已保留可核验的材料结论")
	} else if err != nil && (!errors.Is(err, ErrNoEvidence) || !hasReviewedChecks && !hasWindowFallback) {
		if hasReviewedChecks {
			batch.Checks = retainedTimedOutChecks(reviewed)
		}
		return batch, err
	}
	windowErr := d.reviewDocumentWindows(ctx, reviewed, docs, unit, progress, &batch, store)
	batch.IndustryType = reviewedFilingIndustry(reviewed)
	if windowErr != nil {
		batch.Checks = retainedTimedOutChecks(reviewed)
		return batch, errors.Join(ErrSummaryIncomplete, windowErr)
	}
	if (partialFormat || err != nil && !hasReviewedChecks) && !hasVerifiedMaterialEvidence(reviewed) {
		batch.Checks = retainedTimedOutChecks(reviewed)
		return batch, errors.Join(ErrSummaryIncomplete, err)
	}
	followupErr := d.followupDocuments(ctx, reviewed, unit, progress, &batch, store)
	for _, file := range reviewed {
		batch.TopologyObservations = append(batch.TopologyObservations, directTopologyObservations(file.checks)...)
	}
	if followupErr != nil && !errors.Is(followupErr, errComparisonIncomplete) {
		batch.Checks = retainedTimedOutChecks(reviewed)
		if IsReviewTimeout(followupErr) {
			return batch, errors.Join(ErrSummaryIncomplete, followupErr)
		}
		return batch, followupErr
	}
	batch.comparisonFinished = followupErr == nil
	if err := progress(SummarizingReview, batch.Materials, len(docs)); err != nil {
		return batch, err
	}
	summaryCtx := withAuditBarrier(ctx, []string{ReviewingMaterials, ObservingImages, ComparingMaterials})
	batch.Checks, err = d.summarizeWithBudget(summaryCtx, reviewed, unit, store)
	if settled := prunedRuleResults(ctx); len(settled) != 0 {
		// 本地结清结论不因终审模型覆盖而丢失，缺陷优先保留。
		batch.Checks = mergeSettledRuleChecks(batch.Checks, settled)
	}
	if err != nil && len(batch.Checks) == 0 &&
		(hasModelTopologyObservation(reviewed) || errors.Is(err, ErrModelBatchBudget)) {
		batch.Checks = retainedTimedOutChecks(reviewed)
	}
	if followupErr != nil && (err == nil || errors.Is(err, ErrSummaryIncomplete)) {
		return batch, errors.Join(ErrSummaryIncomplete, followupErr, err)
	}
	guardObjectFindings(batch.Checks, docs, true)
	objectScopeChecked = true
	if err == nil && store != nil && (batch.Coverage == nil || batch.Coverage.Status == "complete") &&
		reusableBatch(batch, reviewed) && !slices.ContainsFunc(subsystemRowCoverage(docs, batch.Checks),
		func(item AuditSubcheck) bool { return item.Status == "execution_failed" }) {
		if d.config.RequireGradeObligationReceipts {
			batch.GradeSubchecks = collectGradeCoverage(gradePlan, reviewed)
		}
		if sourceReads != nil {
			batch.ActualRead = sourceReads.Keys()
		}
		err = store.Save(ctx, batchKey, batch)
	}
	return batch, err
}

// hasModelTopologyObservation 用途 判断终审错误前是否已从原图取得可用观察。
// 参数 files 为独立审核和视觉续审后已核验的各份材料。
// 返回值 任一报告取得全部或局部视觉观察时为真。
func hasModelTopologyObservation(files []reviewedDocument) bool {
	return slices.ContainsFunc(files, func(file reviewedDocument) bool {
		return file.doc.Kind == report && slices.ContainsFunc(file.checks, func(check Result) bool {
			return check.RuleID == "assets" &&
				(check.TopologyStatus == topologyObserved || check.TopologyStatus == topologyPartial)
		})
	})
}

// hasVerifiedMaterialEvidence 用途 判断中断前是否仍有真实材料依据可用于后续核验。
// 参数 reviewed 为已经返回部分或全部审核结论的材料。
// 返回值 至少一项留有已校验的可用出处时为真。
func hasVerifiedMaterialEvidence(reviewed []reviewedDocument) bool {
	return slices.ContainsFunc(reviewed, func(file reviewedDocument) bool {
		return slices.ContainsFunc(file.checks, func(check Result) bool {
			return check.Message != invalidEvidenceMessage && hasAuditProof(check)
		})
	})
}

// reusableBatch 用途 确保整批及参与汇总的每份材料都通过了证据校验。
// 参数 batch 为最终结论，files 为逐件核验结果。
// 返回值 整批结论可安全复用时为真。
func reusableBatch(batch BatchResult, files []reviewedDocument) bool {
	if !reusableChecks(batch.Checks) {
		return false
	}
	for _, file := range files {
		if !reusableRuleChecks(file.checks, documentRules(file.doc.Kind)) || hasPendingVisualEvidence(file) {
			return false
		}
	}
	return true
}

type documentReviewResult struct {
	index          int
	checks         []Result
	industryType   string
	windowCoverage documentWindowCoverage
	totalRules     int
	err            error
}

type documentReviewEvent struct {
	index          int
	status         string
	activeGroup    string
	completedRules int
	totalRules     int
	result         *documentReviewResult
}

// reviewDocuments 用途 并行发出单件模型请求，由当前执行者按输入顺序记录状态、缓存和终审输入。
// 参数 ctx、docs、unit 为审核上下文、原件和名录，progress、batch 记录本批进度，
// store、keys 为可选的检查点存储和单件指纹。
// 返回值 已核验的单件结论及无法完成批次的原因。
func (d *DeepSeek) reviewDocuments(ctx context.Context, docs []Document, unit Unit,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints, keys []string,
) (reviewed []reviewedDocument, resultErr error) {
	docs = slices.Clone(docs)
	if d.config.ObjectScopedSources {
		for index := range docs {
			docs[index].objectID = documentObjectID(docs[index])
		}
	}
	ctx = withPrunedRules(ctx, d.prunedCandidateResults(docs, unit))
	for index := range docs {
		if docs[index].proof == nil {
			// 同批次的完整材料共享扫描缓存；快照使用去除行业备注后的同一内容。
			proof := &proofSections{doc: suppressIndustryRemarkForModel(docs[index])}
			proof.doc.proof = proof
			docs[index].proof = proof
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	states := make([]MaterialReview, len(docs))
	verified := make([]reviewedDocument, len(docs))
	workerResults := make([]*documentReviewResult, len(docs))
	defer func() {
		cancel()
		workers.Wait()
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) || !IsReviewTimeout(resultErr) {
			return
		}
		// 截止后不再写入阶段进度，但已核验分组仍须纳入批次的部分结果。
		for _, result := range workerResults {
			if result != nil {
				applyDocumentReview(*result, docs, verified, states)
			}
		}
		batch.Materials = slices.Clone(states)
		reviewed = verified
	}()
	store = serializeReviewCheckpoints(store)
	configuredLimit := d.independentReviewLimit()
	if d.board != nil && configuredLimit > 2 {
		configuredLimit = 2
	}
	limit := configuredLimit
	if limit <= 0 {
		// 未配置固定名额时，每份材料的全部规则组可同时启动。
		limit = len(docs)
	}
	independent := *d
	if configuredLimit > 0 {
		// 独审名额作为本阶段的单案上限叠加在共享名额之上，不能替换共享名额，
		// 否则多个案件各自持有一份较小的名额会突破全局并发上限。
		ctx = withProviderRequestLimit(ctx, configuredLimit)
		if independent.provider == nil {
			independent.provider = newProviderAdmissionForCase(configuredLimit, d.config.CaseModelConcurrency)
		}
	}
	if independent.provider != nil {
		if _, bound := ctx.Value(providerJobKey{}).(uint64); !bound {
			// 直接进入本函数（测试或旧调用方）时补绑批次身份，避免逐请求各自占用单案名额。
			ctx = (&independent).providerJobContext(ctx)
		}
	}
	events := make(chan documentReviewEvent, max(limit*2, 16))
	queue := make([]int, 0, len(docs))
	prioritized := make([]bool, len(docs))
	for i, doc := range docs {
		states[i] = materialOutcome(doc, nil, nil)
		states[i].Status = "pending"
	}
	for _, kind := range []string{form, report} {
		for index, doc := range docs {
			if doc.Kind == kind {
				queue = append(queue, index)
				prioritized[index] = true
				break
			}
		}
	}
	for index := range docs {
		if !prioritized[index] {
			queue = append(queue, index)
		}
	}
	if err := progress(ReviewingMaterials, states, len(docs)); err != nil {
		return nil, err
	}
	var reviewErr error
	for next, active := 0, 0; next < len(queue) || active > 0; {
		for next < len(queue) && active < limit {
			index := queue[next]
			cached, hit, err := loadDocumentReview(ctx, store, keys, index, docs[index].Kind)
			if err != nil {
				return nil, err
			}
			if hit {
				result := documentReviewResult{index: index, checks: cached.Checks,
					industryType: cached.IndustryType, windowCoverage: cached.WindowCoverage}
				if err := recordDocumentReview(ctx, result, docs, verified, states, batch, nil, keys, progress); err != nil {
					return nil, err
				}
				next++
				if next < len(queue) || active != 0 {
					independent.startEarlyComparison(ctx, docs, verified, unit, store)
				}
				continue
			}
			if errors.Is(reviewErr, ErrModelBatchBudget) && !canNarrowModelRequest(reviewErr) {
				// 保留可复用的单件检查点，额度不足后不再调度新的外送请求。
				next++
				continue
			}
			grouped, err := useGroupedReview(ctx, store, documentScope(keys, index), groupInitialReview(docs[index]))
			if err != nil {
				return nil, err
			}
			states[index].Status = "reviewing"
			batch.Materials = slices.Clone(states)
			if err := progress(ReviewingMaterials, batch.Materials, len(docs)); err != nil {
				return nil, err
			}
			next++
			active++
			workers.Go(func() {
				result := independent.reviewOneDocument(ctx, index, docs[index], unit, grouped,
					documentScope(keys, index), store, events)
				workerResults[index] = &result
				select {
				case events <- documentReviewEvent{index: index, result: &result}:
				case <-ctx.Done():
				}
			})
		}
		if active == 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return verified, ctx.Err()
		case event := <-events:
			if event.result == nil {
				state := &states[event.index]
				if event.status != "" {
					state.Status = event.status
				}
				state.ActiveGroup = event.activeGroup
				state.CompletedRules = event.completedRules
				state.TotalRules = event.totalRules
				batch.Materials = slices.Clone(states)
				if err := progress(ReviewingMaterials, batch.Materials, len(docs)); err != nil {
					cancel()
					return nil, err
				}
				continue
			}
			active--
			result := *event.result
			if errors.Is(result.err, ErrReviewCheckpoint) {
				cancel()
				return verified, result.err
			}
			if err := recordDocumentReview(ctx, result, docs, verified, states, batch, store, keys, progress); err != nil {
				cancel()
				return nil, err
			}
			if result.err == nil && (next < len(queue) || active != 0) {
				independent.startEarlyComparison(ctx, docs, verified, unit, store)
			}
			switch {
			case errors.Is(result.err, ErrModelBatchBudget):
				// 保留预算原因。调用次数用尽时无需继续尝试更小的请求。
				if !errors.Is(reviewErr, ErrModelBatchBudget) ||
					canNarrowModelRequest(reviewErr) && !canNarrowModelRequest(result.err) {
					reviewErr = result.err
				}
			case errors.Is(reviewErr, ErrModelBatchBudget):
			case IsReviewTimeout(result.err) || result.err != nil && !IsReviewTimeout(reviewErr) &&
				(reviewErr == nil || !errors.Is(result.err, ErrNoEvidence)):
				reviewErr = result.err
			}
		}
	}
	return verified, reviewErr
}

// reviewOneDocument 用途为独立推进一份材料，并按现有策略重试或转入分组续审。
// 参数 ctx、index、doc、unit、grouped、store、events 为任务、材料位置、原件、名录、分组路径、检查点和进度事件通道。
// 返回值 当前材料的完整单件结论或无法完成的原因。
func (d *DeepSeek) reviewOneDocument(ctx context.Context, index int, doc Document, unit Unit,
	grouped bool, scope string, store ReviewCheckpoints, events chan<- documentReviewEvent,
) documentReviewResult {
	if filingFormIsEmptyTemplate(doc) {
		return documentReviewResult{index: index, err: ErrNoEvidence}
	}
	windowCoverage := make(documentWindowCoverage)
	ctx = withAuditTraceMaterial(ctx, doc)
	ctx = withDocumentWindowCoverage(ctx, windowCoverage)
	notify := func(event documentReviewEvent) bool {
		select {
		case events <- event:
			return true
		case <-ctx.Done():
			return false
		}
	}
	result := BatchResult{}
	var err error
	grouped = grouped || d.groupDenseInitialReview(doc, unit)
	groupedReview := grouped
	if grouped {
		result, err = d.reviewDocumentGroups(ctx, doc, unit, scope, store, BatchResult{},
			groupProgressEvent(index, ctx, notify))
	} else {
		result, err = d.reviewDocumentDirect(ctx, doc, unit, false, store)
		var reasoningOnly reasoningOnlyOutputLimit
		// 定级报告只有推理、没有可审核正文时，直接缩小规则范围。
		skipWholeReportRetry := doc.Kind == report && errors.As(err, &reasoningOnly)
		if errors.Is(err, modelOutputLimit) && doc.Kind != form && !skipWholeReportRetry {
			if !notify(documentReviewEvent{index: index, status: "retrying"}) {
				return documentReviewResult{index: index, err: ctx.Err()}
			}
			result, err = d.reviewDocumentDirect(ctx, doc, unit, true, store)
		}
		if (doc.Kind == form || doc.Kind == report) && (recoverableGroupError(err) || canNarrowModelRequest(err)) {
			groupedReview = true
			if !notify(documentReviewEvent{index: index, status: "retrying"}) {
				return documentReviewResult{index: index, err: ctx.Err()}
			}
			if skipWholeReportRetry {
				ctx = withUsageScope(ctx, scope, "reasoning_only_limit")
			}
			result.WindowCoverage = windowCoverage
			result, err = d.reviewDocumentGroups(ctx, doc, unit, scope, store, result,
				groupProgressEvent(index, ctx, notify))
		}
	}
	var totalRules int
	if groupedReview {
		totalRules = len(catalog)
	}
	result.Checks = mergePrunedRuleChecks(ctx, doc.Kind, result.Checks)
	return documentReviewResult{index: index, checks: result.Checks, industryType: result.IndustryType,
		windowCoverage: windowCoverage, totalRules: totalRules, err: err}
}

// groupProgressEvent 用途为把分组续审状态发送给批次协调者。
// 参数 index、ctx、notify 为材料位置、任务上下文和进度事件发送器。
// 返回值 更新当前规则组时可调用的进度回调。
func groupProgressEvent(index int, ctx context.Context,
	notify func(documentReviewEvent) bool,
) groupProgress {
	return func(label string, done, total int) error {
		if !notify(documentReviewEvent{index: index, status: "reviewing", activeGroup: label,
			completedRules: done, totalRules: total}) {
			return ctx.Err()
		}
		return nil
	}
}

// reviewDocumentDirect 用途为直接执行一份材料的模型请求，由全局供应商名额控制实际并发。
// 参数 ctx、doc、unit、retry、store 为任务、原件、名录、是否增加输出预算和检查点。
// 返回值 经原文证据校验的单件结果或请求错误。
func (d *DeepSeek) reviewDocumentDirect(ctx context.Context, doc Document, unit Unit,
	retry bool, store ReviewCheckpoints,
) (BatchResult, error) {
	if d.provider == nil && store != nil {
		if err := store.BeforeRequest(ctx); err != nil {
			return BatchResult{}, err
		}
	}
	return d.reviewDocument(d.withProviderLease(ctx, store), doc, unit, retry)
}

// documentScope 用途为获取当前材料分组所使用的业务检查点范围。
// 参数 keys、index 为可选材料指纹列表和当前下标。
// 返回值 存储可用时返回真实材料指纹，纯内存审核时返回空。
func documentScope(keys []string, index int) string {
	if index < 0 || index >= len(keys) {
		return ""
	}
	return keys[index]
}

// loadDocumentReview 用途 读取已核验的单件检查点。
// 参数 ctx、store、keys、index、kind 为执行上下文、可选存储、指纹、原件位置和材料类别。
// 返回值 已核验的单件结论和可选行业、是否命中及存储错误。
func loadDocumentReview(ctx context.Context, store ReviewCheckpoints, keys []string,
	index int, kind string,
) (BatchResult, bool, error) {
	if store == nil {
		return BatchResult{}, false, ctx.Err()
	}
	if index < 0 || index >= len(keys) {
		// 缺少该材料的检查点指纹时按未命中处理，避免调用方长度不匹配导致批次中断。
		return BatchResult{}, false, ctx.Err()
	}
	cached, hit, err := store.Load(ctx, keys[index])
	if cached.WindowCoverageVersion != windowCoverageVersion {
		cached.WindowCoverage = nil
	}
	return cached, hit && reusableRuleChecks(cached.Checks, documentRules(kind)), err
}

// recordDocumentReview 用途 保存成功单件并更新按原件顺序排列的逐件处理进度。
// 参数 ctx、result、docs、verified、states 为当前执行上下文、单件结果、原件和逐件状态，
// batch、store、keys、progress 为批次结果、可选检查点、指纹及进度回调。
// 返回值 状态或检查点写入错误。
func recordDocumentReview(ctx context.Context, result documentReviewResult, docs []Document,
	verified []reviewedDocument, states []MaterialReview, batch *BatchResult,
	store ReviewCheckpoints, keys []string, progress BatchProgress,
) error {
	index, checks := result.index, result.checks
	if result.err == nil && store != nil && index >= 0 && index < len(keys) &&
		reusableRuleChecks(checks, documentRules(docs[index].Kind)) {
		checkpoint := BatchResult{Checks: checks, IndustryType: result.industryType,
			WindowCoverage: result.windowCoverage, WindowCoverageVersion: windowCoverageVersion}
		if err := store.Save(ctx, keys[index], checkpoint); err != nil {
			return err
		}
	}
	applyDocumentReview(result, docs, verified, states)
	batch.Materials = slices.Clone(states)
	return progress(ReviewingMaterials, batch.Materials, len(docs))
}

// applyDocumentReview 用途 在批次内归并已核验的单件结果和状态。
// 参数 result、docs、verified、states 为单件结果、原件、已核验结果及逐件状态。
// 返回值 无。
func applyDocumentReview(result documentReviewResult, docs []Document,
	verified []reviewedDocument, states []MaterialReview,
) {
	index, checks := result.index, result.checks
	if result.err == nil {
		verified[index] = reviewedDocument{doc: docs[index], checks: checks,
			industryType: result.industryType, windowCoverage: result.windowCoverage}
	} else if len(checks) != 0 {
		verified[index] = reviewedDocument{doc: docs[index], checks: checks, windowCoverage: result.windowCoverage}
	}
	state := materialOutcome(docs[index], checks, result.err)
	totalRules := result.totalRules
	if totalRules == 0 {
		totalRules = states[index].TotalRules
	}
	if totalRules != 0 {
		state.TotalRules, state.CompletedRules = totalRules, len(checks)
	}
	states[index] = state
}

// reviewDocument 用途 按原件类别使用一份原件的脱敏文字摘录审核。
// 参数 ctx、doc、unit 为本轮上下文、单件原件和可信名录，retry 表示增加输出预算。
// 返回值 该文档适用的核验结果、可选行业或模型错误。
func (d *DeepSeek) reviewDocument(ctx context.Context, doc Document, unit Unit, retry bool) (BatchResult, error) {
	sources, truncated := prepareAISources(doc)
	sources = d.phase2Sources(sources)
	if len(sources) == 0 {
		checks, err := unreadableTextChecks(doc)
		return BatchResult{Checks: checks}, err
	}
	rules := requestedDocumentRules(ctx, doc.Kind)
	input, err := d.requestBodyForRules(sources, unit, doc.Kind, truncated, rules)
	if err != nil {
		return BatchResult{}, err
	}
	switch {
	case retry:
		input, err = d.increaseOutputBudget(input)
	case doc.Kind == report && strings.EqualFold(path.Ext(doc.FileName), ".doc"):
		input, err = d.expandLegacyReportOutputBudget(input)
	}
	if err != nil {
		return BatchResult{}, err
	}
	return d.completeReview(ctx, ReviewingMaterials, input, sources, rules)
}

// materialOutcome 记录单件处理状态，避免向列表接口输出原始模型响应。
// 参数 doc、checks、err 为单件材料、已核验结果和执行错误。
// 返回值 可存储和展示的单件审核记录。
func materialOutcome(doc Document, checks []Result, err error) MaterialReview {
	result := MaterialReview{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		ScopeID: doc.ScopeID, Status: "reviewed"}
	switch {
	case errors.Is(err, ErrNoEvidence):
		result.Status = "unreadable"
		if filingFormIsEmptyTemplate(doc) {
			result.FailureReason = filingEmptyTemplateMessage
		}
	case err != nil:
		result.Status = "failed"
		result.FailureReason = ModelFailureMessage(err)
	}
	for _, check := range checks {
		switch check.Status {
		case "fail":
			result.FailedChecks++
		case "manual":
			result.ManualChecks++
		}
	}
	return result
}

// maskedUnit 用途 对模型需要比对的单位名录字段脱敏。
// 参数 unit 为备案当前绑定的可信单位。
// 返回值 当前审核使用的单位名称和统一社会信用代码。
func maskedUnit(unit Unit) Unit {
	return Unit{Name: maskPersonalData(unit.Name), Code: maskPersonalData(unit.Code)}
}

// ErrSummaryIncomplete 表示终审分组未全部完成，但可发布已有结论供人工复核。
var ErrSummaryIncomplete = errors.New("汇总终审未全部完成")

// summarizeReviews 使用已完成的单件和跨材料审核汇总，终审中断时保留有效结论。
// 参数 ctx、files、unit、store 为批次上下文、前序结论、名录和检查点存储。
// 返回值 终审结论，部分完成时附带 ErrSummaryIncomplete，其他执行错误原样返回。
func (d *DeepSeek) summarizeReviews(ctx context.Context, files []reviewedDocument, unit Unit, store ReviewCheckpoints) ([]Result, error) {
	files = slices.DeleteFunc(slices.Clone(files), func(file reviewedDocument) bool {
		return file.doc.Kind != form && file.doc.Kind != report
	})
	if d.config.OptimizeTerminalSummary {
		files = identifyPriorTerminalFindings(files)
	}
	confirmed := confirmedSummaryFindings(files)
	if d.config.TerminalCodeMerge {
		// 纯代码终审：只在前序结论完整且可复核时跳过模型，否则回退模型路径。
		if merged, ready := terminalCodeMergeSafe(files, confirmed); ready {
			return merged, nil
		}
	}
	readable := slices.DeleteFunc(slices.Clone(files), func(item reviewedDocument) bool {
		return len(item.checks) == 0
	})
	reviews, sources := summarySources(readable)
	sources = appendSummaryTopologyAssetSources(readable, sources)
	if d.board == nil {
		sources = d.appendLocalAuditSummarySources(readable, sources)
	}
	requestFindings := redactSummaryCertificateNumbers(files, reviews, sources, confirmed)
	plan := d.planTerminalSummary(files, Rules())
	rules, reused := plan.semantic, plan.deterministic
	ctx = withTerminalSummaryRoute(ctx, plan.dateRoute)
	rules, reused = settledTerminalRules(ctx, rules, reused)
	// 本地复用不足以覆盖完整目录时，不能把“无需终审”误判为已完成。
	rules = completeSummaryRules(rules, reused)
	var results []Result
	var err error
	if len(rules) != 0 {
		results, err = d.requestSummary(ctx, reviews, sources, rules, requestFindings, unit, store)
	}
	providerUnavailable := (errors.Is(err, modelUnavailable) || errors.Is(err, modelRateLimited)) &&
		ctx.Err() == nil && !errors.Is(err, ErrReviewCheckpoint)
	retainForProviderFailure := providerUnavailable &&
		(len(confirmed) > 0 || len(reused) > 0 || hasProvenDocumentIssue(files))
	if !errors.Is(err, ErrSummaryIncomplete) && (errors.Is(err, ErrModelBatchBudget) || retainForProviderFailure) {
		err = errors.Join(ErrSummaryIncomplete, err)
	}
	if err != nil && !errors.Is(err, ErrSummaryIncomplete) {
		return results, err
	}
	items := make(map[string]Result, len(catalog))
	for _, result := range results {
		items[result.RuleID] = result
	}
	putRuleResults(items, reused)
	results = orderedRules(items, catalog)
	if errors.Is(err, ErrSummaryIncomplete) {
		results = retainIncompleteSummary(results, files)
	}
	preserveDocumentIssues(results, files)
	preserveIndividualFindings(results, files)
	for index, current := range results {
		finding, known := confirmed[current.RuleID]
		if !known {
			continue
		}
		if current.RuleID == "classification_date" {
			results[index] = mergeDateResults(finding, current)
			continue
		}
		if current.Status == "manual" && current.Message != invalidEvidenceMessage && current.Message != "" {
			current.Message = "待核事项 " + current.Message
			finding = mergeProvenIssues(finding, current)
		} else if current.Status == "fail" {
			finding = mergeProvenIssues(finding, current)
		}
		if current.RuleID == "assets" {
			preserveMergedTopology(&finding, current)
		}
		results[index] = finding
	}
	preserveFilingDateConflicts(results, files)
	preserveTopologyReviews(results, files)
	guardReportedLevelComparison(results, files)
	finalizeFilingResults(results, sources)
	preserveVerifiedFilingDateCoverage(results, files)
	preserveVerifiedPersonnel(results, files)
	return results, err
}

// requestSummary 用途 请求完整终审，记录截断和已核验结果，仅对缺项规则分组续审。
// 参数 ctx、reviews、sources、rules、confirmed、unit、store 分别为任务、前序结论、证据、待核规则、已确认问题、名录和检查点。
// 返回值 已通过校验的终审项及模型、检查点或任务中断原因。
func (d *DeepSeek) requestSummary(ctx context.Context, reviews []summaryFile, sources []preparedSource,
	rules []Rule, confirmed map[string]Result, unit Unit, store ReviewCheckpoints,
) ([]Result, error) {
	sources = markSummaryAssetContext(sources, rules)
	reviews, sources = compactSummaryEvidence(reviews, sources)
	instructions := auditSystemPrompt
	if len(rules) != len(catalog) {
		var retained map[string]bool
		reviews, retained = selectGroupReviews(reviews, rules)
		sources = slices.DeleteFunc(slices.Clone(sources), func(source preparedSource) bool {
			return source.Prompt.RuleID != "" && !retained[source.Prompt.ID] &&
				!slices.ContainsFunc(rules, func(rule Rule) bool { return source.Prompt.supportsRule(rule.ID) })
		})
	}
	input := newSummaryInput("", rules, unit, reviews, sources, confirmed)
	sources = d.phase2SummarySources(&input, sources)
	input.LocalChecks = d.phase2PromptLocalChecks(sources, rules)
	input.PendingChecks = d.pendingAuditChecks(sources, rules, pendingSummary, nil, nil)
	ctx = withExpectedCheckKeys(ctx, pendingCheckKeys(input.PendingChecks))
	if len(input.LocalChecks) != 0 {
		instructions += localAuditScopePrompt
	}
	instructions += summaryAssetContextPrompt(sources, rules) + summaryReportDataContextPrompt(sources, rules)
	instructions += summaryPromptForRules(rules) + d.terminalSummarySourcePrompt(sources)
	instructions += d.terminalSummaryObligationsPrompt(rules) + pendingAuditPrompt
	original, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	payload, err := marshalSummaryInput(input)
	if err != nil {
		return nil, err
	}
	inputSpec := completionInput{d.config.Model, d.config.ReasoningEffort, d.outputBudget(SummarizingReview),
		[]aiMessage{{"system", d.phase2ModelPrompt(instructions)}, {"user", string(original)}},
		map[string]string{"type": "json_object"}}
	// 按原配置计算指纹，让新档位继续复用同一证据的历史终审检查点。
	scopeWire, err := json.Marshal(inputSpec)
	if err != nil {
		return nil, err
	}
	inputSpec.ReasoningEffort = d.reasoningForRules(SummarizingReview, rules)
	inputSpec.Messages[1].Content = string(payload)
	request, err := json.Marshal(inputSpec)
	if err != nil {
		return nil, err
	}
	var results []Result
	scope, err := summaryFingerprint(d.Profile(), scopeWire, sources)
	if err != nil {
		return nil, err
	}
	partialKey, err := fingerprint(checkpointProtocol, "summary-partial", scope)
	if err != nil {
		return nil, err
	}
	accepted := make(map[string]Result, len(rules))
	var resumeGroups bool
	if store != nil {
		saved, hit, err := store.Load(ctx, partialKey)
		if err != nil {
			return nil, err
		}
		if hit {
			resumeGroups = true
			putRuleResults(accepted, saved.Checks)
			results = orderedRules(accepted, rules)
		}
	}
	const earlySummaryGroupBytes = 64 << 10
	plannedGroups := resumeGroups || len(payload) > summaryInputLimit ||
		(len(rules) > 3 && (len(payload) >= earlySummaryGroupBytes || complexSummaryMaterials(reviews))) ||
		shouldSeparateSummaryAssetsData(input, inputSpec.MaxTokens)
	grouped, err := useGroupedReview(ctx, store, scope, plannedGroups)
	if err == nil && !grouped {
		callCtx := withUsageScope(ctx, scope, "")
		err = d.runConversationRequest(callCtx, SummarizingReview, request, store, func(raw []byte) (bool, error) {
			items, validationErr := d.validateTerminalSummaryItems(raw, sources, rules)
			evidenceRejected := hasInvalidReviewEvidence(items) || errors.Is(validationErr, errTerminalSummaryReference)
			putCorrectedRuleResults(accepted, items)
			results = orderedRules(accepted, rules)
			if len(results) == len(rules) {
				return evidenceRejected, nil
			}
			if len(results) != 0 {
				// 已核验项交给缺项调度，避免原范围格式重试再次提交这些规则。
				return evidenceRejected, errSummaryPartiallyVerified
			}
			if validationErr == nil {
				validationErr = modelIncomplete
			}
			return evidenceRejected, validationErr
		})
		if saveErr := saveSummaryProgress(ctx, store, partialKey, results, err); saveErr != nil {
			return results, saveErr
		}
	}
	if len(results) == len(rules) && len(rules) != 0 {
		return results, nil
	}
	// 单图补审超时后，无法确认上游是否已执行，留待人工判断。
	if ctx.Value(summaryStopAfterTimeoutKey) == true && IsReviewTimeout(err) {
		return results, errors.Join(ErrSummaryIncomplete, err)
	}
	if ctx.Err() == nil && (grouped || errors.Is(err, modelOutputLimit) || errors.Is(err, modelTimeout) ||
		errors.Is(err, modelInvalid) || errors.Is(err, modelIncomplete) || canNarrowModelRequest(err)) {
		grouped = true
		missing := slices.DeleteFunc(slices.Clone(rules), func(rule Rule) bool { return accepted[rule.ID].RuleID != "" })
		var followup []Result
		reason := summaryGroupReason(resumeGroups, err)
		followup, err = d.summarizeGroups(withUsageScope(ctx, scope, reason),
			reviews, sources, missing, confirmed, unit, scope, store)
		putRuleResults(accepted, followup)
		results = orderedRules(accepted, rules)
	}
	if err == nil && len(results) != len(rules) {
		return results, errors.Join(ErrSummaryIncomplete, modelIncomplete)
	}
	var failure modelFailure
	deadline := errors.Is(ctx.Err(), context.DeadlineExceeded) &&
		(errors.Is(err, context.DeadlineExceeded) || errors.Is(err, modelTimeout))
	if deadline || !errors.Is(ctx.Err(), context.Canceled) && IsReviewTimeout(err) {
		return results, errors.Join(ErrSummaryIncomplete, err)
	}
	if grouped && !errors.Is(ctx.Err(), context.Canceled) && errors.As(err, &failure) {
		return results, errors.Join(ErrSummaryIncomplete, err)
	}
	return results, err
}

// summaryGroupReason 说明终审为什么开始按组请求。
// 参数 resumed、err 分别为是否恢复旧计划和整批调用的结果。
// 返回值 可用于调用日志的调度原因，首发即分组时为空。
func summaryGroupReason(resumed bool, err error) string {
	switch {
	case resumed:
		return "resume"
	case IsReviewTimeout(err):
		return "timeout"
	case errors.Is(err, modelOutputLimit):
		return "output_limit"
	case errors.Is(err, modelIncomplete):
		return "missing_rules"
	case errors.Is(err, modelInvalid):
		return "format"
	case canNarrowModelRequest(err):
		return "token_budget"
	default:
		return ""
	}
}

// hasProvenDocumentIssue 用途 判断前序材料是否已有可独立发布的缺陷。
// 参数 files 为已核验来源的单件与跨材料审核结果。
// 返回值 至少一个失败项拥有有效原件证据时为真。
func hasProvenDocumentIssue(files []reviewedDocument) bool {
	return slices.ContainsFunc(files, func(file reviewedDocument) bool {
		return slices.ContainsFunc(file.checks, func(check Result) bool {
			return check.Status == "fail" && check.Message != invalidEvidenceMessage && hasAuditProof(check)
		})
	})
}

// retainIncompleteSummary 保留完成的终审项，使用前序证据补充尚未完成的规则。
// 参数 results、files 为终审分组结果及已核验的单件和跨材料结果。
// 返回值 按目录排序的检查项，尚无足够结论的规则保留人工核实状态。
func retainIncompleteSummary(results []Result, files []reviewedDocument) []Result {
	items := make(map[string]Result, len(catalog))
	putRuleResults(items, results)
	for _, rule := range catalog {
		if _, ok := items[rule.ID]; ok {
			continue
		}
		retained := Result{RuleID: rule.ID, Status: "manual", Message: incompleteSummaryMessage}
		var preceding evaluation
		for _, file := range files {
			for _, check := range file.checks {
				if check.RuleID != rule.ID || check.Message == invalidEvidenceMessage || len(check.Evidence) == 0 {
					continue
				}
				switch {
				case check.Status == "fail" && retained.Status == "fail":
					retained = mergeProvenIssues(retained, check)
				case check.Status == "fail":
					retained = check
				case retained.Status == "manual":
					preceding.addEvidence(check.Evidence...)
					if check.Status == "manual" && check.Message != "" && !slices.Contains(preceding.Notes, check.Message) {
						preceding.Notes = append(preceding.Notes, check.Message)
					}
				}
			}
		}
		if retained.Status == "manual" {
			retained.Evidence = preceding.Evidence
			if len(preceding.Notes) > 0 {
				retained.Message += "\n前序审核意见 " + preceding.Notes[0]
			}
		}
		items[rule.ID] = retained
	}
	return orderedRules(items, catalog)
}

// terminalCodeMergeSafe 用途 在纯代码终审前确认前序结论足以替代模型终审，否则回退模型路径。
// 参数 files 为逐件与比较后的材料，confirmed 为比较阶段已证实的失败项。
// 返回值 可安全发布的确定性终审结果；任一材料存在缺项、无据结论或待核图像时为假。
func terminalCodeMergeSafe(files []reviewedDocument, confirmed map[string]Result) ([]Result, bool) {
	var readable []reviewedDocument
	for _, file := range files {
		if file.doc.Kind != form && file.doc.Kind != report {
			continue
		}
		if file.doc.UnreadableReason != "" || len(file.doc.VisualGaps) != 0 ||
			len(pendingVisualImages(file)) != 0 {
			return nil, false
		}
		// 完全没有逐件结论时沿用原纯代码终审的待核占位；只有部分规则回执时回退模型补齐。
		if len(file.checks) != 0 && !reusableRuleChecks(file.checks, documentRules(file.doc.Kind)) {
			return nil, false
		}
		for _, check := range file.checks {
			switch check.Status {
			case "pass", "fail", "not_applicable":
				if !hasAuditProof(check) {
					return nil, false
				}
			case "manual":
				if strings.TrimSpace(check.Message) == "" {
					return nil, false
				}
			default:
				return nil, false
			}
		}
		readable = append(readable, file)
	}
	if len(readable) == 0 {
		return nil, false
	}
	for ruleID, finding := range confirmed {
		if ruleID == "" || finding.RuleID == "" || !hasAuditProof(finding) {
			return nil, false
		}
	}
	merged := terminalCodeMerge(files, confirmed)
	if len(merged) != len(catalog) {
		return nil, false
	}
	for _, check := range merged {
		if hasAuditProof(check) {
			continue
		}
		if check.Status == "manual" && strings.TrimSpace(check.Message) != "" {
			continue
		}
		return nil, false
	}
	return merged, true
}

// terminalCodeMerge 用途 在纯代码终审中保留比较阶段已确认的失败项。
// 参数 files 为逐件/比较结果，confirmed 为已有证据的失败项。
// 返回值 按目录排列且 confirmed 不丢失的终审结论。
func terminalCodeMerge(files []reviewedDocument, confirmed map[string]Result) []Result {
	results := retainedTimedOutChecks(files)
	items := make(map[string]Result, len(catalog))
	putRuleResults(items, results)
	for ruleID, finding := range confirmed {
		current, known := items[ruleID]
		if !known || current.Status != "fail" {
			items[ruleID] = finding
			continue
		}
		items[ruleID] = mergeProvenIssues(current, finding)
	}
	return orderedRules(items, catalog)
}

// retainedTimedOutChecks 用途 在续审次数用尽时保留中断前完成的单件及可独立核实的问题。
// 参数 files 为截至中断时的原件审核记录。
// 返回值 仍按规则目录排列并保留实际拓扑观察的逐项结果。
func retainedTimedOutChecks(files []reviewedDocument) []Result {
	results := retainIncompleteSummary(nil, files)
	preserveDocumentIssues(results, files)
	preserveIndividualFindings(results, files)
	preserveReportGradeConflicts(results, files)
	preserveFilingDateConflicts(results, files)
	preserveTopologyReviews(results, files)
	guardReportedLevelComparison(results, files)
	_, sources := summarySources(files)
	finalizeFilingResults(results, sources)
	return results
}

// completeReview 用途 提交本轮审核并核验模型正文中的规则和引用。
// 参数 ctx、stage、request、sources、rules 为任务上下文、阶段、请求、真实依据和适用规则。
// 返回值 已核验的规则结论、可选行业或模型错误。
func (d *DeepSeek) completeReview(ctx context.Context, stage string,
	request []byte, sources []preparedSource, rules []Rule,
) (BatchResult, error) {
	var results []Result
	var industry string
	_, err := d.complete(withUsageStage(ctx, stage), request, func(raw []byte) (bool, error) {
		var validationErr error
		if len(rules) == len(catalog) {
			results, validationErr = validateAIItems(raw, sources, true)
		} else {
			results, validationErr = validateScopedItems(raw, sources, rules)
		}
		if validationErr == nil {
			industry = verifiedFilingIndustry(raw, sources)
			if !reusableRuleChecks(results, rules) {
				validationErr = modelIncomplete
			}
		}
		return slices.ContainsFunc(results, func(item Result) bool {
			return item.Message == invalidEvidenceMessage
		}), validationErr
	})
	if len(results) != 0 && stage == ReviewingMaterials {
		single := singleMaterialSources(sources)
		for i := range results {
			results[i].SingleMaterial = single
		}
		recordDocumentWindowCoverage(ctx, sources, results)
	}
	return BatchResult{Checks: results, IndustryType: industry}, err
}

// summarySources 为本批次的已核验出处及可定位分项原文编号，不传递会话历史或原图。
// 参数 files 为本次逐件审核的可信结果。
// 返回值 终审用的单件结论和批次内可引用的出处。
func summarySources(files []reviewedDocument) ([]summaryFile, []preparedSource) {
	var reports []summaryFile
	var sources []preparedSource
	index := make(map[Evidence]string)
	owners := make(map[materialKey]Document, len(files))
	matrices := make(map[materialKey]map[string]*matrixCell)
	combined := make(map[materialKey]bool)
	for _, file := range files {
		key := file.doc.materialKey()
		owners[key] = file.doc
		if key.scopeID != "" {
			combined[materialKey{attachmentID: key.attachmentID, fileName: key.fileName}] = true
		}
		for _, line := range file.doc.Lines {
			if file.doc.Kind == report && line.Matrix != nil {
				if matrices[key] == nil {
					matrices[key] = make(map[string]*matrixCell)
				}
				matrices[key][line.Location] = line.Matrix
			}
		}
	}
	for _, file := range files {
		report := summaryFile{attachmentID: file.doc.AttachmentID, Name: maskPersonalData(file.doc.FileName),
			Category: file.doc.Kind, ScopeID: file.doc.ScopeID}

		for _, check := range file.checks {
			if check.RuleID == "assets" {
				report.TopologyStatus = check.TopologyStatus
			}
			citations := make([]aiCitation, 0, len(check.Evidence))
			for _, ref := range check.Evidence {
				if isTopologyOCRHint(ref) {
					continue // 原始标签已用于续审，终审沿用已核结论和定位。
				}
				id, ok := index[ref]
				if !ok {
					key := ref.materialKey()
					owner, known := owners[key]
					if !known && (key.scopeID != "" || combined[key]) {
						continue
					}
					entry := aiSource(len(sources)+1, owner, ref.Location)
					entry.Prompt.Text = maskPersonalData(ref.Quote)
					entry.Prompt.Matrix = matrices[key][ref.Location]
					if ref.Kind == "image" || ref.Kind == "image_location" {
						entry.Prompt.Kind, entry.Prompt.RuleID = ref.Kind, check.RuleID
						entry.Prompt.CertificateTechnology = certificateImageTechnology(owner, ref.Location)
					}
					if strings.HasPrefix(ref.Kind, certificateImageKind) {
						certificate := filingReferenceSource(owner, filingSourceReference{"filing_certificate", ref})
						certificate.Prompt.ID = entry.Prompt.ID
						entry = certificate
					}
					entry.Ref = ref
					sources = append(sources, entry)
					id = entry.Prompt.ID
					index[ref] = id
				}
				citations = append(citations, aiCitation{SourceID: id})
			}
			report.Checks = append(report.Checks, aiItem{RuleID: check.RuleID, Status: check.Status,
				Message: maskPersonalData(check.Message), Evidence: citations})
		}
		reports = append(reports, report)
	}
	sources = appendFilingSources(files, sources, index)
	sources = appendBusinessSources(files, sources, index)
	sources = appendDateSources(files, sources, index)
	sources = appendReportGradeSources(files, sources, index)
	sources = appendSummaryReportDataSources(files, sources, index)
	return reports, bindSemanticSummarySources(files, sources)
}

// appendDateSources 补充定位明确的日期，供终审核对同一对象及表内日期顺序。
// 参数 files、sources、index 为本批材料、已有来源和出处编号。
// 返回值 补充日期来源后的引用表。
func appendDateSources(files []reviewedDocument, sources []preparedSource, index map[Evidence]string) []preparedSource {
	for _, file := range files {
		fields := collect([]Document{file.doc})[file.doc.Kind]
		for _, field := range []string{"classification_date", "commission_date", "form_filled_date"} {
			_, refs := valuesFor(fields[field], dateValue)
			for _, ref := range refs {
				if _, exists := index[ref]; exists || len(sources) >= 200 {
					continue
				}
				entry := aiSource(len(sources)+1, file.doc, ref.Location)
				entry.Prompt.Text, entry.Prompt.RuleID = ref.Quote, "classification_date"
				entry.Ref = ref
				index[ref] = entry.Prompt.ID
				sources = append(sources, entry)
			}
		}
	}
	return sources
}

// appendReportGradeSources 用途为保留报告全文中可定位的等级声明及底纹，供终审比对。
// 参数 files、sources、index 为本批原件、已有来源和出处编号。
// 返回值 补充等级来源后的引用表。
func appendReportGradeSources(files []reviewedDocument, sources []preparedSource,
	index map[Evidence]string,
) []preparedSource {
	for _, file := range files {
		if file.doc.Kind != report {
			continue
		}
		grades, text := reportLevelLines(file.doc), maskedLineTexts(file.doc.Lines)
		rationale := reportProtectionRationale(file.doc)
		layout := protectionSummaryPositions(file.doc, grades, rationale)
		added := 0
		for _, position := range layout {
			line := file.doc.Lines[position]
			if added >= 24 || len(sources) >= 200 {
				break
			}
			marked := line.Matrix != nil && line.Matrix.DirectFill != "" &&
				!strings.EqualFold(line.Matrix.DirectFill, "FFFFFF")
			entry := aiSource(len(sources)+1, file.doc, line.Location)
			entry.Prompt.Text = evidenceQuote(text[position])
			entry.Prompt.Matrix, entry.Prompt.RuleID = line.Matrix, "protection_level"
			entry.Prompt.ProtectionContext = rationale[position] != 0
			entry.Ref.Quote = entry.Prompt.Text
			if id, exists := index[entry.Ref]; exists {
				if rationale[position] != 0 {
					for i := range sources {
						if sources[i].Prompt.ID == id {
							sources[i].Prompt.ProtectionContext = true
							break
						}
					}
				}
				continue
			}
			if entry.Ref.Quote == "" && !marked {
				continue
			}
			index[entry.Ref] = entry.Prompt.ID
			sources = append(sources, entry)
			added++
		}
	}
	return sources
}

// appendBusinessSources 用途为将可定位的三处业务原文带入材料对照和终审。
// 参数 files、sources、index 为本批原件、已有来源和出处编号。
// 返回值 补充业务来源后的引用表。
func appendBusinessSources(files []reviewedDocument, sources []preparedSource, index map[Evidence]string) []preparedSource {
	positions := make(map[string]int, len(sources))
	for n, source := range sources {
		positions[source.Prompt.ID] = n
	}
	for _, file := range files {
		counts := make(map[string]int)
		keptCloudRole := false
		for _, passage := range businessPassages(file.doc) {
			ref := passage.value.source
			id, exists := index[ref]
			// 每份报告可为云角色独立保留一处 R10 原文，避免通用来源额度已满时丢掉这项关联。
			cloudRole := !keptCloudRole && passage.section == systemService && summaryCloudRoleText(ref.Quote)
			hasRoom := counts[passage.section] < 3 && (exists || len(sources) < 200)
			if ref.Quote == "" || !hasRoom && !cloudRole {
				continue
			}
			counts[passage.section]++
			keptCloudRole = keptCloudRole || cloudRole
			if exists {
				sources[positions[id]].Prompt.BusinessSection = passage.section
				continue
			}
			entry := aiSource(len(sources)+1, file.doc, ref.Location)
			entry.Prompt.Text = ref.Quote
			entry.Prompt.BusinessSection = passage.section
			entry.Prompt.RuleID = "business_description"
			entry.Ref = ref
			index[ref] = entry.Prompt.ID
			positions[entry.Prompt.ID] = len(sources)
			sources = append(sources, entry)
		}
	}
	return sources
}

// preserveDocumentIssues 用途 将单件已核验的报告缺陷和待复核问题传入终审。
// 参数 results 和 files 分别为终审核验结果和真实的单件检查。
// 返回值 无。存在多份原件时保留各自的独立问题和引文。
func preserveDocumentIssues(results []Result, files []reviewedDocument) {
	for i := range results {
		result := &results[i]
		for _, file := range files {
			if file.doc.Kind != report && file.doc.Kind != form {
				continue
			}
			for _, check := range file.checks {
				if check.RuleID != result.RuleID ||
					check.Message == invalidEvidenceMessage || len(check.Evidence) == 0 {
					continue
				}
				headingOnly := onlyResponsibilityHeadings(check)
				if check.Status != "fail" && (check.Status != "manual" || !headingOnly) {
					continue
				}
				provenIssue := file.doc.Kind == report && !headingOnly || preservesIndependentCertificateDefect(file.doc, check)
				switch {
				case result.Status == "pass" || result.Status == "not_applicable" || result.Message == invalidEvidenceMessage:
					*result = check
					if !provenIssue {
						result.Status = "manual"
					}
				case provenIssue && result.Status != "fail":
					*result = mergeProvenIssues(check, *result)
				default:
					if headingOnly && !strings.HasPrefix(check.Message, "【待核实】") {
						check.Message = "【待核实】" + check.Message
					}
					*result = mergeProvenIssues(*result, check)
				}
			}
		}
	}
}

// preserveVerifiedComparisons 用途为保留已由双方原文证实的跨材料矛盾。
// 参数 results 为终审结论，files 为本次各材料的已核验结果。
// 返回值 无。
func preserveVerifiedComparisons(results []Result, files []reviewedDocument) {
	for i, result := range results {
		for _, file := range files {
			for _, check := range file.checks {
				if check.RuleID == result.RuleID && check.CrossMaterial {
					if results[i].Status == "fail" {
						check = mergeProvenIssues(check, results[i])
					}
					results[i] = check
				}
			}
		}
	}
}

// preserveFilingDateConflicts 用途 保留备案表定级时间与填表日期的实填证据及明确差异。
// 参数 results 为终审结论，files 为本次审核所依据的原件。
// 返回值 无。
func preserveFilingDateConflicts(results []Result, files []reviewedDocument) {
	index := slices.IndexFunc(results, func(check Result) bool { return check.RuleID == "classification_date" })
	if index < 0 {
		return
	}
	for _, file := range files {
		if file.doc.Kind != form {
			continue
		}
		var outcome evaluation
		evaluateFilingFormDates(&outcome, []Document{file.doc})
		if len(outcome.Failed) == 0 {
			preserveFilingDateReadings(&results[index], file.doc, outcome)
			continue
		}
		confirmed := Result{RuleID: "classification_date", Status: "fail",
			Message: strings.Join(outcome.Failed, "。") + "。", Evidence: outcome.Evidence}
		if finding, known := filingDateConflictFinding(outcome); known {
			confirmed.findings = []reviewFinding{finding}
		}
		results[index] = mergeDateResults(confirmed, results[index])
	}
}

// preserveReportGradeConflicts 用途为防止终审遗漏本地复算确认的定级矩阵及等级矛盾。
// 参数 results 为终审结论，files 为本次材料和单件结果。
// 返回值 无。
func preserveReportGradeConflicts(results []Result, files []reviewedDocument) {
	levelIndex := slices.IndexFunc(results, func(check Result) bool { return check.RuleID == "protection_level" })
	if levelIndex < 0 {
		return
	}
	var evidence evaluation
	var matrixNotes []string
	for _, file := range files {
		if file.doc.Kind != report {
			continue
		}
		var reportEvidence evaluation
		checkReportProtection(&reportEvidence, file.doc)
		evidence.Failed = append(evidence.Failed, reportEvidence.Failed...)
		evidence.addEvidence(reportEvidence.Evidence...)
		for _, note := range reportEvidence.Manual {
			table, code := "", ""
			switch {
			case strings.Contains(note, "表一"):
				table, code = "表一", "R09"
			case strings.Contains(note, "表二"):
				table, code = "表二", "R13"
			}
			if table == "" {
				continue
			}
			label := "【待核实】" + code + " " + maskPersonalData(file.doc.FileName) + " " + note
			if !slices.Contains(matrixNotes, label) {
				matrixNotes = append(matrixNotes, label)
			}
			for _, line := range file.doc.Lines {
				if strings.Contains(line.Text, table) && strings.Contains(line.Text, "矩阵") {
					evidence.addEvidence(file.doc.evidenceAt(line.Location, evidenceQuote(line.Text)))
					break
				}
			}
		}
	}
	if len(evidence.Failed)+len(matrixNotes) == 0 {
		return
	}
	current := results[levelIndex]
	confirmed := Result{RuleID: "protection_level", Status: "manual",
		Message: strings.Join(matrixNotes, "\n"), Evidence: evidence.Evidence}
	if len(evidence.Failed) == 0 {
		if current.Status == "pass" || current.Status == "not_applicable" {
			current.Status = "manual"
		}
		results[levelIndex] = mergeProvenIssues(current, confirmed)
		return
	}
	confirmed.Status = "fail"
	confirmed.Message = strings.Join(evidence.Failed, "。") + "。"
	if len(matrixNotes) != 0 {
		confirmed.Message += "\n" + strings.Join(matrixNotes, "\n")
	}
	if current.CrossMaterial {
		confirmed = mergeProvenIssues(current, confirmed)
	} else if current.Status == "fail" || current.Status == "manual" {
		confirmed = mergeProvenIssues(confirmed, current)
	}
	confirmed.Status = "fail"
	results[levelIndex] = confirmed
}

func completeSummaryRules(rules []Rule, reused []Result) []Rule {
	if len(rules) != 0 || len(reused) >= len(catalog) {
		return rules
	}
	covered := make(map[string]bool, len(reused))
	for _, item := range reused {
		covered[item.RuleID] = true
	}
	for _, rule := range catalog {
		if !covered[rule.ID] {
			rules = append(rules, rule)
		}
	}
	return rules
}
