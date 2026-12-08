ALTER TABLE filing_prechecks
    ADD COLUMN IF NOT EXISTS target_images_authorized boolean NOT NULL DEFAULT false;
ALTER TABLE filing_precheck_history
    ADD COLUMN IF NOT EXISTS target_images_authorized boolean NOT NULL DEFAULT false;
