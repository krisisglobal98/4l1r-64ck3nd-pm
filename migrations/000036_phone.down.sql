DROP TABLE pm.unit_alias;
DROP TABLE pm.directory_exception;
DROP TABLE pm.phone_extension_event;
DROP TABLE pm.phone_extension_holder;
DROP TABLE pm.phone_extension;
DROP TABLE pm.service_contact;
DROP TABLE pm.phone_system_admin;
DROP TABLE pm.phone_system_building;
DROP TABLE pm.phone_system;

DELETE FROM pm.code_prefix WHERE code IN ('phone_system', 'phone_extension', 'service_contact', 'directory_exception', 'unit_alias');
DELETE FROM pm.system_parameter WHERE param_key IN ('PHONE_VERIFY_MONTHS', 'PHONE_REUSE_COOLDOWN_DAYS', 'PHONE_CALL_SCHEME');
