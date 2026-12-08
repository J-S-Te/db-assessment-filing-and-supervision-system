-- 未核定的既有单位保持空值，机构挂接和单位类型不推导行政数据。
ALTER TABLE directory_parties
    ADD COLUMN affiliation text,
    ADD COLUMN superior_department text,
    ADD CONSTRAINT directory_parties_unit_authority
        CHECK ((kind='unit' OR (affiliation IS NULL AND superior_department IS NULL))
          AND (affiliation IS NULL OR affiliation IN ('中央','省','地','县','其他'))
          AND (superior_department IS NULL OR char_length(btrim(superior_department)) BETWEEN 1 AND 200));
