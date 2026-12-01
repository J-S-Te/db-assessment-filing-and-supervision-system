ALTER TABLE access_accounts
    DROP CONSTRAINT access_accounts_username_check,
    ADD COLUMN username_ciphertext text NOT NULL DEFAULT '',
    ADD COLUMN person_key_ciphertext text NOT NULL DEFAULT '',
    ADD CONSTRAINT access_accounts_username_storage CHECK (
        (username ~ '^[a-z0-9][a-z0-9._-]{2,63}$' AND username_ciphertext = '')
        OR (username ~ '^PII[.][0-9a-f]{60}$' AND username_ciphertext LIKE 'pii:v1:%')),
    ADD CONSTRAINT access_accounts_person_key_storage CHECK (
        (COALESCE(person_key,'') NOT LIKE 'PII.%' AND person_key_ciphertext = '')
        OR (person_key IS NOT NULL AND person_key ~ '^PII[.][0-9a-f]{60}$' AND person_key_ciphertext LIKE 'pii:v1:%'));

ALTER TABLE operator_registrations
    DROP CONSTRAINT operator_registrations_username_check,
    DROP CONSTRAINT operator_registrations_phone_check,
    ADD COLUMN username_ciphertext text NOT NULL DEFAULT '',
    ADD CONSTRAINT operator_registrations_username_storage CHECK (
        (username ~ '^[a-z0-9][a-z0-9._-]{2,63}$' AND username_ciphertext = '')
        OR (username ~ '^PII[.][0-9a-f]{60}$' AND username_ciphertext LIKE 'pii:v1:%')),
    ADD CONSTRAINT operator_registrations_phone_storage CHECK (
        phone ~ '^1[3-9][0-9]{9}$' OR phone LIKE 'pii:v1:%');

ALTER TABLE archive_suppliers
    DROP CONSTRAINT archive_suppliers_contact_phone_check,
    ADD CONSTRAINT archive_suppliers_phone_storage CHECK (
        length(contact_phone) <= 80 OR contact_phone LIKE 'pii:v1:%');

CREATE TABLE personal_number_storage (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    key_check text NOT NULL CHECK (key_check LIKE 'pii:v1:%'),
    activated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- 与应用侧识别配合，拒绝把显式格式的号码明文写回已激活的报告和证据表。
CREATE FUNCTION report_personal_numbers_protected(payload jsonb, fields text[])
RETURNS boolean LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT NOT EXISTS (
        SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(payload)='array' THEN payload
                                              ELSE jsonb_build_array(payload) END) AS item(value)
        CROSS JOIN unnest(fields) AS field(name)
        WHERE (item.value->>field.name) NOT LIKE 'pii:v1:%'
          AND translate(item.value->>field.name,'０１２３４５６７８９ｘＸ','0123456789xX') ~
              '(^|[^0-9])((86)?1[3-9][0-9]{9}|[0-9]{15}|[0-9]{17}[0-9xX])([^0-9]|$)'
    )
$$;
