DO $$
DECLARE r record;
BEGIN
    FOR r IN SELECT schemaname, tablename, policyname FROM pg_policies WHERE schemaname = 'pm' AND qual LIKE '%SELECT%'
    LOOP
        EXECUTE format('ALTER POLICY %I ON %I.%I USING (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid) WITH CHECK (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)', r.policyname, r.schemaname, r.tablename);
    END LOOP;
END $$;
