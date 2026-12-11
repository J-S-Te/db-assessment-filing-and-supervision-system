-- 在测试服业务库执行。先由数据库管理员开通 grade_report_review_test 登录角色。
-- 推荐使用专用密码交付渠道，勿把口令写入迁移、日志或工作流输出。
BEGIN;
GRANT USAGE ON SCHEMA public TO grade_report_review_test;
GRANT SELECT (id, display_name, role_code, area_code, subject_id, subject_kind, must_change_password, enabled)
    ON access_accounts TO grade_report_review_test;
GRANT SELECT ON access_sessions TO grade_report_review_test;
GRANT UPDATE (last_seen_at) ON access_sessions TO grade_report_review_test;
GRANT INSERT ON access_events TO grade_report_review_test;
GRANT USAGE ON SEQUENCE access_events_id_seq TO grade_report_review_test;
GRANT SELECT ON schema_migrations, personal_number_storage, directory_parties,
    business_cases, case_attachments, case_review_events, filing_prechecks,
    filing_material_policy, filing_withdrawal_requests, knowledge_entries,
    knowledge_revisions, knowledge_tag_catalog TO grade_report_review_test;
GRANT EXECUTE ON FUNCTION lock_report_ai_review_source(uuid) TO grade_report_review_test;
GRANT SELECT, INSERT ON report_ai_review_runs, report_ai_review_events,
    report_ai_review_uploads, report_ai_review_decisions TO grade_report_review_test;
GRANT UPDATE ON report_ai_review_runs TO grade_report_review_test;
GRANT USAGE ON SEQUENCE report_ai_review_events_id_seq, report_ai_review_decisions_id_seq TO grade_report_review_test;
COMMIT;
