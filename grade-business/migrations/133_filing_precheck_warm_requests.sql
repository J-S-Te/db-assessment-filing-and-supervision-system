-- 材料登记和送初审与预热请求同一事务提交，后台只读取已提交的当前版本。
CREATE TABLE filing_audit_warm_requests (
    filing_id uuid PRIMARY KEY REFERENCES business_cases(id) ON DELETE CASCADE,
    revision bigint NOT NULL,
    available_at timestamptz NOT NULL DEFAULT statement_timestamp()
);
CREATE INDEX filing_audit_warm_requests_available ON filing_audit_warm_requests (available_at,filing_id);

CREATE FUNCTION queue_filing_audit_warm_request() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.kind <> 'filing' THEN
        RETURN NEW;
    END IF;
    IF NEW.discarded_at IS NOT NULL THEN
        DELETE FROM filing_audit_warm_requests WHERE filing_id=NEW.id;
    ELSIF NEW.material_revision IS DISTINCT FROM OLD.material_revision
       OR (NEW.status='pending_initial' AND OLD.status IS DISTINCT FROM NEW.status) THEN
        INSERT INTO filing_audit_warm_requests (filing_id,revision,available_at)
        VALUES (NEW.id,NEW.material_revision,statement_timestamp())
        ON CONFLICT (filing_id) DO UPDATE SET revision=EXCLUDED.revision,available_at=EXCLUDED.available_at;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER filing_audit_warm_request AFTER UPDATE OF material_revision, status, discarded_at ON business_cases
    FOR EACH ROW EXECUTE FUNCTION queue_filing_audit_warm_request();
