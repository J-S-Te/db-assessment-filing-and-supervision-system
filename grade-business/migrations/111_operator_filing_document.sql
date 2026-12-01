ALTER TABLE case_attachments
    DROP CONSTRAINT case_attachments_kind_check,
    ADD CONSTRAINT case_attachments_kind_check CHECK (kind IN (
        'filing_form','classification_report','filing_package','filing_document','report_file','supporting',
        'remediation_plan','assessment_conclusion','issues_recommendations','cover_basic_statement',
        'cloud_extension','big_data_extension','major_risk_recommendations'
    ));
