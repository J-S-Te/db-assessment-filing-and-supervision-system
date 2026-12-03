ALTER TABLE filing_material_reviews
    DROP CONSTRAINT filing_material_reviews_rule_id_check,
    ADD CONSTRAINT filing_material_reviews_rule_id_check CHECK (rule_id IN (
        'object_number','system_and_unit','system_information','unit_information',
        'classification_date','seals','responsible_person','protection_level','assets',
        'business_description','carried_data','responsible_entity','filing_certificate'
    ));
