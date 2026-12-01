package operability

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/migrations"
)

// TestQueueSnapshotsOnIsolatedDB 验证真实库的队列计数、等待时长和单队列故障隔离。
// 参数 t 为测试上下文，需要显式设置隔离的 GRADE_BUSINESS_TEST_DSN。
// 返回值 无。
func TestQueueSnapshotsOnIsolatedDB(t *testing.T) {
	pool := queueTestPool(t)
	seedQueueFixture(t, pool)
	var log bytes.Buffer
	observer := New()
	observer.logger = slog.New(slog.NewJSONHandler(&log, nil))
	observer.logDatabase(t.Context(), pool)
	entries := logEntries(t, &log)
	if len(entries) != 3 || entries[0]["wait_seconds_total"] == nil ||
		entries[0]["waited_acquires_total"] == nil || entries[0]["canceled_acquires_total"] == nil {
		t.Fatalf("连接池或任务队列指标缺失: %#v", entries)
	}
	assertQueueSnapshot(t, entries[1], "filing_prechecks", 2, 2, 1, 120)
	assertQueueSnapshot(t, entries[2], "report_extraction_jobs", 1, 1, 1, 180)

	execQueueFixture(t, pool, "ALTER TABLE filing_prechecks RENAME TO unavailable_queue_fixture")
	log.Reset()
	observer.logDatabase(t.Context(), pool)
	entries = logEntries(t, &log)
	if len(entries) != 3 || entries[1]["queue"] != "filing_prechecks" ||
		entries[1]["reason"] != "42P01" {
		t.Fatalf("单队列异常未记录独立采集失败: %#v", entries)
	}
	assertQueueSnapshot(t, entries[2], "report_extraction_jobs", 1, 1, 1, 180)
}

// assertQueueSnapshot 校验工作队列日志反映真实的活跃记录和等待时长。
// 参数 t 为测试，entry 为刚采集的日志，name、queued、running、expired、age 为预期指标。
// 返回值 无。
func assertQueueSnapshot(t *testing.T, entry map[string]any, name string, queued, running, expired, age float64) {
	t.Helper()
	delay, _ := entry["oldest_queued_seconds"].(float64)
	if entry["queue"] != name || entry["queued"] != queued ||
		entry["running"] != running || entry["expired_leases"] != expired ||
		delay < age || delay > age+10 {
		t.Fatalf("队列 %s 指标与数据库记录不一致: %#v", name, entry)
	}
}

// seedQueueFixture 在真实迁移结构中建立两类队列的可计算测试记录。
// 参数 t 为测试上下文，pool 为专用测试连接池。
// 返回值 无。
func seedQueueFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	execQueueFixture(t, pool, `INSERT INTO filing_prechecks
		(filing_id,revision,materials,status,created_at,lease_until)
		SELECT gen_random_uuid(),1,'[]',fixture.status,statement_timestamp()-fixture.age,
			statement_timestamp()+fixture.lease
		FROM (VALUES ('queued',interval '2 minutes',NULL::interval),
		             ('queued',interval '1 minute',NULL),
		             ('running',interval '10 minutes',interval '-1 minute'),
		             ('running',interval '10 minutes',interval '1 minute'),
		             ('succeeded',interval '20 minutes',NULL)) fixture(status,age,lease)`)
	execQueueFixture(t, pool, `WITH filing AS (
			INSERT INTO business_cases(kind,number,assessment_org,level)
			VALUES ('filing','operability-filing','','2') RETURNING id
		), report AS (
			INSERT INTO business_cases(kind,number,assessment_org,filing_id,risk)
			SELECT 'report','operability-report','',id,'low' FROM filing RETURNING id
		), attachments AS (
			INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes)
			SELECT report.id,'report_file','fixture.pdf',fixture.key,1
			FROM report, (VALUES ('queued'),('running'),('succeeded')) fixture(key)
			RETURNING id,case_id,file_key
		)
		INSERT INTO report_extraction_jobs(attachment_id,report_id,status,queued_at,
			claim_token,lease_until)
		SELECT id,case_id,file_key,statement_timestamp()-interval '3 minutes',
			CASE WHEN file_key='running' THEN gen_random_uuid() END,
			CASE WHEN file_key='running' THEN statement_timestamp()-interval '1 minute' END
		FROM attachments`)
}

// execQueueFixture 执行当前测试的 SQL 夹具并报告准备失败。
// 参数 t 为测试上下文，pool 为专用测试连接池，sql 为固定夹具脚本。
// 返回值 无。
func execQueueFixture(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

// queueTestPool 在显式测试库内创建专用命名空间并按发布迁移初始化。
// 参数 t 为负责回收命名空间的测试上下文。
// 返回值 仅指向测试命名空间的数据库连接池。
func queueTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("GRADE_BUSINESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_BUSINESS_TEST_DSN")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(t.Context(), config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	name := fmt.Sprintf("operability_test_%d", time.Now().UnixNano())
	schema := pgx.Identifier{name}.Sanitize()
	execQueueFixture(t, admin, "CREATE SCHEMA "+schema)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	config.ConnConfig.RuntimeParams["search_path"] = name
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := migrations.Apply(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}
