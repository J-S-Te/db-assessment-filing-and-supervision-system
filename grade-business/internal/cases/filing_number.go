package cases

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

const (
	filingAuthorityCode = "330800"
	filingNumberPattern = "^[0-9]{11}-[0-9]{5}$"
	filingSerialLimit   = 999
)

var (
	errFilingNumberAutomatic = errors.New("待分配的正式备案编号由系统在终审通过时生成。")
	errFilingSerialExhausted = errors.New("备案编号的三位序号已用完，请联系管理员。")
)

var filingIndustryCodes = map[string]string{
	"电信": "11", "广电": "12", "经营性公众互联网": "13",
	"铁路": "21", "银行": "22", "海关": "23", "税务": "24",
	"民航": "25", "电力": "26", "证券": "27", "保险": "28",
	"国防科技工业": "31", "公安": "32", "人力资源和社会保障": "33",
	"财政": "34", "审计": "35", "商务": "36", "国土资源": "37",
	"能源": "38", "交通": "39", "统计": "40", "市场监督管理": "41",
	"邮政": "42", "教育": "43", "文旅": "44", "卫生": "45",
	"农业农村": "46", "水利": "47", "外交": "48", "发展改革": "49",
	"科技": "50", "宣传": "51", "网信": "52", "法院": "53", "检察院": "54",
	"国防": "55", "工信": "56", "民族事务": "57", "民政": "58",
	"司法": "59", "自然资源": "60", "生态环境": "61", "住建": "62",
	"退役军人事务": "63", "应急": "64", "国资监管": "65", "体育": "66",
	"信访": "67", "国际发展合作": "68", "医疗保障": "69", "气象": "70",
	"数据管理": "71", "药监": "72", "电子政务": "73", "其他": "99",
}

type filingIndustryUnverified string

// Error 用途 为管理员说明不能自动发号的行业核验问题。
// 参数 无。
// 返回值 可直接展示的核验说明和处理方式。
func (err filingIndustryUnverified) Error() string {
	return string(err) + "请管理员核实备案表，确认所属行业后再终审。"
}

// filingIndustryOptions 用途 按备案编号行业码顺序展示可确认的行业类型。
// 参数 无。
// 返回值 与发号映射一致的行业名称列表。
func filingIndustryOptions() []string {
	return slices.SortedFunc(maps.Keys(filingIndustryCodes), func(left, right string) int {
		return strings.Compare(filingIndustryCodes[left], filingIndustryCodes[right])
	})
}

// approvedFilingIndustryCode 用途 按备案已保存或本次人工确认的行业确定行业代码。
// 参数 ctx、tx、id 为终审上下文、持锁事务和备案标识，confirmed 为管理员确认的行业。
// 返回值 可用于发号的两位代码，或行业待核验及查询错误。
func approvedFilingIndustryCode(ctx context.Context, tx pgx.Tx, id, confirmed string) (string, error) {
	var industry string
	err := tx.QueryRow(ctx, "SELECT industry_type FROM business_cases WHERE id=$1", id).Scan(&industry)
	if err != nil {
		return "", err
	}
	industry = strings.TrimSpace(industry)
	if code := filingIndustryCodes[industry]; code != "" {
		if confirmed != "" && confirmed != industry {
			return "", ErrConflict
		}
		return code, nil
	}
	if code := filingIndustryCodes[confirmed]; code != "" {
		_, err = tx.Exec(ctx, "UPDATE business_cases SET industry_type=$2 WHERE id=$1", id, confirmed)
		return code, err
	}
	if confirmed != "" {
		return "", ErrInvalid
	}
	switch industry {
	case "":
		return "", filingIndustryUnverified("当前行业类型为空或尚未识别。")
	case "待核实":
		return "", filingIndustryUnverified("当前行业类型为待核实。")
	default:
		return "", filingIndustryUnverified("当前行业类型没有对应的备案编号行业代码。")
	}
}

// generateFilingNumber 用途 在终审事务里为已核实行业的备案分配正式编号。
// 参数 ctx、tx、id 为终审上下文、持锁事务和待发号备案，confirmed 为可选人工核实行业。
// 返回值 格式化的备案编号，或行业未核实、序号用尽及查询错误。
func generateFilingNumber(ctx context.Context, tx pgx.Tx, id, confirmed string) (string, error) {
	industryCode, err := approvedFilingIndustryCode(ctx, tx, id, confirmed)
	if err != nil {
		return "", err
	}
	// 同一公安机关共用发号锁，审批回滚时不会占用序号。
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(271123881,$1::text::integer)", filingAuthorityCode); err != nil {
		return "", err
	}
	var unitSerial, systemSerial int
	var year string
	err = tx.QueryRow(ctx, filingSerialSQL, id, filingNumberPattern, filingAuthorityCode).
		Scan(&unitSerial, &systemSerial, &year)
	if err != nil {
		return "", err
	}
	if unitSerial > filingSerialLimit || systemSerial > filingSerialLimit {
		return "", errFilingSerialExhausted
	}
	return fmt.Sprintf("%s%s%03d-%s%03d", filingAuthorityCode, industryCode, unitSerial, year, systemSerial), nil
}

// 单位按稳定名录标识核对，无名录标识的历史件按单位名称匹配。
// 已有单位序号被其他单位占用时，为当前单位分配新序号。系统序号参考历史号和已通过件数。
const filingSerialSQL = `
	WITH history AS (
		SELECT f.id, f.created_at, f.status,
			COALESCE(f.directory_unit_id = c.directory_unit_id,
				f.organization_name COLLATE "C" = c.organization_name) AS same_unit,
			CASE WHEN left(f.number, 6) = $3 AND f.number ~ $2
				THEN substring(f.number FROM 9 FOR 3)::integer END AS unit_serial,
			CASE WHEN f.number ~ $2 THEN right(f.number, 3)::integer END AS system_serial
		FROM business_cases f CROSS JOIN business_cases c
		WHERE c.id=$1 AND f.id<>c.id AND f.kind='filing'
			AND f.discarded_at IS NULL AND NOT f.filing_number_provisional AND f.number<>''
	)
	SELECT COALESCE((
			SELECT candidate.unit_serial FROM history candidate
			WHERE candidate.same_unit AND candidate.unit_serial > 0
				AND NOT EXISTS (SELECT 1 FROM history other
					WHERE other.unit_serial=candidate.unit_serial AND NOT other.same_unit)
			ORDER BY candidate.created_at, candidate.id LIMIT 1
		), COALESCE(max(unit_serial), 0)+1),
		GREATEST(count(*) FILTER (WHERE same_unit AND status='approved'),
			COALESCE(max(system_serial) FILTER (WHERE same_unit), 0))+1,
		to_char(clock_timestamp() AT TIME ZONE 'Asia/Shanghai', 'YY')
	FROM history
`
