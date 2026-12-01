-- 恢复合并单节点审核时的待办名称，保留已迁移的数据、视图依赖和权限。
CREATE OR REPLACE VIEW workflow_tasks AS
SELECT id,resource,
       CASE WHEN resource='implementations' AND status IN ('pending_initial','pending_final','pending_supervision')
            THEN '实施报备审核' ELSE label END AS label,
       system_name,number,status,organization,institution,applicant_audience,audience,
       stage_at,stage_version,window_kind,explicit_deadline,recipient
FROM workflow_before_implementation_single_review;
