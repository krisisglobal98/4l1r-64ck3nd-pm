UPDATE pm.charge_code SET charge_group = 'other' WHERE charge_group = 'input_vat';
ALTER TABLE pm.charge_code DROP CONSTRAINT charge_code_group_check;
ALTER TABLE pm.charge_code ADD CONSTRAINT charge_code_group_check CHECK (charge_group IN ('freight', 'origin', 'destination', 'customs', 'trucking', 'warehouse', 'document', 'insurance', 'surcharge', 'other'));
