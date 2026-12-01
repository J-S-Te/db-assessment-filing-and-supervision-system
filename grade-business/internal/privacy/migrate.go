package privacy

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type numberColumn struct {
	table, column, domain, ciphertextColumn string
}

var numberColumns = [...]numberColumn{
	{table: "access_accounts", column: "username", domain: "account.username", ciphertextColumn: "username_ciphertext"},
	{table: "access_accounts", column: "person_key", domain: "access_accounts.person_key", ciphertextColumn: "person_key_ciphertext"},
	{table: "operator_registrations", column: "username", domain: "account.username", ciphertextColumn: "username_ciphertext"},
	{table: "operator_registrations", column: "phone", domain: "operator_registrations.phone"},
	{table: "archive_suppliers", column: "contact_phone", domain: "archive_suppliers.contact_phone"},
	{table: "implementation_reports", column: "contact", domain: "implementation_reports.contact"},
}

const cutoverLock = `LOCK TABLE access_accounts, operator_registrations, archive_suppliers,
    implementation_reports, archive_registration_events, report_extractions, report_extraction_reviews,
    report_compliance_records, personal_number_storage IN ACCESS EXCLUSIVE MODE`

// EncryptStoredNumbers 在维护窗口把支持的结构化个人号码及历史副本转为密文。
// 参数 ctx 控制事务，pool 为明确选定的库，p 为外置的运行密钥。
// 返回值 原子转换和密文约束均通过时返回 nil，失败时事务不提交。
func EncryptStoredNumbers(ctx context.Context, pool *pgxpool.Pool, p *Protector) error {
	if p == nil {
		return errors.New("激活个人号码加密需要配置两把外部密钥")
	}
	ctx = WithProtector(ctx, p)
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '10s'"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, cutoverLock); err != nil {
			return err
		}
		check, err := readKeyCheck(ctx, tx)
		if err != nil {
			return err
		}
		if check != "" {
			return verifyKeyCheck(ctx, p, check)
		}
		return activateStorage(ctx, tx, p)
	})
}

// activateStorage 替换结构化号码，并在同一事务提交数据库密文约束和激活记录。
// 参数 ctx 含当前加密密钥，tx 为已锁定被迁移表的事务，p 用于生成密钥校验值。
// 返回值 任何无法加密或写入的字段错误。
func activateStorage(ctx context.Context, tx pgx.Tx, p *Protector) error {
	// 变更的是存储格式，采购业务版本及历史事件保持原样。
	if _, err := tx.Exec(ctx, "ALTER TABLE archive_suppliers DISABLE TRIGGER archive_suppliers_event"); err != nil {
		return err
	}
	for _, field := range numberColumns {
		if err := backfillColumn(ctx, tx, field); err != nil {
			return fmt.Errorf("转换 %s 失败: %w", field.domain, err)
		}
	}
	for _, column := range []string{"before_values", "after_values"} {
		if err := backfillSupplierHistory(ctx, tx, column); err != nil {
			return fmt.Errorf("转换供应商联系方式历史失败: %w", err)
		}
	}
	if err := backfillReportNumberStorage(ctx, tx); err != nil {
		return fmt.Errorf("转换报告提取及证据历史失败: %w", err)
	}
	if _, err := tx.Exec(ctx, "ALTER TABLE archive_suppliers ENABLE TRIGGER archive_suppliers_event"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, encryptedStorageConstraints); err != nil {
		return err
	}
	check, err := SealText(ctx, storageDomain, storageProof(p))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO personal_number_storage(key_check) VALUES ($1)", check)
	return err
}

// backfillColumn 分批迁移一个固定文本列的联系方式或作为标识的个人号码。
// 参数 ctx 含当前加密密钥，tx 为迁移事务，field 为代码声明允许迁移的列。
// 返回值 数据读取或持久化失败时的错误。
func backfillColumn(ctx context.Context, tx pgx.Tx, field numberColumn) error {
	table := pgx.Identifier{field.table}.Sanitize()
	column := pgx.Identifier{field.column}.Sanitize()
	list := "SELECT id::text," + column + " FROM " + table + " WHERE " + column + "<>''"
	if field.ciphertextColumn != "" {
		list += " AND " + column + " ~ '" + personalIdentifierPattern + "'"
	}
	list += " AND ($1='' OR id>NULLIF($1,'')::uuid) ORDER BY id LIMIT 128"
	update := "UPDATE " + table + " SET " + column + "=$2"
	if field.ciphertextColumn == "" {
		return migrateValues(ctx, tx, list, update+" WHERE id=$1::uuid", field.domain, false)
	}
	update += ", " + pgx.Identifier{field.ciphertextColumn}.Sanitize() + "=$3 WHERE id=$1::uuid"
	return migrateValues(ctx, tx, list, update, field.domain, true)
}

// backfillSupplierHistory 加密历史版本中由触发器复制的个人联系方式。
// 参数 ctx 含当前加密密钥，tx 为迁移事务，column 为固定历史快照列。
// 返回值 历史资源读取或更新失败时的错误。
func backfillSupplierHistory(ctx context.Context, tx pgx.Tx, column string) error {
	name := pgx.Identifier{column}.Sanitize()
	list := "SELECT sequence::text," + name + `->>'contact_phone' FROM archive_registration_events
		WHERE resource='suppliers' AND ` + name + `->>'contact_phone'<>''
		AND ($1='' OR sequence>NULLIF($1,'')::bigint) ORDER BY sequence LIMIT 128`
	update := "UPDATE archive_registration_events SET " + name + "=jsonb_set(" + name +
		",'{contact_phone}',to_jsonb($2::text),false) WHERE sequence=$1::bigint"
	return migrateValues(ctx, tx, list, update, "archive_suppliers.contact_phone", false)
}

type migrationValue struct{ id, value string }

// migrateValues 使用稳定的主键游标分批加密持久化值，避免长列表占用内存。
// 参数 ctx 含当前加密密钥，tx 为迁移事务，list 和 update 是固定迁移语句，domain 和 identifier 决定加密用途。
// 返回值 首个读取、加密或更新错误。
func migrateValues(ctx context.Context, tx pgx.Tx, list, update, domain string, identifier bool) error {
	cursor := ""
	for {
		batch, err := loadMigrationValues(ctx, tx, list, cursor)
		if err != nil || len(batch) == 0 {
			return err
		}
		for _, item := range batch {
			if err := persistMigratedValue(ctx, tx, update, domain, identifier, item); err != nil {
				return err
			}
		}
		cursor = batch[len(batch)-1].id
	}
}

// loadMigrationValues 读取一批由稳定主键排序的原始值并及时释放查询结果。
// 参数 ctx 控制读取，tx 为迁移事务，list 为固定查询，cursor 为上一批最后一个标识。
// 返回值 本次读取的原始值与查询错误。
func loadMigrationValues(ctx context.Context, tx pgx.Tx, list, cursor string) ([]migrationValue, error) {
	rows, err := tx.Query(ctx, list, cursor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (migrationValue, error) {
		var item migrationValue
		err := row.Scan(&item.id, &item.value)
		return item, err
	})
}

// persistMigratedValue 为单条记录存入联系方式密文或号码索引与密文。
// 参数 ctx 含当前密钥，tx 为迁移事务，update、domain、identifier 描述列，item 为历史值。
// 返回值 加密失败、行不存在或更新异常时的错误。
func persistMigratedValue(ctx context.Context, tx pgx.Tx, update, domain string,
	identifier bool, item migrationValue,
) error {
	args := []any{item.id}
	if identifier {
		alias, ciphertext, err := SealIdentifier(ctx, domain, item.value)
		if err != nil || ciphertext == "" {
			return errors.New("选中的个人号码不能生成密文及索引")
		}
		args = append(args, alias, ciphertext)
	} else {
		ciphertext, err := SealText(ctx, domain, item.value)
		if err != nil {
			return err
		}
		args = append(args, ciphertext)
	}
	tag, err := tx.Exec(ctx, update, args...)
	if err == nil && tag.RowsAffected() != 1 {
		return errors.New("个人信息迁移未准确更新目标记录")
	}
	return err
}

const encryptedStorageConstraints = `
ALTER TABLE access_accounts ADD CONSTRAINT access_accounts_personal_numbers_encrypted CHECK (
    username !~ '` + personalIdentifierPattern + `' AND COALESCE(person_key,'') !~ '` + personalIdentifierPattern + `');
ALTER TABLE operator_registrations ADD CONSTRAINT operator_registrations_personal_numbers_encrypted CHECK (
    username !~ '` + personalIdentifierPattern + `' AND phone LIKE 'pii:v1:%');
ALTER TABLE archive_suppliers ADD CONSTRAINT archive_suppliers_personal_phone_encrypted CHECK (
    contact_phone='' OR contact_phone LIKE 'pii:v1:%');
ALTER TABLE implementation_reports ADD CONSTRAINT implementation_reports_personal_contact_encrypted CHECK (
    contact='' OR contact LIKE 'pii:v1:%');
ALTER TABLE archive_registration_events ADD CONSTRAINT archive_events_personal_contacts_encrypted CHECK (
    resource<>'suppliers' OR ((COALESCE(before_values->>'contact_phone','')='' OR before_values->>'contact_phone' LIKE 'pii:v1:%')
        AND (COALESCE(after_values->>'contact_phone','')='' OR after_values->>'contact_phone' LIKE 'pii:v1:%')));
ALTER TABLE report_extractions ADD CONSTRAINT report_extracted_numbers_encrypted CHECK (
    report_personal_numbers_protected(fields, ARRAY['original','value']));
ALTER TABLE report_extraction_reviews ADD CONSTRAINT report_extraction_review_numbers_encrypted CHECK (
    report_personal_numbers_protected(changes, ARRAY['value']));
ALTER TABLE report_compliance_records ADD CONSTRAINT report_compliance_numbers_encrypted CHECK (
    report_personal_numbers_protected(field, ARRAY['original','value']))`
