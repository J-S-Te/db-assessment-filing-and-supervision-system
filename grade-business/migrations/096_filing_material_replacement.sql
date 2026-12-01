ALTER TABLE case_attachments ADD COLUMN superseded_at timestamptz;

-- 只整理仍可编辑的机构材料，保留已送审的材料和原业务归档关系。
WITH ranked AS (
    SELECT a.id, a.case_id,
           row_number() OVER (PARTITION BY a.case_id,a.kind ORDER BY a.uploaded_at DESC,a.id DESC) AS position,
           bool_or(a.upload_digest IS NOT NULL) OVER (PARTITION BY a.case_id,a.kind) AS institution_upload
    FROM case_attachments a
    JOIN business_cases c ON c.id=a.case_id
    WHERE c.kind='filing' AND c.status IN ('draft','returned') AND NOT c.operator_origin
      AND c.discarded_at IS NULL AND c.cancelled_at IS NULL AND a.merge_history_scope IS NULL
), replaced AS (
    UPDATE case_attachments a SET superseded_at=clock_timestamp()
    FROM ranked r WHERE a.id=r.id AND r.position>1 AND r.institution_upload
    RETURNING a.case_id
)
UPDATE business_cases SET version=version+1,material_revision=material_revision+1
WHERE id IN (SELECT case_id FROM replaced);
