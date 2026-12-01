ALTER TABLE business_cases
    DROP CONSTRAINT business_cases_kind_fields,
    ADD CONSTRAINT business_cases_kind_fields CHECK (
        (kind='filing' AND filing_id IS NULL AND level IN ('1','2','3','4','5')
            AND risk='' AND report_implementation_id IS NULL)
        OR (kind='report' AND filing_id IS NOT NULL AND level='' AND (
            (submission_profile='institution_v2' AND risk IN ('','low','medium','high'))
            OR (risk IN ('low','medium','high') AND (report_implementation_id IS NULL OR number<>''))
            OR (report_implementation_id IS NOT NULL AND status='draft' AND number='' AND risk='')
        ))
    );
