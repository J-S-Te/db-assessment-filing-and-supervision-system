ALTER TABLE business_cases ADD COLUMN industry_type text NOT NULL DEFAULT '';

-- 按备案回填当前和历史批次中最近一次已核实的行业，保留既有确认结果。
WITH batches AS (
    SELECT filing_id, revision, policy_version, created_at, id, industry_type
    FROM filing_prechecks
    WHERE status='succeeded' AND check_source='deepseek' AND btrim(industry_type) NOT IN ('', '待核实')
    UNION ALL
    SELECT filing_id, revision, policy_version, created_at, id, industry_type
    FROM filing_precheck_history
    WHERE status='succeeded' AND check_source='deepseek' AND btrim(industry_type) NOT IN ('', '待核实')
), verified AS (
    SELECT DISTINCT ON (b.filing_id) b.filing_id, btrim(b.industry_type) AS industry_type
    FROM batches b
    JOIN business_cases f ON f.id=b.filing_id AND f.kind='filing' AND f.material_revision>=b.revision
    WHERE f.discarded_at IS NULL AND f.industry_type=''
    ORDER BY b.filing_id, b.revision DESC, b.policy_version DESC, b.created_at DESC, b.id DESC
)
UPDATE business_cases f SET industry_type=verified.industry_type
FROM verified WHERE f.id=verified.filing_id AND f.industry_type='';
