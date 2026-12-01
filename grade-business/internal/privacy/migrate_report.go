package privacy

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

type numberJSONStorage struct {
	list, update string
	properties   []numberJSONProperty
	array        bool
}

type numberJSONProperty struct{ name, domain string }

var extractionProperties = []numberJSONProperty{
	{"original", "report_extractions.fields.original"},
	{"value", "report_extractions.fields.value"},
}

var numberJSONColumns = [...]numberJSONStorage{
	{
		list: `SELECT attachment_id::text,fields::text FROM report_extractions
		       WHERE ($1='' OR attachment_id>NULLIF($1,'')::uuid) ORDER BY attachment_id LIMIT 128`,
		update:     `UPDATE report_extractions SET fields=$2::jsonb WHERE attachment_id=$1::uuid`,
		properties: extractionProperties, array: true,
	},
	{
		list: `SELECT attachment_id::text||':'||version,changes::text FROM report_extraction_reviews
		       WHERE ($1='' OR (attachment_id,version) > (NULLIF(split_part($1,':',1),'')::uuid,
		             NULLIF(split_part($1,':',2),'')::bigint)) ORDER BY attachment_id,version LIMIT 128`,
		update: `UPDATE report_extraction_reviews SET changes=$2::jsonb
		         WHERE attachment_id=split_part($1,':',1)::uuid AND version=split_part($1,':',2)::bigint`,
		properties: []numberJSONProperty{{"value", "report_extraction_reviews.changes.value"}}, array: true,
	},
	{
		list: `SELECT sequence::text,field::text FROM report_compliance_records
		       WHERE ($1='' OR sequence>NULLIF($1,'')::bigint) ORDER BY sequence LIMIT 128`,
		update:     `UPDATE report_compliance_records SET field=$2::jsonb WHERE sequence=$1::bigint`,
		properties: extractionProperties,
	},
}

// backfillReportNumberStorage 保护报告提取、校对历史及合规证据副本中的个人号码。
// 参数 ctx 含当前密钥，tx 为锁定所需表的迁移事务。
// 返回值 任一 JSON 拷贝转换失败时返回错误。
func backfillReportNumberStorage(ctx context.Context, tx pgx.Tx) error {
	for _, column := range numberJSONColumns {
		if err := backfillJSONColumn(ctx, tx, column); err != nil {
			return err
		}
	}
	return nil
}

// backfillJSONColumn 分批读取并加密指定 JSON 列中识别到的号码字段。
// 参数 ctx 含当前密钥，tx 为迁移事务，column 指定固定查询和 JSON 字段域。
// 返回值 读取、解析或写入错误。
func backfillJSONColumn(ctx context.Context, tx pgx.Tx, column numberJSONStorage) error {
	cursor := ""
	for {
		batch, err := loadMigrationValues(ctx, tx, column.list, cursor)
		if err != nil || len(batch) == 0 {
			return err
		}
		for _, row := range batch {
			payload, err := sealJSONValues(ctx, column, row.value)
			if err != nil {
				return err
			}
			if payload != nil {
				if _, err := tx.Exec(ctx, column.update, row.id, string(payload)); err != nil {
					return err
				}
			}
		}
		cursor = batch[len(batch)-1].id
	}
}

// sealJSONValues 保留原有 JSON 形态及字段位置，只转换当前任务指定的号码文本属性。
// 参数 ctx 含当前密钥，column 描述列表或对象结构，raw 为数据库 JSON 字节。
// 返回值 有变更时返回新 JSON，无变更时返回空值，解析或加密异常时返回错误。
func sealJSONValues(ctx context.Context, column numberJSONStorage, raw string) ([]byte, error) {
	var rows []map[string]json.RawMessage
	var object map[string]json.RawMessage
	if column.array {
		if err := json.Unmarshal([]byte(raw), &rows); err != nil {
			return nil, err
		}
	} else {
		if err := json.Unmarshal([]byte(raw), &object); err != nil {
			return nil, err
		}
		rows = []map[string]json.RawMessage{object}
	}
	changed := false
	for _, row := range rows {
		for _, field := range column.properties {
			updated, err := sealJSONProperty(ctx, row, field)
			if err != nil {
				return nil, err
			}
			changed = changed || updated
		}
	}
	if !changed {
		return nil, nil
	}
	if column.array {
		return json.Marshal(rows)
	}
	return json.Marshal(object)
}

// sealJSONProperty 加密存在于报告 JSON 对象中的指定字符串属性。
// 参数 ctx 含当前密钥，row 为完整字段对象，field 确定属性名与加密域。
// 返回值 属性是否变化，原有类型或加密出错时返回错误。
func sealJSONProperty(ctx context.Context, row map[string]json.RawMessage, field numberJSONProperty) (bool, error) {
	raw, ok := row[field.name]
	if !ok {
		return false, nil
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return false, err
	}
	sealed, err := SealNumberText(ctx, field.domain, *value)
	if err != nil || sealed == *value {
		return false, err
	}
	row[field.name], err = json.Marshal(sealed)
	return err == nil, err
}
