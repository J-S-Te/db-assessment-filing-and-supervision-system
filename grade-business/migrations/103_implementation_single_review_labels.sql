-- 在待办和审核时限中统一显示存量及新实施报备的审核节点。
ALTER VIEW workflow_tasks RENAME TO workflow_before_implementation_single_review;

CREATE VIEW workflow_tasks AS
SELECT id,resource,
       CASE WHEN resource='implementations' AND status IN ('pending_initial','pending_final','pending_supervision')
            THEN '实施报备审核' ELSE label END AS label,
       system_name,number,status,organization,institution,applicant_audience,audience,
       stage_at,stage_version,window_kind,explicit_deadline,recipient
FROM workflow_before_implementation_single_review;
