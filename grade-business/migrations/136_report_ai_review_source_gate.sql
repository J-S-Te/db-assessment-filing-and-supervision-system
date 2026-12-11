-- 独立审核进程只能锁定正式报告的材料版本，无须获得业务报告写入权限。
DO $migration$
DECLARE
    schema_name name := current_schema();
BEGIN
    EXECUTE format($ddl$
        CREATE FUNCTION %1$I.lock_report_ai_review_source(report_id uuid)
        RETURNS SETOF bigint
        LANGUAGE SQL
        VOLATILE
        SECURITY DEFINER
        SET search_path = pg_catalog, pg_temp
        AS $source$
            SELECT material_revision
            FROM %1$I.business_cases
            WHERE id = $1 AND kind = 'report' AND discarded_at IS NULL
            FOR SHARE
        $source$
    $ddl$, schema_name);
    EXECUTE format('REVOKE ALL ON FUNCTION %I.lock_report_ai_review_source(uuid) FROM PUBLIC', schema_name);
END
$migration$;
