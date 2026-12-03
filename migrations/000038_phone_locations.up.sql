-- Phone Extension Tahap 4 (multi-location): a telephone system's numbering pattern and its outside dialling.
--   ext_prefixes  the digits an extension of the system starts with ("2" or "1, 2, 3"); NULL: any
--   did_prefix    direct inward dialling: the outside number of an extension is this prefix followed by the extension
--                 (+62 411 55 + 3301 = +62 411 553301); NULL: dial the main number, then the extension
ALTER TABLE pm.phone_system ADD COLUMN ext_prefixes varchar(30) NULL;
ALTER TABLE pm.phone_system ADD COLUMN did_prefix varchar(20) NULL;
