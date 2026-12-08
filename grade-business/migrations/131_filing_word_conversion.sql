-- 旧 Word 转换状态跟随不可变的已上传附件，复用附件队列来源。
ALTER TABLE case_attachments
    ADD COLUMN filing_word_cached_at timestamptz,
    ADD COLUMN filing_word_convert_after timestamptz,
    ADD COLUMN filing_word_convert_attempt smallint NOT NULL DEFAULT 0
        CHECK (filing_word_convert_attempt >= 0);

CREATE INDEX case_attachments_filing_word_pending ON case_attachments (uploaded_at,id)
    WHERE superseded_at IS NULL AND filing_word_cached_at IS NULL
    AND filing_word_convert_attempt < 3
    AND ((kind IN ('filing_form','classification_report','filing_document','supporting')
          AND lower(file_name) LIKE '%.doc')
        OR (kind='filing_package' AND lower(file_name) LIKE '%.zip'));
