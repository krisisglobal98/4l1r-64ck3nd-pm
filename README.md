# ALIR Portal Master service

Backend of Portal Master for the ALIR frontend (`../ALIR`). Go 1.25, PostgreSQL, standard library HTTP.
It serves every master of **Organisasi & Approval**: Level Organisasi, Jenis Unit Operasional, Unit Organisasi
(Struktur organisasi), Grade Jabatan, Jabatan, Posisi (Jabatan & pejabat), Aturan Approval, Delegasi and Approval
Custom (Alur approval); and Karyawan with the Employee Management masters it uses (Jenis Hubungan Kerja, formerly Status Kepegawaian; Lokasi Kerja; Alasan Perubahan; Jenjang
Pendidikan, Shift Kerja); and the global reference masters: **Keuangan & Pajak** (Mata Uang, Bank, Syarat
Pembayaran, Jenis Pajak), **Geografi & Lokasi** (Negara, Kota) **Mitra Bisnis** (Mitra Bisnis, Tenaga Penjualan) and **Logistik & Pengiriman** (Incoterms, Jenis Kontainer, Kemasan,
Satuan, Komoditas, Moda & Layanan) with Pelabuhan & Lokasi; Kurs, Kode Biaya and Rekening Bank Perusahaan
(Keuangan & Pajak); and **Dokumen** (Jenis Dokumen); for the Meeting Room module (bookings in `../ALIR_MR_SERVICE`) Gedung & Kantor
(Geografi & Lokasi, `/pm/masters/buildings`, with the IANA zone of the building's clock), Fasilitas Ruang
(`/pm/masters/room-amenities`) and Ruang Rapat (`/pm/masters/meeting-rooms`: seats, floor, opening hours, longest booking,
approval, weekends, person in charge, amenities), and the number pattern `MR.BOOK`; for the Kalender Perusahaan module
(events in `../ALIR_CALENDAR_SERVICE`) Hari Libur (`/pm/masters/holidays`, one per date, company-wide), Kalender Kerja
(`/pm/masters/work-calendars`: working days and hours of an org unit on its zone; units without one follow their parent,
then the company default) and Jenis Agenda (`/pm/masters/agenda-types`: colour, icon, restricted to agenda managers, creator roles — Auth role
codes, empty = everyone — and approval none|required for events published beyond their owner), with
reads for every signed-in user: `GET /pm/work-days?unit=&from=&to=`, `GET /pm/work-calendars`, `GET /pm/agenda-types`;
Grup Kalender (`/pm/masters/calendar-groups`: members are employees, across units) and the caller's place in the
organisation, `GET /pm/org/me` (units of the positions held or acting and every unit above, units headed and below,
the token's organisation scope `ou` and below, groups) with the tree for filters, `GET /pm/org/units`; Sumber Kalender
(`/pm/masters/calendar-sources`, global, platform admin: the modules whose `GET <feedUrl>?from=&to=` the calendar reads
with the viewer's token — key, feed URL, menu right needed, colour, icon), read by everyone at `GET /pm/calendar-sources`.
For e-Knowledge (documents and FAQ in `../ALIR_KNOWLEDGE_SERVICE`): Kategori Pengetahuan (`/pm/masters/knowledge-categories`,
global, platform admin, MKG###: related module — a Beranda application id, empty = general — and order), read by everyone
at `GET /pm/knowledge-categories` (migration 000053 seeds FAQ, Panduan Pengguna, SOP, Kebijakan Perusahaan, Materi Pelatihan).
For Ticket Support (tickets in `../ALIR_TICKETSUPPORT_SERVICE`, migration 000054): Kategori Tiket (`/pm/masters/ticket-categories`,
MKI###: two levels by `parentCode`, kind incident|request|question, ALIR module, approval none|supervisor|coordinator for
requests, confidential, default priority, response/resolve minutes that replace the priority's, extra form fields, order;
seeded with the IT helpdesk tree and "Aplikasi ALIR" with a subcategory per module), Prioritas & SLA
(`/pm/masters/ticket-priorities`, MSL###: rank 1–9, colour, response/resolve working minutes, 24×7, warning percent,
escalation 1 and 2 minutes, and the impact × urgency cells `person|unit|company:low|medium|high` — each cell in one
priority; seeded P1–P4), Tim Penanganan (`/pm/masters/ticket-teams`, MTH###: categories, work locations, central, members and
coordinators — Karyawan —, the org unit whose Kalender Kerja times the SLA; a category at a location has one active team, a
category one central team; seeded "Tim Helpdesk TI", central for every top-level category) and Kode Penyelesaian
(`/pm/masters/ticket-resolutions`, MRS###: outcome for the root-cause report). Every signed-in user reads what is in use at
`GET /pm/ticket-categories`, `/pm/ticket-priorities`, `/pm/ticket-teams` (members with their employee id and coordinator flag)
and `/pm/ticket-resolutions`. Number pattern `TKT.TICKET`, parameters `TICKET_*` (module ticket-support), form `ticket.create`.
For Project Management (projects in `../ALIR_PROJECT_SERVICE`, migrations 000055 and 000056): Status Tugas
(`/pm/masters/project-statuses`, MSG###: category todo|doing|done — fixed while a template uses the status —, colour, order),
Template Proyek (`/pm/masters/project-templates`, MTR###: way of working kanban|scrum|phased, the board as rows
`{statusCode, columnName, wipLimit}` — rows with the same column name share a column, an empty one is named after the status;
2–12 statuses, at least one open and one done —, labels, phases with working days and first work items; phases only when
phased) and Jenis Proyek (`/pm/masters/project-types`, MJY###: the template offered, and at most 20 extra fields for the items of its projects). Seeded: 6 statuses, 3 templates, 4
kinds. Every signed-in user reads what is in use at `GET /pm/project-types`, `/pm/project-statuses` and
`/pm/project-templates` (the board worked out into columns; the first template is the default; a record without an order, 0, comes last). A project copies its template,
so these masters never change a running project.
For Absensi (schedules, attendance and leave in `../ALIR_ATTENDANCE_SERVICE`, migration 000057): Shift Kerja gains break, late and
early tolerance and the punch windows before and after (shift and windows together at most 24 hours, so a punch belongs to one
shift); Pola Jadwal (`/pm/masters/work-patterns`, MJW###: a cycle of up to 62 days, each a shift or a day off, starting on Monday
— then 7, 14, 21 … days — or on the assignment date; `followHoliday` for offices), Kode Kehadiran
(`/pm/masters/attendance-codes`, MKH###: symbol for the recap, daily result it stands for, workday / paid / cuts wage) and Jenis
Cuti dan Izin (`/pm/masters/leave-types`, MJC###: quota per year, per request or none, workdays or calendar days, who may apply,
approval steps, documents and whether they are medical). Seeded: 11 codes and 13 leave types; shifts and patterns are the
company's own and are not seeded. HR checks the seeded quotas against the Peraturan Perusahaan before use. Every signed-in user
reads what is in use at `GET /pm/work-shifts`, `/pm/work-patterns`, `/pm/attendance-codes` and `/pm/leave-types` (`?all=true`
adds records out of use, marked `inUse: false`, for reading old days). Aturan Lembur (`/pm/masters/overtime-rules`, MLB###,
migration 000058) says how overtime counts: the multipliers for a workday, a day off or holiday in a 5- and in a 6-day week, and an
official holiday on the shortest workday; rounding; the daily and weekly hours warned about; from how many hours food and
drink are due; and the grades and jabatan not owed overtime pay, which needs the company regulation that says so. Seeded with
PP 35/2021. The rule of a date is the active one in force then with the latest start; the attendance service reads them at
`GET /pm/overtime-rules`, with the exempt grades worked out into jabatan. Lokasi Absen (`/pm/masters/attendance-locations`,
MLN###, migration 000059) is where attendance may be recorded with a phone: a point, a radius of 20 to 5000 m (100 unless
said otherwise) and the Lokasi Kerja it belongs to, which may have several. The attendance service reads them at
`GET /pm/attendance-locations`; who may use a phone is decided there.
For e-Arsip (records in their own service later): Jadwal Retensi (`/pm/masters/retention-schedules`: years active and
inactive, final action destroy|permanent|review, counted from the document date, its year end or an event the source
module reports, legal basis), Tingkat Kerahasiaan (`/pm/masters/security-levels`: rank, download, print, watermark;
seeded Biasa…Sangat Rahasia), Kategori Perlindungan (`/pm/masters/protection-categories`: holder roles; seeded Personalia,
Keuangan, Legal) and Klasifikasi Arsip (`/pm/masters/archive-classes`: tree with the typed class code, KU.03.01; schedule,
level, category and number format apply down the tree), with what applies to each class read by every signed-in user at
`GET /pm/archive-classes[/{code}]`; number format `ARS` = `ARS/{KLAS}/{YYYY}/{SEQ:5}` counted per class (scope `class`). For Serah Arsip: Sumber Arsip
(`/pm/masters/archive-sources`: the module's key at e-Arsip and the link back to its transaction) and Peta Klasifikasi
Sumber (`/pm/masters/archive-source-maps`: per source and document type the class, a stricter level, declared at once
or not); e-Arsip reads a registered source with `GET /pm/archive-sources/{key}` (any signed-in user).
For Buku Tamu (visits in `../ALIR_MVISIT_SERVICE`): Jenis Tamu (`/pm/masters/visitor-types`: origin external|internal,
badge colour, identity seen, company required, escort required, pass days 1–31; 12 seeded per tenant), Tujuan Kunjungan
(`/pm/masters/visit-purposes`: optionally for some kinds; 10 seeded), Pos Penerimaan (`/pm/masters/reception-posts`: a
lobby or guard post of a building, hours on the building's clock, group as leader + head count allowed or not, the
employees on duty) and Penerima Tamu Unit (`/pm/masters/unit-receivers`: one per unit, receivers in the order they are
told; an empty name is the unit's), read by every signed-in user at `GET /pm/visitor-types`, `/pm/visit-purposes`,
`/pm/reception-posts`, `/pm/unit-receivers`; the form `visitor.registration` in Pengaturan Form; number format
`VIS.VISIT` = `VIS/{SEQ:4}/{MM}/{YY}`, which a company may count per building instead (scope `building`, token `{GDG}` =
the building's code); System Parameter `VISITOR_WAIT_REMIND_MINUTES`, `VISITOR_WAIT_ESCALATE_MINUTES`,
`VISITOR_DATA_RETENTION_MONTHS`.
The other masters still come from the frontend's sample data until they move here.

```bash
cp .env.example .env          # MIGRATE_DATABASE_URL (owner), DATABASE_URL (app role alir_pm_app), PM_APP_PASSWORD
make db-roles                 # once per Postgres cluster: the application role alir_pm_app
make migrate-up               # schema pm, built-in levels, code prefixes, then grants for alir_pm_app
make seed-sample              # optional, development/demo only: the ALIR sample organization (seeds/sample_org.sql)
make run                      # http://localhost:8081
```

In ALIR, set `VITE_PM_API_URL=/pm-api` in `.env` and run `npm run dev`. The Vite dev server proxies `/pm-api` here.

Other commands: `make test` (unit tests), `make test-integration` (also Postgres, against `TEST_DATABASE_URL`;
each test rolls back), `make test-e2e` (black-box suite over HTTP, below), `make build`, `make migrate-down`.

## Multi-tenant (one installation, many companies)
Every table has `tenant_id`; codes, NIK and emails are unique **per tenant**; generated codes are numbered per
tenant. Postgres **Row-Level Security** (`tenant_isolation` policy on every table) keeps each company's rows to
itself, so a missed filter in a query cannot leak another company's data:

| Piece | How |
|---|---|
| Who the caller's company is | the `tid` claim of the Authentication token (required); `PM_AUTH_MODE=default-user` (dev/e2e) uses `PM_DEFAULT_TENANT_ID`, or an `X-Tenant-ID` header |
| Per request | one connection, `set_config('app.tenant_id', tid)`; cleared when the connection goes back to the pool |
| The service's database role | `alir_pm_app`: not the owner, not a superuser. **The service refuses to start** on a role that bypasses RLS |
| Migrations, seeds | run as the owner (`MIGRATE_DATABASE_URL`); seeds set `app.tenant_id` themselves |
| A new company | prepared on its first request: the 8 built-in levels and every code prefix (nothing else) |
| Existing data | migration 000010 put every row in the first tenant, "Grup Agro Nusantara" (`00000000-0000-7000-8000-0000000000a1`) |

## API
Contract: `api/openapi.yaml`.

| Method | Path | Answer |
|---|---|---|
| GET | `/pm/masters/levels` | levels by rank |
| GET | `/pm/masters/levels/{code}` | one level (code in any case), 404 |
| POST | `/pm/masters/levels` | 201 with the generated code; 422 `{details: {problems: [{field, message}]}}`; 409 `NO_PREFIX` |
| PUT | `/pm/masters/levels/{code}` | 200; fields sent replace the stored ones, `code` stays; with `version`: 409 `STALE` when someone saved in between |
| DELETE | `/pm/masters/levels/{code}` | 204, a soft delete; 409 for the built-in levels |
| GET, POST | `/pm/masters/unit-types` | as levels (sorted by code; codes MJU001, …) |
| GET, PUT, DELETE | `/pm/masters/unit-types/{code}` | as levels; DELETE 409 while units use the type |
| GET, POST | `/pm/masters/org-units` | units with `levelCode`, `parentCode`, `unitTypeCode` (and their ids); codes MUO001, … |
| GET, PUT, DELETE | `/pm/masters/org-units/{code}` | as levels; DELETE 409 while it is used |
| GET, POST, GET/PUT/DELETE `/{code}` | `/pm/masters/grades`, `/jabatan`, `/positions`, `/approval-rules`, `/delegations`, `/custom-flows`, `/employees`, `/employment-status`, `/education-levels`, `/work-shifts`, `/banks`, `/currencies`, `/countries`, `/cities`, `/payment-terms`, `/tax-types`, `/sales-persons`, `/business-partners`, `/ports`, `/incoterms`, `/containers`, `/packagings`, `/uoms`, `/commodities`, `/service-types`, `/exchange-rates`, `/charges`, `/accounts`, `/company-bank-accounts`, `/company-profiles`, `/system-parameters`, `/document-types` | the same contract; relations by code (`gradeCode`, `levelCode`, `unitCode`, `jabatanCode`, `reportsToCode`, `positionCode`, `ruleCodes`, `ruleCode`, `scopeUnitCode`, `stepCodes`) |
| GET | `/healthz`, `/readyz` | process up; database reachable |

Errors are `{code, message, details?}` with Indonesian messages, the shape the ALIR API client reads, also for an
unknown address (404 `NOT_FOUND`), a wrong method (405 `METHOD_NOT_ALLOWED`), a body over 1 MiB (413 `TOO_LARGE`)
and malformed JSON (400). A value the database refuses is a 400, never a 500. Every response
carries `X-Request-ID`; a caller's id is kept and logged.

## Layout (hexagonal, one folder per master)
```
cmd/pm-service/        wiring: config, database, routes, server
internal/platform/     shared by every master
  record/              standard columns of every master table and their checks
  codeprefix/          generated codes from pm.code_prefix (ML001, …)
  config/              .env and environment
  database/            pgx pool; InTx puts the transaction in the context
  httpx/               JSON, error body, request id, logging, recover
  access/              who calls and may(user, menu, action)
  apperr/              errors of the use cases (status, code, message)
  outbox/              events written in the same transaction
  master/              the shared use-case shell (codes, version, merge, soft delete with usage, events, routes)
  refs/                lookups of related rows by code (locked for the save) and who uses a row (delete checks)
internal/orglevel/      Level Organisasi (the pilot every master copies)
  domain.go            Level and its rules (no database, no HTTP)
  service.go           use cases and the ports they need (Repository, TxRunner, Codes, Events)
  postgres.go          Repository on pm.org_level
  http.go              routes
internal/unittype/      Jenis Unit Operasional, same files on pm.unit_type
internal/orgunit/       Unit Organisasi on pm.org_unit: the tree and its relations (levels, unit types, parent)
internal/grade/ … customflow/  the other masters on the shared shell: one file each (Spec + Repo)
seeds/                 sample data for development (make seed-sample), never run by migrations
migrations/            golang-migrate
test/e2e/              black-box suite: main_test.go (shared), one file per master
```
Dependencies point inward: `http.go` → `service.go` → `domain.go`. `postgres.go` implements the port that
`service.go` declares.

### Adding a master
1. Add a migration for its table: the standard columns first (copy them from `000006`), then the page's own.
   Add its row to `pm.code_prefix` (code = table name, prefix, digits). Lists of a record are detail tables with
   `ON DELETE CASCADE`, replaced on save.
2. Write `internal/<master>/<master>.go` on the shared shell, as `internal/grade` (the smallest) or
   `internal/position` (relations): the record (`record.Base` + its own fields), `Parse`, `values`, a `Spec`
   (`Check` resolves relations with `refs.Pick`) and a `repo`. Add who points to its rows to `usage` in
   `internal/platform/refs`, so deletes are checked.
   A relation to a master that is not in this service yet is a nullable `<name>_id uuid` column without a foreign
   key, left NULL and not read from the body (see `unit_type.head_jabatan_id`); add the key when that master moves.
3. Register it in `cmd/pm-service/main.go`.
4. Copy `test/e2e/unit_types_test.go` for the master and add its table to `reset()` in `test/e2e/main_test.go`.
5. In ALIR, add it to `PM_MASTERS` in `src/services/api/remoteApi.ts` (path and collection, plus `fromApi`/`toApi`/
   `fields` when the page's model differs from the API, as `src/services/org/orgUnitApi.ts`); the structure answers
   (`/pm/data`, `/org/structure`) then take its list from here. Give the form the standard fields (`auto` code,
   description, validity, active) and mark relations not served yet with `pending`.

## Standard columns of every master table
Every master table starts with the same blocks. The columns of its own page come after them, in the table and in
the JSON (see `migrations/000001_org_level.up.sql` and `internal/platform/record`):

| Block | Columns | Set by |
|---|---|---|
| Primary key | `id uuid` (UUIDv7, `pm.uuid_v7()`) | database |
| Master data | `code` (40, unique in any case), `name` (150), `description` (500) | code: service; rest: form |
| Status | `is_active`, `is_deleted` | form / delete |
| Workflow | `state` (where the record is in its approval), `status` (approved, void, cancelled, posted, …), `remark`, `approval_level_required`, `approved_at`, `approved_by` | approval flow, never the form |
| Validity | `valid_from`, `valid_to` (dates, inclusive) | form |
| Audit | `created_at/by`, `updated_at/by`, `deleted_at/by`, `version` | service |

- **Ids and codes:** relations inside a service use `id`. A UUID is copied as is when data moves to another
  database, so a migration keeps relations intact. `code` is the business key: unique, fixed once saved, and used
  for import, export, integration and mapping data from legacy systems.
- **Time:** every instant is `timestamptz`, an absolute moment stored in UTC and never in a regional zone. The pool
  sets `timezone=UTC` on every session, every time comes from the database's `now()` (one clock for all instances),
  and the API answers RFC 3339 in UTC (`…Z`). `valid_from`/`valid_to` are business dates and have no zone.
- **User ids** in `*_by` are UUIDs from the Authentication service, with no foreign key across services. For now
  the id is `PM_DEFAULT_USER_ID`. The seed rows use the system user `00000000-0000-7000-8000-000000000000`.
- **Codes are generated**, never typed: prefix + next number from the master's row in `pm.code_prefix`, padded to
  `digits` (`org_level` → `ML001`). The number is taken inside the save transaction; the row lock keeps parallel
  saves apart and a failed save gives its number back. A number whose code is already taken is skipped. The table
  is the setup data of the future master *Prefix Kode Master*. The five built-in levels keep their codes (`group`,
  …, `unit`) because the frontend and Authentication refer to them by name.
- **Delete is soft:** the row is marked deleted and inactive and leaves every answer. Its code stays taken, because
  other masters refer to a level by its code.

## Rules worth knowing

- **Karyawan and Employee Management.** System Parameter `EMPLOYEE_SOURCE` (`PM` default, `EM`) says where a company
  keeps its employees. With `EM`, every change of Karyawan (create, update, delete, upload) is refused with 403
  `EMPLOYEE_MANAGED_BY_EM` unless it comes with the Employee Management service's token (subject `access.ServiceEM`,
  made by Authentication). Only that service sets `lifecycleState` (candidate, active, leaving, left) and `endDate`;
  Status aktif follows the state. Otherwise the state follows Status aktif. The JSON key `nik` is the company's
  employee number ("No. Induk Karyawan"), never the national identity number.
- **Access:** every use case calls `access.Require(ctx, menu, action)`. The caller comes from the access token of
  the Authentication service (`PM_AUTH_MODE=jwt`, the default): EdDSA signature by a key of its JWKS
  (`PM_AUTH_JWKS_URL`), issuer `PM_AUTH_ISSUER`, audience `alir`, expiry; the grants travel in the token. No token:
  401 `SIGNED_OUT`; expired: 401 `TOKEN_EXPIRED` (ALIR refreshes and repeats); a missing grant: 403.
  `PM_AUTH_MODE=default-user` gives every request `PM_DEFAULT_USER` with full access: development and `make test-e2e`
  only.
- **Events:** every create, update or delete writes `pm.org_level.created|updated|deleted` (with the record id, code
  and actor id) to `pm.outbox` in the same
  transaction. No relay publishes them yet; it comes with the event bus (Authentication's copy of the org structure
  will subscribe).
- **Built-in levels** (`group`, `region`, `wilayah`, `company`, `unit`) cannot be deleted while units and job titles
  live outside this service. Their names and ranks can change.
- **Seeded unit types** (`EST`, `PKS`, `PLS`, `BLK`, `KTR`) keep their codes (the sample units use them).
- **Usage is checked, not assumed:** a unit type or level used by a live unit cannot be deleted (409, deactivate it
  instead), and a level in use keeps its rank. A unit with units under it cannot be deleted.
- **The tree (Unit Organisasi):** relations are foreign keys by id; the API names them by code (`levelCode`,
  `parentCode`, `unitTypeCode`) and answers both. The parent is a unit on the level just above (the next lower
  rank; none at the top), the unit type is required at the Unit Operasional level and refused elsewhere, a unit's
  level cannot change while units hang under it, and it cannot sit under itself. A new choice of level, parent or
  type must be active; an existing one may stay after it is deactivated. The level, parent and type read for a
  save are locked (`FOR SHARE`) until it commits, so they cannot be deleted under it.
- **Racing saves:** a transaction Postgres aborts for a deadlock or a serialization conflict is run again (up to 4
  times) by `database.InTx`; a unique index that refuses a racing save answers 409 `CONFLICT`. Masters whose rows
  lock each other in both directions (Posisi: A reports to B while B reports to A) set `Spec.Serialize`: every write
  takes one advisory lock first, one fixed order instead of row locks that deadlock.
- **Jabatan & pejabat:** one live grade per rank; a position's job title is at its unit's level; unit and job title
  are fixed once the position exists; one head per unit; the reporting line has no loop; an empty name becomes
  "<jabatan> · <unit>". A job title used by positions keeps its level.
- **Alur approval:** the reach is `steps`, `level` or `amount` bands (rising amounts, the same or a higher level,
  an open band only last); a delegation needs a period; one custom flow per document type and branch, steps in
  order without repeats.
- **Organisation levels 1–3** (`org1`–`org3`, built in, ranks 6–8) are generic levels under the operational
  unit; a company renames them (a plantation: Rayon, Afdeling, Blok). Their units are made in Unit Organisasi under
  an operational unit; user scopes (Authentication) reach down to them.
- **Karyawan:** one live employee per NIK; status kepegawaian required, education, shift and bank optional. A
  position's holder and Plt and a delegation's delegate are employees (Plt never the holder; a delegate never the
  holder of the position). Shift times are wall-clock HH:MM; a shift ending the next day is a night shift. Its
  punch windows and tolerances (minutes) are read by Absensi.
- **Reference masters:** ISO codes (`isoCode` ISO 4217; `iso2`/`iso3` ISO 3166) are separate unique columns; the
  business `code` is still generated (MMU, MNG, MKT, MTP, MPJ). Negara, Mata Uang and Incoterms are **global** (migration
  000020): one set for every tenant, outside Row-Level Security (`Spec.Global`); every company reads them, only the
  platform administrator (token claim `pa`) adds or changes a record, none is deleted (deactivate instead), codes come
  from `codeprefix.Global`. The standard rows (36 currencies, 249 countries of ISO 3166-1, Incoterms 2020) are ensured
  once, globally (`seedGlobal`). Bank adds `swiftCode` (BIC 8 or 11) and `countryCode`. Syarat
  Pembayaran: `days` 0–365 from a `basis` (invoice/receipt/BL date, ETD, ETA, end of month, delivery), optional down
  payment. Jenis Pajak: `ratePct` on `basePct` of the base gives `effectivePct`; PPN/PPnBM are added, PPh withheld.
- **Mitra Bisnis:** one record per legal party with its `roles` (customer, vendor, shipper, consignee, notify_party,
  agent, carrier, trucking, customs_broker, warehouse), never one per role. The lists `addresses`, `contacts` and
  `bankAccounts` are arrays inside the record, replaced as a whole when sent (left out: kept); a problem in a row is
  reported on `<list>.<row>.<cell>`, rows from 0; at most one `primary` row per list, the first when none is marked.
  NPWP 16 digits (a 15-digit one gets a leading 0), NITKU = NPWP + 6 digits, PKP needs NPWP; one live partner per
  NITKU, or per NPWP without NITKU (head office). Customer terms (payment term, currency and an address required for
  the customer role; credit limit, credit hold, sales person) are kept only with the customer or agent role; vendor
  terms (payment term, currency, a withheld PPh) only with a payable role; removing the role clears them.
- **Logistics masters:** each keeps its international code in its own unique column (UN/LOCODE, IATA, ISO 6346,
  UN/ECE Rec. 21 and 20; HS digits only, not unique). A location's UN/LOCODE starts with its country's ISO code, an
  IATA code is for airports only, its city lies in its country. A new tenant gets Incoterms 2020, 10 container types,
  12 packagings and 11 units (seeded while each table is empty). A container's TEU defaults from its length and
  `payloadKg` = max gross − tare. Dangerous goods need a UN number and a class; otherwise both are cleared. A unit's
  `factor` is in its dimension's base (kg, m³, m, m², piece, hour); dimension `other` has none.
- **Kurs:** history, one record per pair, type (`tax`, `bi_middle`, `bank_buy`, `bank_sell`, `internal`) and
  `validFrom` (required); the target currency defaults to IDR and the name is made from pair, type and date.
  `GET /pm/masters/exchange-rates/lookup?from=USD&to=IDR&type=tax&date=YYYY-MM-DD` answers the latest active rate
  valid on that date (404 when none; codes or ISO codes; defaults to=IDR, type=tax, date=today UTC).
- **Kode Biaya:** one code for both sides (`receivable` billed to customers, `payable` paid to vendors; at least one).
  PPN (added) only with receivable, PPh (withheld) only with payable, otherwise cleared; `rates` per container type
  and currency only for basis `container`; a default rate needs a currency except basis `percent` (≤ 100).
- **Bagan Akun (COA)** (`/accounts`, menu `pm.account`): `accountNo` (the company's number, unique), `accountType`
  (cash_bank … other_expense; sets `normalBalance`), `header` (groups detail accounts, never journaled), `parentCode`
  (a header of the same type), `currencyCode` (foreign-currency accounts). **Kode Biaya** points to
  `revenueAccountCode` (when receivable: Pendapatan / Pendapatan Lain-lain) and `costAccountCode` (when payable: HPP /
  Beban / Beban Lain-lain), detail accounts only.
- **Excel import** (masters with `Spec.Import`; all Keuangan & Pajak masters: Kode Biaya, Mata Uang, Kurs, Bank,
  Rekening Bank Perusahaan, Bagan Akun, Syarat Pembayaran, Jenis Pajak — each in its package's `import.go`, built from
  `master.CodeColumn` / `NameColumn` / `ValidityColumns` / `TailColumns` and the converters `Lookup`, `Number`,
  `Integer`, `Date`, `YesNo`, `ByLabel`; cells are read raw, so an Excel date cell and DD/MM/YYYY text both read, and
  `Text` columns keep leading zeros): `GET /{master}/template.xlsx` — sheets Data (header
  row, drop-downs), Petunjuk (each column), and reference sheets (Mata Uang, Pajak, Akun); `POST /{master}/upload`
  (the .xlsx as the body, ≤ 5 MB, ≤ 2000 rows) checks every row through the form's own create/update in one
  transaction and answers `{rows[{row, action, code, name, problems}], added, updated, failed, committed}`;
  `?commit=true` keeps it only when no row fails (a row with a Kode changes only its filled cells). With `Import.Unique`
  (names; Mata Uang also the ISO code, Bank the SWIFT; Bagan Akun the account number, and the name only among the
  accounts under one parent — `ImportUnique.Scope`, the same rule as the form) a row whose value another
  record or an earlier row of the file already has (any case) is never added: the row fails with the existing code,
  and the user chooses to fill Kode with it (update) or fix the file and upload again.
  Mitra Bisnis has one row per partner: its own fields, roles as several labels in one cell (`master.Multi`), and the
  PRIMARY address, contact and bank account as flat columns that `Import.Assemble` puts into the lists (a change by Kode
  replaces the filled cells of the primary rows only); `Import.Alias` names the column of a list field in a problem.
  Also Jenis Kontainer, Satuan, Jenis Dokumen, Pelabuhan & Lokasi (the name unique within its country:
  `ImportUnique.Scope` with `ScopeColumn`/`ScopeTable` checks stored rows too) and Tenaga Penjualan (the employee by
  code or NIK; an inactive sales person may point to an inactive employee, for history). Roles in one cell are
  separated by a comma or semicolon (labels such as "Pelayaran / maskapai" hold a slash).
  Masters without an import answer 501 `NO_IMPORT`.
- **System Parameter** (`/system-parameters`, menu `pm.systemParameter`): named values the modules read by `key`
  (capitals, digits, underscores; unique, never changed), `value`, `module`; known keys are checked
  (`INVOICE_DEFAULT_DUE_DAYS`: 0–365). `GET /pm/parameters/{key}` answers the active one, open to every signed-in user.
- **Profil Perusahaan** (`/company-profiles`, menu `pm.orgUnit`): legal and trade name, NPWP (16 digits; 15 accepted),
  address, city, country, phone, fax, email, website and a logo (data URL: PNG, JPEG, SVG or WebP, about 400 KB at most);
  one per company unit or one for the tenant, and one marked `printDefault`. `GET /pm/company-profile/print?unit=` is
  what documents print (the unit's own, else the default, else the only one; 404 otherwise), open to every signed-in
  user of the tenant.
- **Rekening Bank Perusahaan:** once per bank and number; one `invoiceDefault` per currency and owning unit, never a
  payroll or tax account. **Jenis Dokumen:** a BC code once; export, import or domestic. **Moda & Layanan:** the load
  type fits the mode; FCL always needs containers. New tenants get 17 document types and 10 services.
- **Tenaga Penjualan:** one live record per employee, optional sales unit and commission.
- **Pending relations:** `unit_type.head_jabatan_id` stays NULL until the Jabatan master is served here; the API
  answers `headJabatanId: null` and ignores the head job title the form may send.
- **Codes** are unique in any case, deleted rows included (unique index on `lower(code)`), and looked up in any case.
- **One live level per rank** (`org_level_rank_live`): rank orders the tree and "one level above" is rank − 1.
  A deleted level frees its rank. To swap two ranks, move one to a free rank first.
- **Lost updates:** a change may carry the `version` it was read at (ALIR sends it from the form and the list);
  a different stored version answers 409 `STALE` and nothing is written. Without `version` the last save wins.
- **Text** is trimmed (names), must be valid UTF-8 without NUL, and keeps its line breaks (descriptions).

## Accounting foundation (migration 000050)

The books live in `../ALIR_ACCOUNTING_SERVICE`; the masters they rest on live here (Accounting & Finance concept v3).

| Master | Path | Code | Notes |
|---|---|---|---|
| Template COA (global) | `/pm/masters/coa-templates` | MTC### | one standard chart per group or business type; platform administrator only |
| Akun Template COA (global) | `/pm/masters/coa-template-accounts` | MTA##### | number, type, parent number, `allowDetail` (company may add detail accounts under this header), control kind, cash-flow category |
| Badan Hukum | `/pm/masters/legal-entities` | MBH### | one per company unit (level Perusahaan); NPWP unique; functional currency, fiscal year start month, reporting standard (`sak_ep` default, `sak_indonesia`, `sak_emkm`), book start date |
| Tempat Kegiatan Usaha | `/pm/masters/tax-registrations` | MKU### | one `pusat` per legal entity (NITKU = NPWP + 000000 when empty); branches' NITKU must start with the NPWP |
| Dimensi | `/pm/masters/dimensions` | MDM### | core CC (org units), PC, PRJ seeded per company and fixed; own ones with a parent dimension (no loops) |
| Nilai Dimensi | `/pm/masters/dimension-values` | MND##### | value of a list dimension; parent value from the parent dimension; attributes `key=value; ...` |
| Penentuan Akun | `/pm/masters/account-determinations` | MPK#### | role (RECEIVABLE, REVENUE, OUTPUT_VAT, BANK, ...) → account, optionally per module, document type, legal entity, currency, charge group; the account type must suit the role; one rule per set of conditions |

- `POST /pm/coa-templates/{code}/apply` (pm.account create): links the company's accounts with the template's numbers,
  adds the missing ones (parents first) and lists the company's own accounts. A company follows one template; template
  accounts then change only status, description, validity and dimension rules, are never deleted, and new own accounts
  are detail accounts under an `allowDetail` header.
- Bagan Akun gains `controlKind` (receivable/payable/asset/inventory/bank: modules only), `cashFlowCategory` and
  `dimensions` (rows of dimension + required/forbidden).
- Default accounts: Jenis Pajak `outputVatAccountCode`/`inputVatAccountCode` (PPN) or `whtPayableAccountCode`/
  `whtPrepaidAccountCode` (PPh); Rekening Bank Perusahaan `glAccountCode` (Kas & Bank).
- `POST /pm/legal-entities/{code}/books-open` (pm.legalEntity update; the Accounting service): status `books_open`;
  then the start date, functional currency and fiscal year stay, and the entity is not deleted.
- System Parameters (module accounting): `ACCT_DEFAULT_LEGAL_ENTITY`, `ACCT_SOFT_CLOSE_DAYS`, `ACCT_REOPEN_HOURS`,
  `ACCT_FX_RATE_TYPE`. Format Penomoran seeds `ACCT.JV`, `ACCT.JA`, `ACCT.RV`, `ACCT.OB`, `ACCT.CL` (scope company, `{PT}` =
  the legal entity's Singkatan).
- e2e: `test/e2e/accounting_test.go` (AF01–AF09, AFN01–AFN05, AFS01–AFS02).

## Tests
| Command | What | Database |
|---|---|---|
| `make test` | rules and use cases with an in-memory repository | none |
| `make test-integration` | plus the Postgres repository, each test in a rolled-back transaction | `TEST_DATABASE_URL` |
| `make test-e2e` | black-box over HTTP: positive (P), negative (N), stress (S) scenarios | `TEST_DATABASE_URL`, reset before and after |

`test/e2e/levels_test.go` is the pilot suite for every master: copy it with the master. It starts the service in the
Asia/Jakarta zone on purpose, and its stress part runs 300 parallel creates (codes unique and gap-free), 100 parallel
updates of one record (none lost), deletes racing updates, parallel creates on one rank (exactly one wins), and
3000 reads during writes (p95 under 500 ms; about 50 ms locally).
