ALTER TABLE business_cases
    DROP CONSTRAINT business_cases_submission_profile_check,
    ADD CONSTRAINT business_cases_submission_profile_check CHECK (
        submission_profile='legacy'
        OR (kind='report' AND submission_profile='institution_v2')
        OR (kind='report' AND submission_profile='regulator_import' AND report_implementation_id IS NULL
            AND (status='draft' OR assessment_org<>''))
    ),
    DROP CONSTRAINT business_cases_kind_fields,
    ADD CONSTRAINT business_cases_kind_fields CHECK (
        (kind='filing' AND filing_id IS NULL AND level IN ('1','2','3','4','5')
            AND risk='' AND report_implementation_id IS NULL)
        OR (kind='report' AND filing_id IS NOT NULL AND level='' AND (
            (submission_profile='institution_v2' AND risk IN ('','low','medium','high'))
            OR (risk IN ('low','medium','high')
                AND (report_implementation_id IS NULL OR number<>'')
                AND (submission_profile<>'regulator_import' OR number<>''))
            OR ((report_implementation_id IS NOT NULL OR submission_profile='regulator_import')
                AND status='draft' AND number='' AND risk='')
        ))
    );

CREATE INDEX business_cases_approved_filing_report_match ON business_cases
    (organization_name COLLATE "C", system_name COLLATE "C")
    WHERE kind='filing' AND status='approved' AND discarded_at IS NULL AND cancelled_at IS NULL;
