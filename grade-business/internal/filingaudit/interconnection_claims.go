package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	interconnectionOtherSystems = `(?:任何|所有|任一)?(?:其他|其它)(?:信息|业务|应用)?系统`
	interconnectionJoin         = `(?:与|同|和)`
	interconnectionGeneralLink  = `(?:建立了?|发生|进行)?(?:网络)?(?:互联(?:互通)?|互通|联网|连接|联通|相连)(?:关系|情况)?`
	interconnectionLink         = `(?:建立了?)?(?:实际|稳定的|双向|单向)?(?:网络)?(?:互联(?:互通)?|互通|联网|连接|联通|相连|跨(?:边界|界)链路)(?:关系)?`
	interconnectionActual       = `(?:当前|目前|现已|已经|已|实际)*`
	interconnectionPeer         = `[“"「]?([\p{Han}a-zA-Z0-9·_-]{1,36}?(?:系统|平台|应用|门户))[”"」]?`
	interconnectionOnline       = `(?:政务专线|专线|政务外网|网络接口|服务接口|接口|https?|api|webservice|vpn|消息队列)`
	interconnectionVia          = `(?:通过|经由|经)` + interconnectionOnline
	interconnectionAction       = `(?:推送|接收|获取|读取|同步|交换|传输|提供|发送|查询|拉取)`
	interconnectionArrow        = `(?:↔|→|<->|<=>|->)`
)

var interconnectionAbsentStatement = regexp.MustCompile(
	`^(?:(?:无|没有|不存在|未发生|不发生)(?:任何)?(?:网络)?(?:互联(?:互通)?|互通)(?:关系)?` +
		`|(?:无|没有|不存在)(?:与)?` + interconnectionOtherSystems + interconnectionGeneralLink +
		`|(?:不|未|尚未|没有)` + interconnectionJoin + interconnectionOtherSystems + interconnectionGeneralLink +
		`|` + interconnectionJoin + interconnectionOtherSystems + `(?:之间)?(?:均|都)?` +
		`(?:无|没有|不存在|未|尚未)` + interconnectionGeneralLink + `)$`)

var interconnectionField = regexp.MustCompile(
	`^(?:表二0?7)?(?:网络互联情况|系统互联(?:情况)?|与其他系统(?:的)?(?:网络)?互联(?:情况)?)[：:]`)

var interconnectionQualification = regexp.MustCompile(
	`填表说明|填写说明|模板|示例|样例|举例|例如|假设|如果|如有|若|是否|需确认|需核实|未核实|尚不明确|` +
		`预留|计划|预计|拟(?:与|接入|连接|开通|通过)|将(?:与|接入|连接|通过|开通)|后续|未来|待接入|待开通|` +
		`过去|历史|此前|原先|原有|原来|曾经|曾与|建设前|升级前|改造前|迁移前|变更前|调整前|` +
		`原拓扑|旧拓扑|旧版拓扑|暂不涉及|可通过|能够通过|仅具备`)
var interconnectionOffline = regexp.MustCompile(`人工|手工|离线|脱机|光盘|u盘|excel|csv|文件摆渡|纸质`)
var interconnectionExampleHeading = regexp.MustCompile(
	`^(?:(?:填表|填写)?(?:示例|样例|说明)|例如|目录|其他系统(?:情况|介绍)|其他对象(?:情况|介绍))[：:]?$`)
var interconnectionTemporalHeading = regexp.MustCompile(
	`^(?:原|旧|历史|原有|建设前|升级前|改造前|迁移前|变更前|调整前|拟建|计划)(?:本系统|系统)?` +
		`(?:的)?(?:网络拓扑|网络结构|网络架构|拓扑图|拓扑|互联情况|网络互联情况|连接关系|架构)[：:]?$`)
var interconnectionReferredSystem = regexp.MustCompile(`^(?:据|根据)?` + interconnectionPeer +
	`(?:的)?(?:备案报告|定级报告|报告|说明|介绍|自述|原文|材料|声明)(?:中|称|载明|写明|表明)?(?:$|[，,：:])`)
var interconnectionOtherContext = regexp.MustCompile(
	`引用|转述|摘录|^(?:其他(?:定级)?对象|其他系统|外部系统|另一(?:定级对象|系统))(?:的)?(?:报告|说明|介绍|情况|原文)`)
var interconnectionSentence = regexp.MustCompile(`[^。；;！？!?
]+[！？!?]?`)
var interconnectionNow = regexp.MustCompile(
	`^(?:截至目前|目前|当前|现阶段|现状[：:]|拓扑图[：:]|图示[：:]|` +
		`(?:拓扑图中?|图中)(?:明确)?(?:显示|可见|表明|标出|标明)[：:]?)+`)

var interconnectionPositiveStatements = []*regexp.Regexp{
	regexp.MustCompile(`^` + interconnectionActual + `(?:(?:通过|经由|经)[^：:]{1,16}?)?` +
		interconnectionJoin + interconnectionPeer + `(?:之间)?` + interconnectionActual +
		`(?:存在|保持|有)?(?:` + interconnectionVia + `)?` + interconnectionLink + `$`),
	regexp.MustCompile(`^` + interconnectionActual + `(?:(?:通过|经由|经)[^：:]{1,16}?)?` +
		`(?:接入|连接(?:到|至)?|连通|对接|相连至|接到|已接)` + interconnectionPeer + `$`),
	regexp.MustCompile(`^` + interconnectionArrow + interconnectionPeer + `$`),
	regexp.MustCompile(`^` + interconnectionActual + interconnectionVia + `(?:调用|访问|查询)` +
		interconnectionPeer + `(?:$` + `|` + interconnectionAction + `.+)`),
	regexp.MustCompile(`^` + interconnectionActual + interconnectionVia + `(?:向|从)` +
		interconnectionPeer + interconnectionAction + `.+`),
	regexp.MustCompile(`^` + interconnectionActual + `调用` + interconnectionPeer + `(?:的)?(?:接口|api)(?:$` +
		`|` + interconnectionAction + `.+)`),
	regexp.MustCompile(`^` + interconnectionJoin + interconnectionPeer + `(?:之间)?` + interconnectionActual +
		interconnectionVia + `(?:进行|开展|发生|实现)?(?:数据交换|接口调用|数据传输|数据同步)$`),
}

var interconnectionRecordedExchange = regexp.MustCompile(`^` + interconnectionJoin + interconnectionPeer +
	`(?:之间)?` + interconnectionActual + `(?:存在|进行|发生|开展|有)(?:[\p{Han}a-zA-Z0-9_-]{0,20})` +
	`数据(?:交互|交换|传输|同步)$`)

var interconnectionIncoming = regexp.MustCompile(`^` + interconnectionPeer + interconnectionActual +
	interconnectionVia + `(?:向|给)` + `$`)
var interconnectionIncomingAction = regexp.MustCompile(`^` + interconnectionAction + `.+`)
var interconnectionIncomingArrow = regexp.MustCompile(`^` + interconnectionPeer + interconnectionArrow + `$`)

var interconnectionSelf = [...]string{
	"本定级对象", "该定级对象", "本定级系统", "本业务系统", "本申报系统", "本系统", "本对象",
}

type interconnectionClause struct {
	quote  string
	online bool
}

// classifyInterconnectionText 用途 识别当前对象的明确互联陈述。
// 参数 text 为原文或已经核验的图像观察文字。
// 返回值 明确有互联与明确无其他系统互联的判定。
func classifyInterconnectionText(text string) (present, absent bool) {
	for _, clause := range interconnectionClauses(text, "") {
		connected, unconnected := classifyInterconnectionClause(clause, "")
		present, absent = present || connected, absent || unconnected
	}
	return present, absent
}

// interconnectionClauses 用途 逐段保留可引用的互联断言，避免历史、计划和转述被切分成当前事实。
// 参数 text 为同一原文段落或同一批准图的观察，currentName 为可选的当前对象名称。
// 返回值 原文连续分句以及是否可以作为在线流转证据。
func interconnectionClauses(text, currentName string) []interconnectionClause {
	text = fieldText(text)
	normalized := normalizeInterconnectionText(text)
	if interconnectionQualification.MatchString(normalized) || refersToAnotherInterconnectionObject(normalized, currentName) ||
		strings.ContainsAny(normalized, "□☐") {
		return nil
	}
	online := !interconnectionOffline.MatchString(normalized)
	var clauses []interconnectionClause
	for _, sentence := range interconnectionSentence.FindAllString(text, -1) {
		if strings.HasSuffix(sentence, "？") || strings.HasSuffix(sentence, "?") {
			continue
		}
		sentence = strings.TrimRight(sentence, "！!")
		for _, part := range strings.FieldsFunc(sentence, func(r rune) bool { return r == '，' || r == ',' }) {
			quote := strings.TrimSpace(part)
			if quote != "" && utf8.RuneCountInString(quote) <= 240 {
				clauses = append(clauses, interconnectionClause{quote: quote, online: online})
			}
		}
	}
	return clauses
}

// refersToAnotherInterconnectionObject 用途 识别转述的其他对象及其说明标题。
// 参数 text 为已统一空白的段落或标题，currentName 为当前可确认的对象名称。
// 返回值 可辨为其他对象或引用原文时为真。
func refersToAnotherInterconnectionObject(text, currentName string) bool {
	if interconnectionOtherContext.MatchString(text) {
		return true
	}
	source := interconnectionReferredSystem.FindStringSubmatch(text)
	return len(source) > 1 && source[1] != currentName && !slices.Contains(interconnectionSelf[:], source[1])
}

// classifyInterconnectionClause 用途 核对一条原文主语、实际对端及肯定或否定的口径。
// 参数 clause 为已有上下文过滤的分句，currentName 为可选的当前报告唯一对象名称。
// 返回值 对当前对象的肯定互联及全范围否定。
func classifyInterconnectionClause(clause interconnectionClause, currentName string) (present, absent bool) {
	text := interconnectionNow.ReplaceAllString(normalizeInterconnectionText(clause.quote), "")
	label := interconnectionField.FindStringIndex(text)
	if label != nil {
		text = text[label[1]:]
		if text == "无" || text == "没有" || text == "不存在" || text == "否" || text == "无互联" || text == "不互联" {
			return false, true
		}
	}
	if interconnectionAbsentStatement.MatchString(text) {
		return false, true
	}
	if label != nil && clause.online && interconnectionPresent(text, currentName) {
		return true, false
	}
	subjects := interconnectionSelf[:]
	if currentName != "" {
		subjects = append([]string{currentName}, subjects...)
	}
	for _, subject := range subjects {
		if rest, ok := strings.CutPrefix(text, subject); ok {
			return clause.online && interconnectionPresent(rest, currentName), interconnectionAbsentStatement.MatchString(rest)
		}
		if clause.online {
			if before, after, found := strings.Cut(text, subject); found &&
				(interconnectionIncomingAction.MatchString(after) &&
					interconnectionPeerMatch(interconnectionIncoming, before, currentName) ||
					after == "" && interconnectionPeerMatch(interconnectionIncomingArrow, before, currentName)) {
				return true, false
			}
		}
	}
	return false, false
}

// interconnectionPresent 用途 核对实写的其他系统及已经发生的连接或在线调用。
// 参数 text 为当前对象之后的关系陈述，currentName 为可选的本对象名称。
// 返回值 找到明确对端和实际连接证据时为真。
func interconnectionPresent(text, currentName string) bool {
	return slices.ContainsFunc(interconnectionPositiveStatements, func(pattern *regexp.Regexp) bool {
		return interconnectionPeerMatch(pattern, text, currentName)
	})
}

// interconnectionPeerMatch 用途 排除无具体名称的占位、对象内部模块及纯网络媒介。
// 参数 pattern、text 为连接表达式和原文分句，currentName 为可选的本对象名称。
// 返回值 该句匹配且提取的确为其他具名系统时为真。
func interconnectionPeerMatch(pattern *regexp.Regexp, text, currentName string) bool {
	matched := pattern.FindStringSubmatch(text)
	if len(matched) < 2 {
		return false
	}
	peer := matched[1]
	for _, prefix := range []string{"本单位的", "本单位", "本部门的", "本部门", "外单位的", "外部的"} {
		peer = strings.TrimPrefix(peer, prefix)
	}
	return peer != currentName && !slices.Contains(interconnectionSelf[:], peer) &&
		!containsOne(peer, []string{"其他", "其它", "某某", "子系统", "内部模块", "本系统内部", "拟建",
			"互联网", "部署", "托管", "预留", "xx", "xxx"}) &&
		!strings.HasPrefix(peer, "某") && !slices.Contains([]string{
		"外部系统", "本地系统", "内部系统", "第三方系统", "相关系统", "对方系统", "业务系统",
		"各系统", "其他平台", "外部平台", "第三方平台", "相关平台", "对方平台", "相关应用",
	}, peer)
}

// normalizeInterconnectionText 用途 在比较前统一空白和英文大小写。
// 参数 text 为实际原文，证据本身继续保留原件写法。
// 返回值 供匹配使用的文字。
func normalizeInterconnectionText(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), ""))
}

// reportInterconnectionClaims 用途 为报告收集当前对象的实际互联和可辅助核对的数据库连接依据。
// 参数 doc 为带原件位置的当前定级报告。
// 返回值 正反陈述、对端身份待核的数据库连接和已记载的具名系统数据交互。
func reportInterconnectionClaims(doc Document) (claims interconnectionClaims) {
	if doc.Kind != report || doc.AttachmentID == "" {
		return claims
	}
	name, unique := interconnectionReportObject(doc)
	if !unique {
		return claims
	}
	excluded := false
	for _, line := range doc.Lines {
		excluded = interconnectionExcludedSection(line.Text, name, excluded)
		if excluded || !usableInterconnectionReportLine(line, name) {
			continue
		}
		for _, clause := range interconnectionClauses(line.Text, name) {
			connected, unconnected := classifyInterconnectionClause(clause, name)
			ref := doc.evidenceAt(line.Location, maskPersonalData(clause.quote))
			switch {
			case connected && !slices.Contains(claims.present, ref):
				claims.present = append(claims.present, ref)
			case unconnected && !slices.Contains(claims.absent, ref):
				claims.absent = append(claims.absent, ref)
			case confirmedReportDataExchange(clause, name) && !slices.Contains(claims.exchange, ref):
				claims.exchange = append(claims.exchange, ref)
			case !connected && !unconnected && directsToSystemDatabase(clause, name) &&
				!slices.Contains(claims.related, ref):
				claims.related = append(claims.related, ref)
			}
		}
	}
	return claims
}

// confirmedReportDataExchange 用途 核实报告明载的当前对象与具名对端实际数据交互。
// 参数 clause 为已排除其他对象和非现状的原文分句，currentName 为当前对象名称。
// 返回值 存在明确主语和对端时为真，独立数据交互仅用于同向互联证据的对照。
func confirmedReportDataExchange(clause interconnectionClause, currentName string) bool {
	if !clause.online {
		return false
	}
	text := interconnectionNow.ReplaceAllString(normalizeInterconnectionText(clause.quote), "")
	for _, subject := range append([]string{currentName}, interconnectionSelf[:]...) {
		if subject == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(text, subject); ok {
			return interconnectionPeerMatch(interconnectionRecordedExchange, rest, currentName)
		}
	}
	return false
}

var currentDatabaseRoute = interconnectionActual +
	"(?:通过|经由|经)[\\p{Han}a-zA-Z0-9·_-]{1,20}"

var interconnectionDatabaseStatements = []*regexp.Regexp{
	regexp.MustCompile("^" + currentDatabaseRoute + interconnectionJoin +
		interconnectionPeer + "数据库" + interconnectionLink + "$"),
	regexp.MustCompile("^" + currentDatabaseRoute + "(?:访问|读取|调取)" +
		interconnectionPeer + "数据库$"),
}

// directsToSystemDatabase 用途 识别当前报告实际记录的在线数据库连接，供人工对照原文。
// 参数 clause 为已排除计划、历史和其他对象的原文分句，currentName 为已核本对象名称。
// 返回值 原文明确描述到具名系统数据库的连接或访问时为真。
func directsToSystemDatabase(clause interconnectionClause, currentName string) bool {
	if !clause.online {
		return false
	}
	text := interconnectionNow.ReplaceAllString(normalizeInterconnectionText(clause.quote), "")
	text = strings.TrimPrefix(text, currentName)
	for _, subject := range interconnectionSelf {
		if rest, ok := strings.CutPrefix(text, subject); ok {
			text = rest
			break
		}
	}
	return slices.ContainsFunc(interconnectionDatabaseStatements, func(pattern *regexp.Regexp) bool {
		return interconnectionPeerMatch(pattern, text, currentName)
	})
}

// interconnectionReportObject 用途 确认报告没有同时描述多个本次定级对象。
// 参数 doc 为当前定级报告原件。
// 返回值 可选的对象名，以及对象是否不存在可识别的归属冲突。
func interconnectionReportObject(doc Document) (string, bool) {
	fields := reportedLevelFields(doc)
	names, _ := valuesFor(slices.Concat(fields["system"], reportConclusionNames(doc)), normalizeInterconnectionText)
	counts, _ := valuesFor(fields["current_count"], objectCountValue)
	numbers, _ := valuesFor(fields["object"], objectNumberValue)
	if len(names) > 1 || len(numbers) > 1 || len(counts) > 1 || len(counts) == 1 && counts[0] != "1" {
		return "", false
	}
	if len(names) == 1 {
		return names[0], true
	}
	return "", true
}

// interconnectionExcludedSection 用途 根据原件标题维护当前段所属的互联核验范围。
// 参数 text 为当前段文字，name 为报告对象名，excluded 为上一段处于历史或其他对象范围。
// 返回值 当前段仍属于排除范围时为真。
func interconnectionExcludedSection(text, name string, excluded bool) bool {
	heading := strings.TrimSpace(headingPrefix.ReplaceAllString(fieldText(text), ""))
	if interconnectionExampleHeading.MatchString(heading) || interconnectionTemporalHeading.MatchString(heading) ||
		refersToAnotherInterconnectionObject(normalizeInterconnectionText(heading), name) {
		return true
	}
	if slices.Contains([]string{"定级对象构成", "承载业务", "网络结构", "网络拓扑", "系统服务描述",
		"实际互联情况", "实际情况", "r02定级对象构成", "r03承载业务", "当前网络互联情况",
		"当前网络拓扑", "现状网络互联情况", "现状网络拓扑"}, comparable(heading)) {
		return false
	}
	return excluded
}

// usableInterconnectionReportLine 用途 排除不能归入当前对象的段落和图像挂载位置。
// 参数 line 为报告段落及 Word 结构，name 为已知的当前对象。
// 返回值 有可复核位置且其结构没有历史及他方归属限定时为真。
func usableInterconnectionReportLine(line Line, name string) bool {
	if line.Location == "" || line.Matrix != nil {
		return false
	}
	if line.Structure == nil {
		return true
	}
	section := normalizeInterconnectionText(line.Structure.Section)
	last := section[strings.LastIndex(section, "/")+1:]
	return !interconnectionQualification.MatchString(section) && !strings.Contains(section, "目录") &&
		!refersToAnotherInterconnectionObject(last, name)
}
