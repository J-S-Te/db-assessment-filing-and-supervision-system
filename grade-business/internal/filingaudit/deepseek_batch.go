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
只有本件可承担且已有充分证据、无需跨材料确认时，才给该规则 pass。专家签字项通过须有对应签字图像，主管人员姓名及职责使用文字证据。
需跨材料比对的规则用【待比对】。单件结论为 manual 时也保留已核对字段的原文。优先记录对象、单位、日期和各类等级，
以及本件承载的网络性质、业务或服务范围、数据及流转、责任主体、新技术和备案证明字段。写清待比对的文件和字段。
报告自身的正文、图像、矩阵等尚未核实的事项用【待核实】。只有确认相关范围已完整覆盖，才可根据未出现的内容判定缺项。
textExcerptTruncated 为 true 时，按实际可见范围审查并指出未覆盖的内容。
可见空项、确属未填的占位或直接矛盾可以作为明确缺陷。摘录截断、未提供图像或表格不可读时，具体说明待核验范围。
审核备案表时，在本件完成行政区划代码的位数校验及隶属关系的勾选计数。` + filingDistrictCodeRule + `核对隶属关系全部选项，包括换行的县和其他。
仅列出选项、抽取结果出现普通括号或图像看不清时，视为勾选状态不明。单位类型、行业类别等其他栏的勾选不计入。
按同一个表三核对定级时间和填表日期，清晰且日期不同就判本件缺陷。两栏一致时记录已核对事实。缺少其他材料不影响这项表内核对。
投入运行日期、审核日期和专家评审日期不得代替填表日期。` + filingCoverDatesRule + `
备案表保留第 08 栏网络安全责任部门联系人姓名，定级报告保留 R05 直接负责的主管人员姓名，各自引用姓名和所在栏或句子。
跨材料姓名一致性留给汇总核对。职务称谓、部门写法和身份证号码不作为本项姓名一致性的前提。
备案表「网络服务情况」的服务对象按原件勾选核对。看到 ☑3 两者均包括，须记录这项实选及原文，解释为同时覆盖内部人员和社会公众。
服务范围是地理范围，按它自己的选中项单独记录。确认不了勾选符号时只说明读不到标记，不从选项排版猜测未勾选。
对表四云计算、大数据的「是／否」以及责任主体、服务模式、部署模式，逐栏读取明确选中的记号并分别保留引文。
来源 certificateImageFor 为 cloud 或 bigdata 时，表示对应证明栏的原件内嵌图位置。含文字的该类来源只证明图片存在；带图像的来源可继续核对内容。
仅当本件原文足以判断云计算和大数据均未采用时，备案证明规则才可给 not_applicable。`

const summaryReviewPrompt = `
本轮终审汇总定级报告、备案表及本批检出的专家意见和委托书，按 rules 输出列明的结论。fileReviews 是单件和跨材料核对结果，sources 是本轮可引用的已脱敏摘录及结构证据。
kind=image 是经过批准的图像区域的可见观察，只能用于其 ruleId 对应的核对，图像真实性继续交人工确认。
fileReviews 的 topologyStatus 是系统记录的图像核验状态。image_location 仅说明本地发现了内嵌图。certificateImageFor 标记原件证明栏内已附图片，只用于证明提供情况，图片内容另按经过批准的图像观察或对应独立证明核对。OCR补读标签只证明可见文字。连线、边界和定级范围依据实际图像观察核对。
已发现图像时依据实际状态写待送检、部分可读、未读清或请求失败。已取得观察时使用实际观察，原件存在时不要建议重新上传拓扑图。保留未验证的具体图文关系。
先用 sources 核对单件摘要中的事实，再判断跨材料是否一致。摘要、模板说明、选项标签和文件名不能替代实际填报值。
无标签的单件意见按实际文字及原件证据判断，证据不足时保留具体疑点和原位置。已证实的缺陷始终保留。
跨材料字段一致只能结清对应比对项。定级报告内部的明确缺陷、尚未核实的图像和不适用条件须分别保留。
对建议完善、明确缺陷及待核实事项分别判断。同一缺陷且一次补正能解决时合并并保留全部关联 R 编号和证据。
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
专家意见和委托书仅以 fileReviews 中实际识别的原件启用。确认是否指向当批对象，再比对各自实际填写的主体、日期和等级或授权事项。已检出的材料关联不清、不可读或证据不足时写明具体待核事项。仅有主材料中的附件声明时保留其字段核对，不能声称已审阅外件。

【逐项核对】
object_number。先分别核对表一 14、15，再核对编号。由“级别标签→对应数量单元格”读取数量，两个字段块的同名级别分别取值。
表一 14 核对二、三、四、五级数量之和是否等于本次对象总数。总数为 1 时，有且只能有一个分项填 1，其余三个均为 0。
按同一对象将该分项的级别与报告 R14 的最终安全保护等级比对。表三 03 可另作交叉证据。两边明确且等级不同即为异常，引用备案表该级别及数量和报告最终结论。
报告最终等级不可读或对象无法关联时，仅把这一比对列为待核，保留已经确认的表内加总与唯一性结论。表一 15 统计同一单位已备案通过的历史对象及本次对象，按不同对象去重。
表一 15 核对第一至第五级数量之和是否等于该栏总数，且总数不得小于 14。15 的历史分项分布不要求与 14 相同。没有历史台账时根据表内实际值完成合计判断。
在 message 分别写出 14 和 15 的算式、填报总数及比对结果。优先引用两项总数、填 1 或有误的级别及数量单元格、报告最终结论。
级别标签和值分段时分别引用实际来源。可定位的 0 有效，空白或列关系不明时写明哪一格待核，不当作 0。
本次对象数、历史累计数和数据表张数分别核对。区分封面备案表编号和表二 02 的定级对象编号。` + filingObjectSerialRule + `
报告已有同口径编号时按同一对象对照。顺序号只核对表内实填数字。已证实的合计、唯一性或等级冲突判 fail。
system_and_unit。先按表二 01 与报告对象名称关联同一定级对象，再比较备案表封面备案单位、表一 01、报告 R01 定级责任单位及系统绑定单位 unit.Name。简称、曾用名、下属部门只有在可证明指向同一法人时视为一致。
` + reportConclusionNameRule + `
分别判断表一 12 单位类型、13 行业类别的实际勾选和内容是否正确。只有可靠的勾选及同一法人的登记性质、行业证据才能认定错选或正确；单位名称关键词、系统名称和系统用途不能单独证明单位类型或行业。
表一 02 信用代码逐一比较填报值、unit.Code 及本轮实际提供且能核实同一主体的登记查询值。缺查询结果仍做名录比对；三方不一致时写明差异来源，不猜测正确值。
` + filingDistrictCodeRule + `表一 11 只核对五项中恰好勾选一项。按名称、类型、行业、信用代码、代码位数及实际勾选分别说明结论，保留已证实差异和准确原文位置，单列待核的值或依据。系统名录、查询值与材料原文须标明各自来源，只把实际原文放入 evidence。
classification_date。按同一对象分别核对表三 04 定级时间、表二 08 实际投入运行日期及填表日期。系统可以先投入运行、后定级。同一表三 04 定级时间与填表日期必须为同一公历日期。不同日期判 fail，首先写明错误位置和两个实填日期。书写格式和空格差异不影响比对。
定级报告或专家意见明确记载同口径的定级日期时逐份比对。报告只有明确记载实际投运日期时才比较投运日期。备案表表三两个日期独立核对，报告缺失只影响跨材料比较。报告只写建设时间或落款、缺少模板未要求重复填报的日期时，不据此判不一致或要求补写。若所需日期不可读，明确指出该字段及无法核验的关系。` + filingCoverDatesRule + `
seals。检查主材料与已检出的专家意见、委托书的适用签章。按文件性质、阶段及明确等级条件判断，缺少适用依据或仅有占位时列人工复核，真实性由人工判断。
responsible_person。以定级报告 R05 直接负责的主管人员与备案表表一 08“网络安全责任部门联系人”为对应人员，仅比对两处姓名。直接负责的主管人员姓名写在 R05 叙述句中时，引用关联该角色的实际原文。
姓名相同即满足本项姓名比对。职务、部门称谓和身份证号码的写法不得导致本项转人工。专家签字单独按图像核验。
姓名明确不一致时判 fail，引用 R05 和表一 08 的真实位置并分别写明姓名。仅在对应人员无法识别或真实归属有疑问时标明具体待核点。
表一 06 单位负责人、表一 10 数据安全管理部门联系人及表六数据安全负责人按各自字段独立审核。其他岗位在 R05 未出现或与 08 姓名不同，不影响本项人员一致性结论。
responsible_entity。对 R01 保留各责任主体子项及定级责任单位与 unit.Name 的核对结果。报告写下属部门时，先证实上级法人全称再比较。
表一网络安全、数据安全部门与 R01、R05 按同一角色比对。建设、运维、安全主管、定级责任分别核对，不能因单位不同直接判冲突。
检出委托书时，核对委托方、受托方、所指对象、代办或运维等授权事项、权限与时间。引用委托书及主材料中同一角色的实际记载，不能从有限授权推定定级责任转移。
assets。对 R02 保留图文一致性、设备数量差异及待复核的拓扑事项。以表二 06、07 及表四对照实际部署、互联、边界及采用技术。
先按同一对象保留云平台自身备案、普通业务系统上云或非云部署的判断依据。平台自身关注云资源、管理、租户和平台边界。业务系统上云关注实际平台、业务区域、单位接入及本系统边界。非云部署关注机房或托管地和内外网边界。
表二 06 的部署范围和网络性质、表四的云部署模式、表六 12 的数据存储位置各自核对。局域网、业务专网与公有云可以并存，不能仅凭这些值组合判冲突或要求改勾选。仅核对同一对象、同一范围、同一口径的明确记载是否矛盾。
按实际原文核对云部署模式、系统使用的云平台名称及同一数据的存储平台类别和名称。例如表四和报告均为公有云、表六写明相关数据存放于该对象使用的同一公有云平台时，将已确认的一致内容作为图文核对依据，不列为问题。平台名称取自本轮实际材料，不能把存储位置推成全部系统的部署位置。
重点把报告 R02 的网络拓扑描述与可读拓扑图逐项对照。核对适用的平台名称、区域、资产位置、内外网连接、跨界控制点和定级范围。发现差异，写图中的位置和标注、正文的实际记载，并列出涉及的备案表字段。无可用图像依据时写“拓扑图无法核验，需人工进行图文对照”，保留已确认的文字结论，不推定图未送检或原件缺图。
按设备或图例明确的同类设备组在 findings 逐项输出。code 为 R02，subject 为设备名称或类别，place 为图中位置，field 用 topology_asset_identity、topology_asset_count 或 topology_asset_location。
引用同一报告的可读原图观察和实际设备原文，两条引文均包含 subject 的具体设备。两边一致写 checked，明确同口径差异写 defect，具体字段无法核实写 pending。其他设备或字段待核时继续保留已核对子项。
表二 03、表四与 R02 比较适用技术，不能依据报告反推表内勾选。平台等级、平台运维地点和本对象等级、客户运维地点分别比较。
business_description。对 R03 保留业务独立性的判断依据、正文与子系统表的差异，以及独立的互联与数据调用结果。
按 R10 区分平台提供的云服务和具体业务系统提供的业务服务。仅平台或基础支撑对象核对实际或预期承载的其他定级对象，不因使用云平台要求业务系统填报云平台的全部租户和等级。
重点把表二 04 的业务描述当作可能较简短的摘要，按同一定级对象逐项对照报告 R03 承载业务。再核对报告 R10 系统服务描述和表二 05 中明确的服务对象、用途和覆盖范围。
摘要概括、同义表述和例举详略可视为一致。报告写了更多功能、服务对象或支撑细节时，不因表二少列举就判不一致。R10 用服务场景解释主要用途即可，不要求重复 R03 的功能清单。
表二 05 服务对象勾选 03「两者均包括」时已表明覆盖单位内部人员和社会公众。R03 与 R10 分别描述内部人员、公众或各自功能的内容可以互补。只有同口径的明确排除才判服务对象矛盾，地理服务范围另核。区分内部人员、外单位业务人员、直接公众用户与经其他系统间接受影响的人。找不到支持时用 manual，指出缺少哪条实际访问或服务路径，优先引用 businessSection 标记的出处。
carried_data。对 R04 保留数据类别、存储位置、数据责任、级别及使用和流转范围的核对结果，并结合 R06 核对规模。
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
检出同一对象专家意见时，另比对其中实际记载的等级、评审结论和定级时间。侵害客体论证以本对象的实际数据、服务和因果关系判断。有可用对照语料时文本相似度仅作复核线索，单件不生成虚构百分比。
filing_certificate。按表二 03、表四和报告所述技术核对适用场景，检查表内平台名称、等级、编号和证明填写。仅当云计算与大数据均明确未采用时可选 not_applicable。
` + filingUnusedBigDataRule + filingCertificateRule + certificateEvidencePrompt + `
表四勾选以与本栏选项直接对应的原件标记为准。两类技术及证明分别核对，已定位到同一证明栏的内嵌图片认定已提供；附件名称空白无需补填，另核对内容和平台归属。按实际角色核对表四。云服务商核对平台侧信息。云服务客户核对所用平台证明字段，平台编号和等级不能代替本系统的编号和等级。私有云仅自用按模板核对两侧，角色不清时列明待核依据。
表五各行保留有／无状态和附件名称问题的实际位置。上级部门存在、是否审核及有无指导文件各自核对。不判断单独上传的附件内容。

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
	Materials          []MaterialReview
	Checks             []Result
	Coverage           *Coverage
	IndustryType       string                 `json:"industryType,omitempty"`
	WindowCoverage     documentWindowCoverage `json:"windowCoverage,omitempty"`
	SubcheckPlan       []AuditSubcheck        `json:"-"`
	comparisonFinished bool
}

// BatchProgress 被同步调用，用于记录当前批次处理阶段和逐件结果。
type BatchProgress func(stage string, reviews []MaterialReview, total int) error

type reviewedDocument struct {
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
) (BatchResult, error) {
	var batch BatchResult
	docs = slices.DeleteFunc(slices.Clone(docs), func(doc Document) bool {
		return doc.Kind != form && doc.Kind != report && !IsSupplementalMaterial(doc.Kind)
	})
	if len(docs) == 0 {
		return batch, ErrNoReviewMaterials
	}
	batchModel := *d
	batchModel.slots = make(chan struct{}, maxConcurrentModelRequests)
	d = &batchModel
	store = serializeReviewCheckpoints(store)
	if progress == nil {
		progress = func(string, []MaterialReview, int) error { return nil }
	}
	var batchKey string
	var docKeys []string
	if store != nil {
		var err error
		batchKey, docKeys, err = d.checkpointKeys(docs, unit)
		if err != nil {
			return batch, err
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
	if err == nil || errors.Is(err, ErrNoEvidence) {
		batch.IndustryType = reviewedFilingIndustry(reviewed)
	}
	if IsReviewTimeout(err) {
		batch.Checks = retainedTimedOutChecks(reviewed)
		return batch, errors.Join(ErrSummaryIncomplete, err)
	}
	hasReviewedChecks := slices.ContainsFunc(reviewed, func(item reviewedDocument) bool { return len(item.checks) != 0 })
	partialFormat := hasReviewedChecks && ctx.Err() == nil && !errors.Is(err, ErrReviewCheckpoint) &&
		(errors.Is(err, modelInvalid) || errors.Is(err, modelIncomplete))
	if partialFormat {
		if !hasVerifiedMaterialEvidence(reviewed) {
			batch.Checks = retainedTimedOutChecks(reviewed)
			return batch, errors.Join(ErrSummaryIncomplete, err)
		}
		batch.Coverage = &Coverage{Status: "complete"}
		batch.Coverage.Add(Document{}, "主材料及附件独立审核", "部分独立审核规则仍未完成，已保留可核验的材料结论")
	} else if err != nil && (!errors.Is(err, ErrNoEvidence) || !hasReviewedChecks) {
		if hasReviewedChecks {
			batch.Checks = retainedTimedOutChecks(reviewed)
		}
		return batch, err
	}
	windowErr := d.reviewDocumentWindows(ctx, reviewed, unit, progress, &batch, store)
	batch.IndustryType = reviewedFilingIndustry(reviewed)
	if windowErr != nil {
		batch.Checks = retainedTimedOutChecks(reviewed)
		return batch, errors.Join(ErrSummaryIncomplete, windowErr)
	}
	followupErr := d.followupDocuments(ctx, reviewed, unit, progress, &batch, store)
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
	batch.Checks, err = d.summarizeWithBudget(ctx, reviewed, unit, store)
	if err != nil && len(batch.Checks) == 0 &&
		(hasModelTopologyObservation(reviewed) || errors.Is(err, ErrModelBatchBudget)) {
		batch.Checks = retainedTimedOutChecks(reviewed)
	}
	if followupErr != nil && (err == nil || errors.Is(err, ErrSummaryIncomplete)) {
		return batch, errors.Join(ErrSummaryIncomplete, followupErr, err)
	}
	if err == nil && store != nil && (batch.Coverage == nil || batch.Coverage.Status == "complete") && reusableBatch(batch, reviewed) {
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
	if observe, ok := ctx.Value(usageObserverKey).(func(context.Context, Usage)); ok && observe != nil {
		var observeLock sync.Mutex
		ctx = WithUsageObserver(ctx, func(callCtx context.Context, usage Usage) {
			observeLock.Lock()
			defer observeLock.Unlock()
			observe(callCtx, usage)
		})
	}
	events := make(chan documentReviewEvent, maxConcurrentModelRequests*2)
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
		for next < len(queue) && active < maxConcurrentModelRequests {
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
				continue
			}
			if errors.Is(reviewErr, ErrModelBatchBudget) {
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
				result := d.reviewOneDocument(ctx, index, docs[index], unit, grouped,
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
			switch {
			case errors.Is(result.err, ErrModelBatchBudget):
				reviewErr = ErrModelBatchBudget
			case errors.Is(reviewErr, ErrModelBatchBudget):
			case IsReviewTimeout(result.err) || result.err != nil && !IsReviewTimeout(reviewErr) &&
				!IsSupplementalMaterial(docs[result.index].Kind) && (reviewErr == nil || !errors.Is(result.err, ErrNoEvidence)):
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
	windowCoverage := make(documentWindowCoverage)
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
	groupedReview := grouped
	if grouped {
		result, err = d.reviewDocumentGroups(ctx, doc, unit, scope, store, BatchResult{},
			groupProgressEvent(index, ctx, notify))
	} else {
		result, err = d.reviewDocumentWithSlot(ctx, doc, unit, false, store)
		var reasoningOnly reasoningOnlyOutputLimit
		// 定级报告只有推理、没有可审核正文时，直接缩小规则范围。
		skipWholeReportRetry := doc.Kind == report && errors.As(err, &reasoningOnly)
		if errors.Is(err, modelOutputLimit) && doc.Kind != form && !skipWholeReportRetry {
			if !notify(documentReviewEvent{index: index, status: "retrying"}) {
				return documentReviewResult{index: index, err: ctx.Err()}
			}
			result, err = d.reviewDocumentWithSlot(ctx, doc, unit, true, store)
		}
		if (doc.Kind == form || doc.Kind == report) && recoverableGroupError(err) {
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

// reviewDocumentWithSlot 用途为在每批并发上限内执行一份材料的模型请求。
// 参数 ctx、doc、unit、retry、store 为任务、原件、名录、是否增加输出预算和检查点。
// 返回值 经原文证据校验的单件结果或请求错误。
func (d *DeepSeek) reviewDocumentWithSlot(ctx context.Context, doc Document, unit Unit,
	retry bool, store ReviewCheckpoints,
) (BatchResult, error) {
	select {
	case d.slots <- struct{}{}:
		defer func() { <-d.slots }()
	case <-ctx.Done():
		return BatchResult{}, ctx.Err()
	}
	if store != nil {
		if err := store.BeforeRequest(ctx); err != nil {
			return BatchResult{}, err
		}
	}
	return d.reviewDocument(ctx, doc, unit, retry)
}

// documentScope 用途为获取当前材料分组所使用的业务检查点范围。
// 参数 keys、index 为可选材料指纹列表和当前下标。
// 返回值 存储可用时返回真实材料指纹，纯内存审核时返回空。
func documentScope(keys []string, index int) string {
	if len(keys) == 0 {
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
	cached, hit, err := store.Load(ctx, keys[index])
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
	if result.err == nil && store != nil && reusableRuleChecks(checks, documentRules(docs[index].Kind)) {
		checkpoint := BatchResult{Checks: checks, IndustryType: result.industryType,
			WindowCoverage: result.windowCoverage}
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
	} else if len(checks) != 0 || IsSupplementalMaterial(docs[index].Kind) {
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
	if len(sources) == 0 {
		checks, err := unreadableTextChecks(doc)
		return BatchResult{Checks: checks}, err
	}
	input, err := d.requestBody(sources, unit, doc.Kind, truncated)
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
	return d.completeReview(ctx, ReviewingMaterials, input, sources, documentRules(doc.Kind))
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
	confirmed := confirmedSummaryFindings(files)
	readable := slices.DeleteFunc(slices.Clone(files), func(item reviewedDocument) bool {
		return len(item.checks) == 0 && !IsSupplementalMaterial(item.doc.Kind)
	})
	reviews, sources := summarySources(readable)
	sources = appendSummaryTopologyAssetSources(readable, sources)
	requestFindings := redactSummaryCertificateNumbers(files, reviews, sources, confirmed)
	rules := Rules()
	var reused []Result
	if canReusePersonConflict(files, confirmed["responsible_person"]) {
		reused = append(reused, confirmed["responsible_person"])
	}
	if dates, ok := resolvedSummaryDates(files); ok {
		reused = append(reused, dates)
	}
	rules = slices.DeleteFunc(rules, func(rule Rule) bool {
		return slices.ContainsFunc(reused, func(result Result) bool { return result.RuleID == rule.ID })
	})
	results, err := d.requestSummary(ctx, reviews, sources, rules, requestFindings, unit, store)
	if errors.Is(err, ErrModelBatchBudget) {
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
	preserveSupplementalIssues(results, files)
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
	instructions := strings.Replace(auditSystemPrompt, "核对 rules 的 11 项", "核对 rules 列出的检查项", 1)
	if len(rules) != len(catalog) {
		var retained map[string]bool
		reviews, retained = selectGroupReviews(reviews, rules)
		sources = slices.DeleteFunc(slices.Clone(sources), func(source preparedSource) bool {
			return source.Prompt.RuleID != "" && !retained[source.Prompt.ID] &&
				!slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == source.Prompt.RuleID })
		})
	}
	input := newSummaryInput("", rules, unit, reviews, sources, confirmed)
	original, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	payload, err := marshalSummaryInput(input)
	if err != nil {
		return nil, err
	}
	inputSpec := completionInput{d.config.Model, d.config.ReasoningEffort, d.outputBudget(SummarizingReview),
		[]aiMessage{{"system", instructions + summaryPromptForRules(rules)}, {"user", string(original)}},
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
			items, validationErr := validateSummaryItems(raw, sources, rules)
			putCorrectedRuleResults(accepted, items)
			results = orderedRules(accepted, rules)
			if len(results) == len(rules) {
				return hasInvalidReviewEvidence(items), nil
			}
			if len(results) != 0 {
				// 已核验项交给缺项调度，避免原范围格式重试再次提交这些规则。
				return hasInvalidReviewEvidence(items), errSummaryPartiallyVerified
			}
			if validationErr == nil {
				validationErr = modelIncomplete
			}
			return hasInvalidReviewEvidence(items), validationErr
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
		errors.Is(err, modelInvalid) || errors.Is(err, modelIncomplete)) {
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
	default:
		return ""
	}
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

// retainedTimedOutChecks 用途 在续审次数用尽时保留中断前完成的单件及可独立核实的问题。
// 参数 files 为截至中断时的原件审核记录。
// 返回值 仍按规则目录排列并保留实际拓扑观察的 11 项结果。
func retainedTimedOutChecks(files []reviewedDocument) []Result {
	results := retainIncompleteSummary(nil, files)
	preserveDocumentIssues(results, files)
	preserveIndividualFindings(results, files)
	preserveSupplementalIssues(results, files)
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
	return reports, appendReportGradeSources(files, sources, index)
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
		added := 0
		for position, line := range file.doc.Lines {
			if added >= 24 || len(sources) >= 200 {
				break
			}
			marked := line.Matrix != nil && line.Matrix.DirectFill != "" &&
				!strings.EqualFold(line.Matrix.DirectFill, "FFFFFF")
			if !grades[position] && !marked {
				continue
			}
			entry := aiSource(len(sources)+1, file.doc, line.Location)
			entry.Prompt.Text = evidenceQuote(text[position])
			entry.Prompt.Matrix, entry.Prompt.RuleID = line.Matrix, "protection_level"
			entry.Ref.Quote = entry.Prompt.Text
			if _, exists := index[entry.Ref]; exists || entry.Ref.Quote == "" && !marked {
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
		for _, passage := range businessPassages(file.doc) {
			ref := passage.value.source
			if ref.Quote == "" || counts[passage.section] >= 3 || len(sources) >= 200 {
				continue
			}
			counts[passage.section]++
			if id, ok := index[ref]; ok {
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
				provenReportIssue := file.doc.Kind == report && !headingOnly
				switch {
				case result.Status == "pass" || result.Status == "not_applicable" || result.Message == invalidEvidenceMessage:
					*result = check
					if !provenReportIssue {
						result.Status = "manual"
					}
				case provenReportIssue && result.Status != "fail":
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
	var tableTwoNotes []string
	for _, file := range files {
		if file.doc.Kind != report {
			continue
		}
		var reportEvidence evaluation
		checkReportProtection(&reportEvidence, file.doc)
		evidence.Failed = append(evidence.Failed, reportEvidence.Failed...)
		evidence.addEvidence(reportEvidence.Evidence...)
		for _, note := range reportEvidence.Manual {
			if strings.Contains(note, "表二") {
				label := "【待核实】R13 " + maskPersonalData(file.doc.FileName) + " " + note
				if !slices.Contains(tableTwoNotes, label) {
					tableTwoNotes = append(tableTwoNotes, label)
				}
				for _, line := range file.doc.Lines {
					if strings.Contains(line.Text, "表二") && strings.Contains(line.Text, "矩阵") {
						evidence.addEvidence(file.doc.evidenceAt(line.Location, evidenceQuote(line.Text)))
						break
					}
				}
			}
		}
	}
	if len(evidence.Failed) == 0 {
		return
	}
	message := strings.Join(evidence.Failed, "。") + "。"
	if len(tableTwoNotes) != 0 {
		message += "\n" + strings.Join(tableTwoNotes, "\n")
	}
	confirmed := Result{RuleID: "protection_level", Status: "fail",
		Message: message, Evidence: evidence.Evidence}
	existing := results[levelIndex]
	switch {
	case existing.CrossMaterial:
		confirmed = mergeProvenIssues(existing, confirmed)
	case existing.Status == "fail":
		confirmed = mergeProvenIssues(confirmed, existing)
	}
	results[levelIndex] = confirmed
}
