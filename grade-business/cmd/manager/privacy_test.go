package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
	"grade-business/internal/privacy"
)

const (
	syntheticPhone = "13900000001"
	syntheticID    = "11010119900101001x"
)

// TestPersonalNumberCutoverOnIsolatedDB 验证存量迁移、密文约束和真实授权登录路径。
// 参数 t 为使用专用 PostgreSQL DSN 及合成业务数据的测试环境。
// 返回值 无，密钥保护、存量迁移、字段恢复或账号验证异常时失败。
func TestPersonalNumberCutoverOnIsolatedDB(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := prepareSchema(t.Context(), db, false); err != nil {
		t.Fatal(err)
	}
	records, err := cases.New(db, t.TempDir(), "个人号码隔离验收")
	if err != nil {
		t.Fatal(err)
	}
	settings := settings{address: "127.0.0.1:18549"}
	checks := precheck.New(db, materialSource(records))
	legacy := accessRequest(t, routes(settings, db, records, checks, http.NotFoundHandler()))
	accountID, err := access.Provision(t.Context(), db, access.AccountInput{
		Username: syntheticPhone, PersonKey: syntheticID, Name: "合成账号", Role: access.SystemAdmin,
		Password: testInitialPassword,
	})
	if err != nil {
		t.Fatal(err)
	}
	registration := submitRegistration(t, legacy,
		registrationInput("个人信息保护合成单位", "91331002MA1000001R", syntheticID))
	supplierID, reportID := seedPersonalContacts(t, db)
	attachmentID := seedExtractedNumbers(t, db)
	before := readProtectedAccount(t, db, accountID)
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	protector := personalNumberTestProtector(t, private, 8)
	if err := privacy.VerifyStorage(t.Context(), db, protector); err == nil {
		t.Fatal("已加载的密钥允许在尚未完成迁移的数据库上服务")
	}
	if err := privacy.EncryptStoredNumbers(t.Context(), db, protector); err != nil {
		t.Fatal(err)
	}
	assertPersonalStorageState(t, db, protector, private)
	assertProtectedLegacyRows(t, db, protector, supplierID, reportID, accountID, before)
	assertProtectedExtractedNumbers(t, db, protector, attachmentID)
	active := accessRequest(t, routes(settings, db, records, checks, http.NotFoundHandler(),
		runtimeServices{protector: protector}))
	admin := accessLogin(t, active, syntheticPhone)
	assertProtectedRegistrationRead(t, active, admin, registration)
}

// seedExtractedNumbers 为提取、人工校对和合规证据的三个持久化副本建立合成夹具。
// 参数 t、db 为专属隔离环境。
// 返回值 当前报告正文附件 ID，供迁移后精确读取。
func seedExtractedNumbers(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	var attachmentID string
	err := db.QueryRow(t.Context(), `WITH report AS (
		INSERT INTO business_cases(kind,number,system_name,organization_name,assessment_org,filing_id,status,risk)
		SELECT 'report','PRIVACY-REPORT','合成报告','合成单位','合成机构',id,'draft','low'
		FROM business_cases WHERE number='PERSONAL-NUMBER-FIXTURE' RETURNING id
	), attachment AS (
		INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes)
		SELECT id,'report_file','synthetic.pdf','privacy-number-fixture',10 FROM report RETURNING id,case_id
	), extraction AS (
		INSERT INTO report_extractions(attachment_id,fields,version,confirmed_at)
		SELECT id,jsonb_build_array(jsonb_build_object('key','assets','original',$1::text,'value',$2::text,
		       'startParagraph',1,'endParagraph',1)),2,now() FROM attachment RETURNING attachment_id,fields
	), extraction_review AS (
		INSERT INTO report_extraction_reviews(attachment_id,version,changes,operator,confirmed_at)
		SELECT attachment_id,2,jsonb_build_array(jsonb_build_object('key','assets','value',$2::text)),
		       '合成席位',now() FROM extraction RETURNING attachment_id,version
	), rule AS (
		INSERT INTO knowledge_entries(title,category,source,body)
		VALUES('合成标准','standard','合成来源','合成内容') RETURNING *
	), revision AS (
		INSERT INTO knowledge_revisions(entry_id,version,title,category,source,body,tags,updated_at,action)
		SELECT id,version,title,category,source,body,tags,updated_at,'create' FROM rule RETURNING entry_id,version
	), evidence AS (
		INSERT INTO report_compliance_records(report_id,report_version,attachment_id,extraction_version,
		    knowledge_id,knowledge_version,field,decision,comment,operator)
		SELECT a.case_id,1,a.id,r.version,k.entry_id,k.version,e.fields->0,'compliant','合成意见','合成席位'
		FROM attachment a JOIN extraction e ON e.attachment_id=a.id
		JOIN extraction_review r ON r.attachment_id=a.id CROSS JOIN revision k RETURNING attachment_id
	) SELECT attachment_id::text FROM evidence`, "合成联系电话 "+syntheticPhone, "核对证件 "+syntheticID).
		Scan(&attachmentID)
	if err != nil {
		t.Fatal(err)
	}
	return attachmentID
}

// assertProtectedExtractedNumbers 核对报告提取、校对以及合规证据快照同步转换。
// 参数 t、db 为隔离测试环境，protector 和 attachmentID 定位合成密文。
// 返回值 无，数据库出现号码明文、授权解密失败或明文约束可绕过时失败。
func assertProtectedExtractedNumbers(t *testing.T, db *pgxpool.Pool, protector *privacy.Protector, attachmentID string) {
	t.Helper()
	ctx := privacy.WithProtector(t.Context(), protector)
	var original, value, review, evidence string
	err := db.QueryRow(ctx, `SELECT e.fields->0->>'original',e.fields->0->>'value',r.changes->0->>'value',c.field->>'original'
		FROM report_extractions e JOIN report_extraction_reviews r USING (attachment_id)
		JOIN report_compliance_records c USING (attachment_id) WHERE e.attachment_id=$1`, attachmentID).
		Scan(&original, &value, &review, &evidence)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ domain, stored, want string }{
		{"report_extractions.fields.original", original, "合成联系电话 " + syntheticPhone},
		{"report_extractions.fields.value", value, "核对证件 " + syntheticID},
		{"report_extraction_reviews.changes.value", review, "核对证件 " + syntheticID},
		{"report_extractions.fields.original", evidence, "合成联系电话 " + syntheticPhone},
	} {
		decoded, err := privacy.OpenNumberText(ctx, item.domain, item.stored)
		if err != nil || decoded != item.want || item.stored == item.want {
			t.Fatalf("报告副本 %s 未通过加密往返验证", item.domain)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE report_extractions
		SET fields=jsonb_set(fields,'{0,original}',to_jsonb($2::text)) WHERE attachment_id=$1`, attachmentID, syntheticPhone); err == nil {
		t.Fatal("激活后的提取表仍接收标准格式的号码明文")
	}
}

// personalNumberTestProtector 创建只供合成数据验证的独立索引密钥。
// 参数 t 为测试环境，private 为临时 RSA 私钥，seed 区分模拟密钥。
// 返回值 加密测试保护器，配置无效时终止测试。
func personalNumberTestProtector(t *testing.T, private *rsa.PrivateKey, seed byte) *privacy.Protector {
	t.Helper()
	protector, err := privacy.NewProtector(private, bytes.Repeat([]byte{seed}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return protector
}

// assertPersonalStorageState 验证生效状态下的密钥核验、重复执行和明文拒绝。
// 参数 t、db 为隔离库，protector 和 private 为测试中使用的密钥。
// 返回值 无，密钥错误、重复迁移或绕过数据库约束时失败。
func assertPersonalStorageState(t *testing.T, db *pgxpool.Pool, protector *privacy.Protector, private *rsa.PrivateKey) {
	t.Helper()
	ctx := t.Context()
	if err := privacy.VerifyStorage(ctx, db, protector); err != nil {
		t.Fatal(err)
	}
	if err := privacy.VerifyStorage(ctx, db, nil); err == nil {
		t.Fatal("已激活数据库接受了无密钥服务")
	}
	if err := privacy.VerifyStorage(ctx, db, personalNumberTestProtector(t, private, 9)); err == nil {
		t.Fatal("已激活数据库接受了错误索引密钥")
	}
	if err := privacy.EncryptStoredNumbers(ctx, db, protector); err != nil {
		t.Fatal("加密迁移不支持安全重复执行")
	}
	if _, err := db.Exec(ctx, "UPDATE archive_suppliers SET contact_phone=$1", syntheticPhone); err == nil {
		t.Fatal("数据库约束接受了联系方式明文")
	}
}

// seedPersonalContacts 为供应商及实施报备建立旧版明文夹具及真实的供应商审计快照。
// 参数 t、db 为隔离测试环境。
// 返回值 可在迁移后继续核对的供应商及实施报备 ID。
func seedPersonalContacts(t *testing.T, db *pgxpool.Pool) (string, string) {
	t.Helper()
	ctx := t.Context()
	var supplier, report string
	if err := db.QueryRow(ctx, `INSERT INTO archive_suppliers (name,service_type,contact_phone,source)
		VALUES ('合成供应商','测试服务',$1,'合成来源') RETURNING id::text`, syntheticPhone).Scan(&supplier); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE archive_suppliers SET contact_phone=$2,version=2 WHERE id=$1",
		supplier, syntheticPhone+" 转接"); err != nil {
		t.Fatal(err)
	}
	unit, _, org, _ := accessSubjects(t, db)
	filing := accessFiling(t, db, "PERSONAL-NUMBER-FIXTURE", "权限单位甲", "权限机构甲", unit, org)
	err := db.QueryRow(ctx, `INSERT INTO implementation_reports (filing_id,filing_number,system_name,
		organization_name,assessment_org,report_type,reporter,contact,planned_start,planned_end,plan,created_by)
		SELECT id,number,system_name,organization_name,assessment_org,'routine','合成经办',$2,
		CURRENT_DATE,CURRENT_DATE,'合成计划','合成经办' FROM business_cases WHERE id=$1 RETURNING id::text`,
		filing, syntheticID).Scan(&report)
	if err != nil {
		t.Fatal(err)
	}
	return supplier, report
}

type protectedAccount struct {
	username, personKey, usernameSeal, personKeySeal string
	salt, hash                                       []byte
}

// readProtectedAccount 直接核对数据库原始值，以独立确认实际存储形态。
// 参数 t、db 为隔离测试环境，id 为合成账号。
// 返回值 测试账号的标识、密文以及口令摘要。
func readProtectedAccount(t *testing.T, db *pgxpool.Pool, id string) protectedAccount {
	t.Helper()
	var result protectedAccount
	err := db.QueryRow(t.Context(), `SELECT username,person_key,username_ciphertext,person_key_ciphertext,
		password_salt,password_hash FROM access_accounts WHERE id=$1`, id).Scan(&result.username, &result.personKey,
		&result.usernameSeal, &result.personKeySeal, &result.salt, &result.hash)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// assertProtectedLegacyRows 核对迁移不会留下明文、更改业务版本或替换已有口令摘要。
// 参数 t、db 为隔离测试环境，protector、supplier、report、accountID 和 before 为迁移验证夹具。
// 返回值 无，存量数据和历史审计发生不正确变化时失败。
func assertProtectedLegacyRows(t *testing.T, db *pgxpool.Pool, protector *privacy.Protector,
	supplier, report, accountID string, before protectedAccount,
) {
	t.Helper()
	ctx := privacy.WithProtector(t.Context(), protector)
	after := readProtectedAccount(t, db, accountID)
	if !bytes.Equal(before.salt, after.salt) || !bytes.Equal(before.hash, after.hash) {
		t.Fatal("个人号码迁移改变了现有口令摘要")
	}
	name, nameErr := privacy.OpenIdentifier(ctx, "account.username", after.username, after.usernameSeal)
	person, personErr := privacy.OpenIdentifier(ctx, "access_accounts.person_key", after.personKey, after.personKeySeal)
	if after.username == syntheticPhone || after.personKey == syntheticID ||
		nameErr != nil || personErr != nil || name != syntheticPhone || person != syntheticID {
		t.Fatal("历史手机号账号或身份证号码保护不正确")
	}
	var supplierCipher, reportCipher, auditBefore, auditAfter string
	var version, eventCount int
	err := db.QueryRow(ctx, `SELECT s.contact_phone,s.version,i.contact,
		before_values->>'contact_phone',after_values->>'contact_phone',
		(SELECT count(*) FROM archive_registration_events WHERE resource='suppliers' AND record_id=s.id)
		FROM archive_suppliers s JOIN archive_registration_events e ON e.resource='suppliers' AND e.record_id=s.id
		JOIN implementation_reports i ON i.id=$2 WHERE s.id=$1 AND e.version=2`, supplier, report).
		Scan(&supplierCipher, &version, &reportCipher, &auditBefore, &auditAfter, &eventCount)
	if err != nil || version != 2 || eventCount != 2 {
		t.Fatalf("迁移未保留审计记录数量和版本：%v", err)
	}
	for _, item := range []struct{ field, stored, want string }{
		{"archive_suppliers.contact_phone", supplierCipher, syntheticPhone + " 转接"},
		{"archive_suppliers.contact_phone", auditBefore, syntheticPhone},
		{"archive_suppliers.contact_phone", auditAfter, syntheticPhone + " 转接"},
		{"implementation_reports.contact", reportCipher, syntheticID},
	} {
		clear, err := privacy.OpenText(ctx, item.field, item.stored)
		if err != nil || clear != item.want {
			t.Fatalf("字段 %s 未通过加密往返验证", item.field)
		}
	}
}

// assertProtectedRegistrationRead 核对历史注册信息的授权展示、审批和按原号码登录。
// 参数 t、hit 为实际路由测试，admin 为有权审核的会话，registration 为迁移前申请。
// 返回值 无，授权、返回内容或开号登录失败时终止测试。
func assertProtectedRegistrationRead(t *testing.T, hit requestAccess, admin *http.Cookie, registration registrationTestResult) {
	t.Helper()
	body := hit(admin, "GET", registrationPath+"?q="+syntheticID, nil, 200).Body.String()
	if !strings.Contains(body, registration.ID) || !strings.Contains(body, syntheticID) {
		t.Fatal("迁移后的历史申请无法被有权人员按原号码准确查询")
	}
	hit(admin, "POST", registrationPath+"/"+registration.ID+"/review-actions",
		map[string]any{"decision": "approve", "verified": true}, 200)
	operator := hit(nil, "POST", "/api/v1/auth/login",
		map[string]string{"username": syntheticID, "password": testInitialPassword}, 200).Result().Cookies()[0]
	hit(operator, "GET", registrationPath, nil, 403)
}
