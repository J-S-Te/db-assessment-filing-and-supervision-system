-- 未指定测评机构的运营者变更和注销由监管初审，保留首报和撤回原有分派。
CREATE OR REPLACE VIEW workflow_tasks AS
WITH routing AS (
    SELECT w.*,
           e.case_id IS NOT NULL OR (
               w.resource='filing-applications' AND w.status='pending_initial'
               AND w.applicant_audience='operator' AND w.audience='institution'
               AND w.institution=''
           ) AS regulator_initial
    FROM workflow_before_operator_filing_review w
    LEFT JOIN case_review_events e ON w.resource='filings' AND w.status='pending_initial'
        AND w.audience='institution' AND e.case_id=w.id AND e.version=w.stage_version
        AND e.action='submit' AND e.operator_role IS NOT NULL
)
SELECT id,resource,label,system_name,number,status,organization,institution,applicant_audience,
       CASE WHEN regulator_initial THEN 'regulator' ELSE audience END AS audience,
       stage_at,stage_version,window_kind,explicit_deadline,
       CASE WHEN regulator_initial THEN '' ELSE recipient END AS recipient
FROM routing;
