package phone

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

/* Kontak Layanan (menu pm.serviceContact): a function people call whoever is on duty — helpdesk, security, clinic,
   emergency — for one building or every building. Its extensions point to it (Nomor Ekstensi); a number outside the
   PBX (118, a hospital) is kept here. */

var Categories = []string{"helpdesk", "security", "health", "emergency", "facility", "general"}

var CategoryLabels = map[string]string{"helpdesk": "Helpdesk / TI", "security": "Keamanan", "health": "Kesehatan", "emergency": "Darurat",
	"facility": "Fasilitas / GA", "general": "Umum"}

type ServiceContact struct {
	record.Base
	Category       string  `json:"category"`
	BuildingCode   *string `json:"buildingCode"` // nil: every building
	BuildingName   *string `json:"buildingName"` // read only
	IsEmergency    bool    `json:"isEmergency"`
	ExternalNumber *string `json:"externalNumber"`
	Aliases        *string `json:"aliases"`
	buildingID     *string
}

type ServiceContactInput struct {
	record.Input
	Category       string
	BuildingCode   *string
	BuildingID     *string
	IsEmergency    bool
	ExternalNumber *string
	Aliases        *string
}

func ParseServiceContact(v record.Values) (ServiceContactInput, record.Problems) {
	var p record.Problems
	in := ServiceContactInput{Input: record.ParseInput(v, &p)}
	in.Category = record.ChoiceOr(v, "category", "Jenis layanan", Categories, "general", &p)
	in.BuildingCode = record.OptionalText(v, "buildingCode", "Gedung", record.MaxCode, &p)
	in.IsEmergency = record.Bool(v, "isEmergency", "Kontak darurat", in.Category == "emergency", &p)
	in.ExternalNumber = optionalNumber(v, "externalNumber", "Nomor luar", &p)
	in.Aliases = parseAliases(v, "aliases", "Kata pencarian", false, &p)
	return in, p
}

func serviceContactValues(x ServiceContact) record.Values {
	v := record.ValuesOf(x.Base)
	v["category"], v["buildingCode"], v["isEmergency"] = x.Category, record.Opt(x.BuildingCode), x.IsEmergency
	v["externalNumber"], v["aliases"] = record.Opt(x.ExternalNumber), record.Opt(x.Aliases)
	return v
}

func NewServiceContacts(db *database.DB) *master.Service[ServiceContact, ServiceContactInput] {
	return &master.Service[ServiceContact, ServiceContactInput]{
		Spec: master.Spec[ServiceContact, ServiceContactInput]{
			Menu: "pm.serviceContact", Table: "service_contact", Noun: "Kontak layanan", Import: serviceContactImport(db),
			BeforeDelete: func(ctx context.Context, stored ServiceContact) error {
				if err := mayManage(ctx, db, stored.buildingID); err != nil {
					return err
				}
				if !stored.IsEmergency {
					return nil
				}
				return guardInForce(ctx, db, DocEmergency, "pm.serviceContact", stored.State)
			},
			Base: func(x *ServiceContact) *record.Base { return &x.Base }, Values: serviceContactValues, Parse: ParseServiceContact,
			SetCode: func(in *ServiceContactInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *ServiceContactInput, stored *ServiceContact, p record.Problems) (record.Problems, error) {
				self := ""
				var kept *string
				if stored != nil {
					self, kept = stored.ID, stored.buildingID
					if err := mayManage(ctx, db, stored.buildingID); err != nil {
						return p, err
					}
					if stored.IsEmergency {
						if err := guardInForce(ctx, db, DocEmergency, "pm.serviceContact", stored.State); err != nil {
							return p, err
						}
					}
				}
				b, err := refs.Pick(ctx, db, "building", "buildingCode", "Gedung", in.BuildingCode, kept, &p)
				if err != nil {
					return p, err
				}
				in.BuildingID = nil
				if b != nil {
					in.BuildingID = &b.ID
				}
				if in.BuildingCode == nil || b != nil {
					if err := mayManage(ctx, db, in.BuildingID); err != nil {
						return p, err
					}
				}
				if in.BuildingCode != nil && b == nil || in.Name == "" || p.Has("name") {
					return p, nil
				}
				var other string
				err = db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.service_contact WHERE lower(name) = lower($1) AND NOT is_deleted AND id::text <> $2
					AND building_id IS NOT DISTINCT FROM $3::uuid`, in.Name, self, in.BuildingID).Scan(&other)
				switch {
				case err == nil:
					where := "semua gedung"
					if b != nil {
						where = b.Name
					}
					p.Add("name", fmt.Sprintf("Kontak layanan %s untuk %s sudah ada (%s).", in.Name, where, other))
				case !errors.Is(err, pgx.ErrNoRows):
					return p, err
				}
				return p, nil
			},
		},
		Repo: serviceContactRepo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type serviceContactRepo struct{ db *database.DB }

var serviceContactSel = `SELECT ` + record.ColumnsAs("x") + `, x.category, b.code, b.name, x.is_emergency, x.external_number, x.aliases, x.building_id::text
	FROM pm.service_contact x LEFT JOIN pm.building b ON b.id = x.building_id`

func scanServiceContact(row pgx.Row) (ServiceContact, error) {
	var x ServiceContact
	err := x.Scan(row, &x.Category, &x.BuildingCode, &x.BuildingName, &x.IsEmergency, &x.ExternalNumber, &x.Aliases, &x.buildingID)
	return x, err
}

func (r serviceContactRepo) List(ctx context.Context) ([]ServiceContact, error) {
	return master.Rows(ctx, r.db, scanServiceContact, serviceContactSel+` WHERE NOT x.is_deleted ORDER BY x.is_emergency DESC, b.name NULLS FIRST, lower(x.name)`)
}

func (r serviceContactRepo) Get(ctx context.Context, code string, forUpdate bool) (ServiceContact, error) {
	q := serviceContactSel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scanServiceContact, q, code)
}

func (r serviceContactRepo) Insert(ctx context.Context, in ServiceContactInput, actor string) (ServiceContact, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.service_contact (code, name, description, is_active, valid_from, valid_to, created_by,
		category, building_id, is_emergency, external_number, aliases) VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Category, in.BuildingID, in.IsEmergency, in.ExternalNumber,
		in.Aliases).Scan(&id); err != nil {
		return ServiceContact{}, err
	}
	if err := r.approval(ctx, id, in.IsEmergency); err != nil {
		return ServiceContact{}, err
	}
	return master.One(ctx, r.db, scanServiceContact, serviceContactSel+` WHERE x.id = $1`, id)
}

func (r serviceContactRepo) Update(ctx context.Context, id string, in ServiceContactInput, actor string) (ServiceContact, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.service_contact SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		category = $7, building_id = $8, is_emergency = $9, external_number = $10, aliases = $11, updated_at = now(), updated_by = $12, version = version + 1
		WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Category, in.BuildingID, in.IsEmergency,
		in.ExternalNumber, in.Aliases, actor); err != nil {
		return ServiceContact{}, err
	}
	if err := r.approval(ctx, id, in.IsEmergency); err != nil {
		return ServiceContact{}, err
	}
	return master.One(ctx, r.db, scanServiceContact, serviceContactSel+` WHERE x.id = $1`, id)
}

// approval sets the state of a saved contact: an emergency contact waits for approval when the company wants it
// (Pengaturan Persetujuan phone.emergencyContact); any other is in force.
func (r serviceContactRepo) approval(ctx context.Context, id string, emergency bool) error {
	state := StateApproved
	if emergency {
		var err error
		if state, err = saveState(ctx, r.db, DocEmergency, "pm.serviceContact"); err != nil {
			return err
		}
	}
	return setState(ctx, r.db, "service_contact", id, state)
}

func (r serviceContactRepo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "service_contact", id, actor)
}

func serviceContactImport(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MKL001"),
			master.NameColumn("Nama Layanan", "Helpdesk TI"),
			{Header: "Jenis", Key: "category", Choices: master.Labels(Categories, CategoryLabels), Convert: master.ByLabel(CategoryLabels), Hint: "Kosong berarti Umum.", Example: "Helpdesk / TI", Width: 16},
			{Header: "Gedung", Key: "buildingCode", Convert: master.Lookup(db, "building", "Gedung", "code", "name"), Hint: "Kode atau nama gedung (sheet Gedung). Kosong berarti semua gedung. Nama tidak boleh sama dalam satu gedung.", Example: "", Width: 20},
			{Header: "Darurat", Key: "isEmergency", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: disematkan paling atas dan masuk daftar darurat. Kosong berarti Ya untuk jenis Darurat, Tidak untuk lainnya.", Example: "Tidak", Width: 10},
			{Header: "Nomor Luar", Key: "externalNumber", Text: true, Hint: "Opsional: nomor di luar PBX, mis. 118 atau +62 761 123456. Ekstensinya diatur di Nomor Ekstensi.", Example: "", Width: 16},
			{Header: "Kata Pencarian", Key: "aliases", Hint: "Opsional: kata lain untuk menemukannya, pisahkan dengan koma, mis. IT, komputer, printer.", Example: "IT, komputer, printer", Width: 28},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			b, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.building WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Gedung", Header: []string{"Kode", "Nama"}, Rows: b}}, nil
		},
	}
}

/* Pengecualian Direktori (menu pm.directoryException): an employee hidden from the directory, or reached through
   another extension (a director through the secretary), always with the reason. One per employee. */

var Modes = []string{"hidden", "via"}

var ModeLabels = map[string]string{"hidden": "Disembunyikan", "via": "Lewat ekstensi lain"}

type Exception struct {
	record.Base
	EmployeeCode     string  `json:"employeeCode"`
	EmployeeName     string  `json:"employeeName"` // read only
	Mode             string  `json:"mode"`
	ViaExtensionCode *string `json:"viaExtensionCode"`
	ViaNumber        *string `json:"viaNumber"` // read only
	ViaName          *string `json:"viaName"`   // read only
	Reason           string  `json:"reason"`
	employeeID       string
	viaID            *string
}

type ExceptionInput struct {
	record.Input
	AutoName         bool
	EmployeeCode     string
	EmployeeID       string
	Mode             string
	ViaExtensionCode *string
	ViaID            *string
	Reason           string
}

func ParseException(v record.Values) (ExceptionInput, record.Problems) {
	var p record.Problems
	v, auto := autoName(v)
	in := ExceptionInput{Input: record.ParseInput(v, &p), AutoName: auto}
	in.EmployeeCode = record.RequiredText(v, "employeeCode", "Karyawan", record.MaxCode, &p)
	in.Mode = record.Choice(v, "mode", "Perlakuan", Modes, &p)
	in.ViaExtensionCode = record.OptionalText(v, "viaExtensionCode", "Ekstensi tujuan", record.MaxCode, &p)
	in.Reason = record.RequiredText(v, "reason", "Alasan", 500, &p)
	switch {
	case in.Mode == "via" && in.ViaExtensionCode == nil && !p.Has("viaExtensionCode"):
		p.Add("viaExtensionCode", "Pilih ekstensi yang dihubungi sebagai gantinya, mis. ekstensi sekretaris.")
	case in.Mode == "hidden":
		in.ViaExtensionCode = nil
	}
	return in, p
}

func exceptionValues(x Exception) record.Values {
	v := record.ValuesOf(x.Base)
	v["employeeCode"], v["mode"], v["viaExtensionCode"], v["reason"] = x.EmployeeCode, x.Mode, record.Opt(x.ViaExtensionCode), x.Reason
	return v
}

func NewExceptions(db *database.DB) *master.Service[Exception, ExceptionInput] {
	return &master.Service[Exception, ExceptionInput]{
		Spec: master.Spec[Exception, ExceptionInput]{
			Menu: "pm.directoryException", Table: "directory_exception", Noun: "Pengecualian direktori", Import: exceptionImport(db),
			BeforeDelete: func(ctx context.Context, stored Exception) error {
				return guardInForce(ctx, db, DocException, "pm.directoryException", stored.State)
			},
			Base: func(x *Exception) *record.Base { return &x.Base }, Values: exceptionValues, Parse: ParseException,
			SetCode: func(in *ExceptionInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *ExceptionInput, stored *Exception, p record.Problems) (record.Problems, error) {
				self := ""
				var keptEmployee, keptVia *string
				if stored != nil {
					self, keptEmployee, keptVia = stored.ID, &stored.employeeID, stored.viaID
					if err := guardInForce(ctx, db, DocException, "pm.directoryException", stored.State); err != nil {
						return p, err
					}
				}
				var code *string
				if in.EmployeeCode != "" {
					code = &in.EmployeeCode
				}
				e, err := refs.Pick(ctx, db, "employee", "employeeCode", "Karyawan", code, keptEmployee, &p)
				if err != nil {
					return p, err
				}
				empID := ""
				if e != nil {
					empID = e.ID
				}
				x, err := refs.Pick(ctx, db, "phone_extension", "viaExtensionCode", "Ekstensi tujuan", in.ViaExtensionCode, keptVia, &p)
				if err != nil {
					return p, err
				}
				if x != nil {
					in.ViaID = &x.ID
					var status string
					var held bool
					if err := db.Q(ctx).QueryRow(ctx, `SELECT line_status, EXISTS (SELECT 1 FROM pm.phone_extension_holder h WHERE h.phone_extension_id = $1 AND h.employee_id::text = $2)
						FROM pm.phone_extension WHERE id = $1`, x.ID, empID).Scan(&status, &held); err != nil {
						return p, err
					}
					switch {
					case status != "active":
						p.Add("viaExtensionCode", fmt.Sprintf("Ekstensi %s tidak aktif; pilih ekstensi yang aktif.", x.Name))
					case held:
						p.Add("viaExtensionCode", "Ekstensi tujuan adalah ekstensi orang itu sendiri; pilih ekstensi lain, mis. sekretaris.")
					}
				}
				if e == nil {
					return p, nil
				}
				in.EmployeeID = e.ID
				if in.AutoName {
					in.Name = clip(e.Name)
				}
				var other string
				err = db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.directory_exception WHERE employee_id = $1 AND NOT is_deleted AND id::text <> $2`, e.ID, self).Scan(&other)
				switch {
				case err == nil:
					p.Add("employeeCode", fmt.Sprintf("%s sudah punya pengecualian (%s); ubah yang itu.", e.Name, other))
				case !errors.Is(err, pgx.ErrNoRows):
					return p, err
				}
				return p, nil
			},
		},
		Repo: exceptionRepo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type exceptionRepo struct{ db *database.DB }

var exceptionSel = `SELECT ` + record.ColumnsAs("x") + `, e.code, e.name, x.mode, v.code, v.number, v.name, x.reason, x.employee_id::text, x.via_extension_id::text
	FROM pm.directory_exception x JOIN pm.employee e ON e.id = x.employee_id LEFT JOIN pm.phone_extension v ON v.id = x.via_extension_id`

func scanException(row pgx.Row) (Exception, error) {
	var x Exception
	err := x.Scan(row, &x.EmployeeCode, &x.EmployeeName, &x.Mode, &x.ViaExtensionCode, &x.ViaNumber, &x.ViaName, &x.Reason, &x.employeeID, &x.viaID)
	return x, err
}

func (r exceptionRepo) List(ctx context.Context) ([]Exception, error) {
	return master.Rows(ctx, r.db, scanException, exceptionSel+` WHERE NOT x.is_deleted ORDER BY lower(e.name)`)
}

func (r exceptionRepo) Get(ctx context.Context, code string, forUpdate bool) (Exception, error) {
	q := exceptionSel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scanException, q, code)
}

func (r exceptionRepo) Insert(ctx context.Context, in ExceptionInput, actor string) (Exception, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.directory_exception (code, name, description, is_active, valid_from, valid_to, created_by,
		employee_id, mode, via_extension_id, reason) VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.EmployeeID, in.Mode, in.ViaID, in.Reason).Scan(&id); err != nil {
		return Exception{}, err
	}
	if err := r.approval(ctx, id); err != nil {
		return Exception{}, err
	}
	return master.One(ctx, r.db, scanException, exceptionSel+` WHERE x.id = $1`, id)
}

func (r exceptionRepo) Update(ctx context.Context, id string, in ExceptionInput, actor string) (Exception, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.directory_exception SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		employee_id = $7, mode = $8, via_extension_id = $9, reason = $10, updated_at = now(), updated_by = $11, version = version + 1
		WHERE id = $1 AND NOT is_deleted`, id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.EmployeeID, in.Mode, in.ViaID, in.Reason, actor); err != nil {
		return Exception{}, err
	}
	if err := r.approval(ctx, id); err != nil {
		return Exception{}, err
	}
	return master.One(ctx, r.db, scanException, exceptionSel+` WHERE x.id = $1`, id)
}

// approval sets the state of a saved exception (Pengaturan Persetujuan phone.directoryException).
func (r exceptionRepo) approval(ctx context.Context, id string) error {
	state, err := saveState(ctx, r.db, DocException, "pm.directoryException")
	if err != nil {
		return err
	}
	return setState(ctx, r.db, "directory_exception", id, state)
}

func (r exceptionRepo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "directory_exception", id, actor)
}

func exceptionImport(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MPD001"),
			{Header: "Karyawan", Key: "employeeCode", Required: true, Convert: master.Lookup(db, "employee", "Karyawan", "code", "nik", "name"), Hint: "Kode, NIK, atau nama Karyawan (sheet Karyawan). Satu pengecualian per orang.", Example: "MKY0001", Width: 22},
			{Header: "Perlakuan", Key: "mode", Required: true, Choices: master.Labels(Modes, ModeLabels), Convert: master.ByLabel(ModeLabels), Hint: "Disembunyikan: tidak muncul di direktori. Lewat ekstensi lain: muncul, tetapi penelepon diarahkan ke ekstensi tujuan.", Example: "Lewat ekstensi lain", Width: 20},
			{Header: "Ekstensi Tujuan", Key: "viaExtensionCode", Convert: master.Lookup(db, "phone_extension", "Ekstensi", "code"), Hint: "Kode Nomor Ekstensi (MNE…) yang dihubungi sebagai gantinya. Wajib untuk Lewat ekstensi lain.", Example: "MNE0001", Width: 16},
			{Header: "Alasan", Key: "reason", Required: true, Hint: "Wajib, maks. 500 karakter. Dicatat bersama pengecualiannya.", Example: "Direksi dihubungi lewat sekretaris", Width: 30},
			{Header: "Label", Key: "name", Hint: "Opsional. Kosong berarti nama karyawan.", Example: "", Width: 18},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			e, err := master.ListRows(ctx, db, `SELECT code, nik, name FROM pm.employee WHERE is_active AND NOT is_deleted ORDER BY name`, 3)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Karyawan", Header: []string{"Kode", "NIK", "Nama"}, Rows: e}}, nil
		},
	}
}

/* Alias Unit (menu pm.unitAlias): other words people search a unit by (HRD, AP, TI), without renaming the unit in
   Unit Organisasi. One per unit. */

type UnitAlias struct {
	record.Base
	UnitCode string `json:"unitCode"`
	UnitName string `json:"unitName"` // read only
	Aliases  string `json:"aliases"`
	unitID   string
}

type UnitAliasInput struct {
	record.Input
	AutoName bool
	UnitCode string
	UnitID   string
	Aliases  string
}

func ParseUnitAlias(v record.Values) (UnitAliasInput, record.Problems) {
	var p record.Problems
	v, auto := autoName(v)
	in := UnitAliasInput{Input: record.ParseInput(v, &p), AutoName: auto}
	in.UnitCode = record.RequiredText(v, "unitCode", "Unit", record.MaxCode, &p)
	if a := parseAliases(v, "aliases", "Alias", true, &p); a != nil {
		in.Aliases = *a
	}
	return in, p
}

func unitAliasValues(x UnitAlias) record.Values {
	v := record.ValuesOf(x.Base)
	v["unitCode"], v["aliases"] = x.UnitCode, x.Aliases
	return v
}

func NewUnitAliases(db *database.DB) *master.Service[UnitAlias, UnitAliasInput] {
	return &master.Service[UnitAlias, UnitAliasInput]{
		Spec: master.Spec[UnitAlias, UnitAliasInput]{
			Menu: "pm.unitAlias", Table: "unit_alias", Noun: "Alias unit", Import: unitAliasImport(db),
			Base: func(x *UnitAlias) *record.Base { return &x.Base }, Values: unitAliasValues, Parse: ParseUnitAlias,
			SetCode: func(in *UnitAliasInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *UnitAliasInput, stored *UnitAlias, p record.Problems) (record.Problems, error) {
				self := ""
				var kept *string
				if stored != nil {
					self, kept = stored.ID, &stored.unitID
				}
				var code *string
				if in.UnitCode != "" {
					code = &in.UnitCode
				}
				u, err := refs.Pick(ctx, db, "org_unit", "unitCode", "Unit", code, kept, &p)
				if err != nil || u == nil {
					return p, err
				}
				in.UnitID = u.ID
				if in.AutoName {
					in.Name = clip(u.Name)
				}
				var other string
				err = db.Q(ctx).QueryRow(ctx, `SELECT code FROM pm.unit_alias WHERE org_unit_id = $1 AND NOT is_deleted AND id::text <> $2`, u.ID, self).Scan(&other)
				switch {
				case err == nil:
					p.Add("unitCode", fmt.Sprintf("Unit %s sudah punya alias (%s); tambahkan katanya di sana.", u.Name, other))
				case !errors.Is(err, pgx.ErrNoRows):
					return p, err
				}
				return p, nil
			},
		},
		Repo: unitAliasRepo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type unitAliasRepo struct{ db *database.DB }

var unitAliasSel = `SELECT ` + record.ColumnsAs("x") + `, u.code, u.name, x.aliases, x.org_unit_id::text
	FROM pm.unit_alias x JOIN pm.org_unit u ON u.id = x.org_unit_id`

func scanUnitAlias(row pgx.Row) (UnitAlias, error) {
	var x UnitAlias
	err := x.Scan(row, &x.UnitCode, &x.UnitName, &x.Aliases, &x.unitID)
	return x, err
}

func (r unitAliasRepo) List(ctx context.Context) ([]UnitAlias, error) {
	return master.Rows(ctx, r.db, scanUnitAlias, unitAliasSel+` WHERE NOT x.is_deleted ORDER BY lower(u.name)`)
}

func (r unitAliasRepo) Get(ctx context.Context, code string, forUpdate bool) (UnitAlias, error) {
	q := unitAliasSel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scanUnitAlias, q, code)
}

func (r unitAliasRepo) Insert(ctx context.Context, in UnitAliasInput, actor string) (UnitAlias, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.unit_alias (code, name, description, is_active, valid_from, valid_to, created_by, org_unit_id, aliases)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.UnitID, in.Aliases).Scan(&id); err != nil {
		return UnitAlias{}, err
	}
	return master.One(ctx, r.db, scanUnitAlias, unitAliasSel+` WHERE x.id = $1`, id)
}

func (r unitAliasRepo) Update(ctx context.Context, id string, in UnitAliasInput, actor string) (UnitAlias, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.unit_alias SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		org_unit_id = $7, aliases = $8, updated_at = now(), updated_by = $9, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.UnitID, in.Aliases, actor); err != nil {
		return UnitAlias{}, err
	}
	return master.One(ctx, r.db, scanUnitAlias, unitAliasSel+` WHERE x.id = $1`, id)
}

func (r unitAliasRepo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "unit_alias", id, actor)
}

func unitAliasImport(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MAU001"),
			{Header: "Unit", Key: "unitCode", Required: true, Convert: master.Lookup(db, "org_unit", "Unit", "code", "name"), Hint: "Kode atau nama Unit Organisasi (sheet Unit). Satu baris per unit.", Example: "Seksi Hutang Usaha", Width: 24},
			{Header: "Alias", Key: "aliases", Required: true, Hint: "Kata lain untuk mencari unit ini, pisahkan dengan koma, mis. AP, hutang, pembayaran vendor.", Example: "AP, hutang, pembayaran vendor", Width: 32},
			{Header: "Label", Key: "name", Hint: "Opsional. Kosong berarti nama unit.", Example: "", Width: 18},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			u, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.org_unit WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Unit", Header: []string{"Kode", "Nama"}, Rows: u}}, nil
		},
	}
}
