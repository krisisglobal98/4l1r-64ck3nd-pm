-- Kelompok biaya "PPN Masukan" (input_vat): the PPN a vendor bills (LKT/production "PPN MASUKAN PEB", "PPN MASUKAN
-- HANDLING", ...). Pricing still records it (it is paid to the vendor), but it is the company's tax credit, not the
-- job's cost: Freight Forwarding leaves it out of costs and gross profit. Charge codes named so join the group.
ALTER TABLE pm.charge_code DROP CONSTRAINT charge_code_group_check;
ALTER TABLE pm.charge_code ADD CONSTRAINT charge_code_group_check CHECK (charge_group IN ('freight', 'origin', 'destination', 'customs', 'trucking', 'warehouse', 'document', 'insurance', 'surcharge', 'input_vat', 'other'));
UPDATE pm.charge_code SET charge_group = 'input_vat', updated_at = now(), version = version + 1
WHERE upper(btrim(name)) LIKE 'PPN MASUKAN%' AND charge_group <> 'input_vat' AND NOT is_deleted;
