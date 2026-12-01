ALTER TABLE business_cases
    ADD COLUMN report_implementation_id uuid REFERENCES implementation_reports(id),
    DROP CONSTRAINT business_cases_check,
    ADD CONSTRAINT business_cases_kind_fields CHECK (
        (kind='filing' AND filing_id IS NULL AND level IN ('1','2','3','4','5')
            AND risk='' AND report_implementation_id IS NULL)
        OR (kind='report' AND filing_id IS NOT NULL AND level='' AND (
            (risk IN ('low','medium','high') AND (report_implementation_id IS NULL OR number<>''))
            OR (report_implementation_id IS NOT NULL AND status='draft' AND number='' AND risk='')
        ))
    );

CREATE INDEX implementation_reports_report_match
    ON implementation_reports (assessment_org, organization_name, system_name, created_at DESC, id DESC)
    WHERE archived_at IS NULL;
