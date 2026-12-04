// Package employee is the master "Karyawan" (Employee Management, menu pm.employee): the people who hold
// positions and receive delegations. The name is the full name; the NIK (JSON nik, shown as "No. Induk Karyawan") is
// the company's employee number (one live employee per number), never the national identity number (NIK KTP), which
// Employee Management keeps. Full personal data, history and changes stay with Employee Management.
//
// Every module refers to people here. A company chooses where they are kept (System Parameter EMPLOYEE_SOURCE):
//   - PM (default): this master is edited like any other; the lifecycle state follows Status aktif (active / left).
//   - EM: only the Employee Management service changes Karyawan (its token, access.ServiceEM). It also sets the
//     lifecycle state (candidate, active, leaving, left) and the end date; Status aktif follows the state.
package employee

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Lifecycle states, in order.
var States = []string{"candidate", "active", "leaving", "left"}

// StateLabels name the states as pages show them.
var StateLabels = map[string]string{"candidate": "Calon", "active": "Aktif", "leaving": "Dalam proses keluar", "left": "Keluar"}

// Sources of the company's employees (System Parameter EMPLOYEE_SOURCE).
const (
	SourcePM    = "PM"
	SourceEM    = "EM"
	ParamSource = "EMPLOYEE_SOURCE"
)

type Employee struct {
	record.Base
	Nik                  string  `json:"nik"`
	PreferredName        *string `json:"preferredName"`
	WorkLocationCode     *string `json:"workLocationCode"`
	WorkLocationName     *string `json:"workLocationName"` // read only
	LifecycleState       string  `json:"lifecycleState"`
	EndDate              *string `json:"endDate"`
	Email                *string `json:"email"` // Authentication sends the person's mail here
	JoinDate             *string `json:"joinDate"`
	EmploymentStatusCode string  `json:"employmentStatusCode"`
	EducationLevelCode   *string `json:"educationLevelCode"`
	WorkShiftCode        *string `json:"workShiftCode"`
	BankCode             *string `json:"bankCode"`
	statusID             string
	educationID          *string
	shiftID              *string
	bankID               *string
	locationID           *string
}

type Input struct {
	record.Input
	Nik                                string
	PreferredName                      *string
	WorkLocationCode                   *string
	WorkLocationID                     *string
	LifecycleState                     *string // honoured from the Employee Management service only
	EndDate                            *string // idem
	Email                              *string
	JoinDate                           *string
	StatusCode                         string
	EducationCode, ShiftCode, BankCode *string
	StatusID                           string
	EducationID, ShiftID, BankID       *string
}

const maxNik = 20

var nikPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Nik = record.RequiredText(v, "nik", "No. Induk Karyawan", maxNik, &p)
	if in.Nik != "" && !p.Has("nik") && !nikPattern.MatchString(in.Nik) {
		p.Add("nik", "No. Induk Karyawan berisi huruf, angka, titik, garis miring, - atau _ tanpa spasi.")
	}
	if in.PreferredName = record.OptionalText(v, "preferredName", "Nama panggilan", 60, &p); in.PreferredName != nil {
		s := strings.TrimSpace(*in.PreferredName)
		in.PreferredName = &s
	}
	in.WorkLocationCode = record.OptionalText(v, "workLocationCode", "Lokasi kerja", record.MaxCode, &p)
	if _, ok := v["lifecycleState"]; ok {
		st := record.ChoiceOr(v, "lifecycleState", "Status siklus", States, "", &p)
		if st != "" {
			in.LifecycleState = &st
		}
	}
	in.EndDate = record.OptionalDate(v, "endDate", "Tanggal keluar", &p)
	in.Email = record.OptionalText(v, "email", "Email", 254, &p)
	if in.Email != nil && !p.Has("email") {
		e := strings.ToLower(strings.TrimSpace(*in.Email))
		if !emailPattern.MatchString(e) {
			p.Add("email", "Email bukan alamat yang sah, mis. nama@perusahaan.co.id.")
		}
		in.Email = &e
	}
	in.JoinDate = record.OptionalDate(v, "joinDate", "Tanggal masuk", &p)
	in.StatusCode = record.RequiredText(v, "employmentStatusCode", "Jenis hubungan kerja", record.MaxCode, &p)
	in.EducationCode = record.OptionalText(v, "educationLevelCode", "Pendidikan terakhir", record.MaxCode, &p)
	in.ShiftCode = record.OptionalText(v, "workShiftCode", "Shift kerja", record.MaxCode, &p)
	in.BankCode = record.OptionalText(v, "bankCode", "Bank gaji", record.MaxCode, &p)
	return in, p
}

func opt(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func values(x Employee) record.Values {
	v := record.ValuesOf(x.Base)
	v["nik"], v["joinDate"], v["employmentStatusCode"], v["email"] = x.Nik, opt(x.JoinDate), x.EmploymentStatusCode, opt(x.Email)
	v["preferredName"], v["workLocationCode"], v["lifecycleState"], v["endDate"] = opt(x.PreferredName), opt(x.WorkLocationCode), x.LifecycleState, opt(x.EndDate)
	v["educationLevelCode"], v["workShiftCode"], v["bankCode"] = opt(x.EducationLevelCode), opt(x.WorkShiftCode), opt(x.BankCode)
	return v
}

func New(db *database.DB) *master.Service[Employee, Input] {
	return &master.Service[Employee, Input]{
		Spec: master.Spec[Employee, Input]{
			Menu: "pm.employee", Table: "employee", Noun: "Karyawan",
			Base: func(x *Employee) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Locked:  func(ctx context.Context, u access.User) error { return locked(ctx, db, u) },
			Check: func(ctx context.Context, in *Input, stored *Employee, p record.Problems) (record.Problems, error) {
				var kStatus, kEdu, kShift, kBank, kLoc *string
				if stored != nil {
					kStatus, kEdu, kShift, kBank, kLoc = &stored.statusID, stored.educationID, stored.shiftID, stored.bankID, stored.locationID
				}
				lifecycle(ctx, in, stored, &p)
				pick := func(table, field, label string, code, kept *string, into **string) error {
					r, err := refs.Pick(ctx, db, table, field, label, code, kept, &p)
					if r != nil {
						*into = &r.ID
					}
					return err
				}
				var status *string
				if in.StatusCode != "" {
					if err := pick("employment_status", "employmentStatusCode", "Jenis hubungan kerja", &in.StatusCode, kStatus, &status); err != nil {
						return p, err
					}
				}
				if status != nil {
					in.StatusID = *status
				}
				if err := pick("work_location", "workLocationCode", "Lokasi kerja", in.WorkLocationCode, kLoc, &in.WorkLocationID); err != nil {
					return p, err
				}
				for _, x := range []struct {
					table, field, label string
					code, kept          *string
					into                **string
				}{
					{"education_level", "educationLevelCode", "Pendidikan", in.EducationCode, kEdu, &in.EducationID},
					{"work_shift", "workShiftCode", "Shift", in.ShiftCode, kShift, &in.ShiftID},
					{"bank", "bankCode", "Bank", in.BankCode, kBank, &in.BankID},
				} {
					if err := pick(x.table, x.field, x.label, x.code, x.kept, x.into); err != nil {
						return p, err
					}
				}
				if in.Email != nil && !p.Has("email") {
					self := ""
					if stored != nil {
						self = stored.ID
					}
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT name FROM pm.employee WHERE lower(email) = lower($1) AND NOT is_deleted AND id::text <> $2`, *in.Email, self).Scan(&other)
					switch {
					case err == nil:
						p.Add("email", fmt.Sprintf("Email %s sudah dipakai %s.", *in.Email, other))
					case !errors.Is(err, pgx.ErrNoRows):
						return p, err
					}
				}
				if in.Nik != "" && !p.Has("nik") {
					self := ""
					if stored != nil {
						self = stored.ID
					}
					var other string
					err := db.Q(ctx).QueryRow(ctx, `SELECT name FROM pm.employee WHERE lower(nik) = lower($1) AND NOT is_deleted AND id::text <> $2`, in.Nik, self).Scan(&other)
					switch {
					case err == nil:
						p.Add("nik", fmt.Sprintf("No. Induk Karyawan %s sudah dipakai %s.", in.Nik, other))
					case !errors.Is(err, pgx.ErrNoRows):
						return p, err
					}
				}
				return p, nil
			},
		},
		Repo: repo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

type repo struct{ db *database.DB }

var selectEmployee = `SELECT ` + record.ColumnsAs("e") + `, e.nik, e.email, to_char(e.join_date, 'YYYY-MM-DD'), s.code, d.code, w.code, b.code,
	e.employment_status_id, e.education_level_id, e.work_shift_id, e.bank_id,
	e.preferred_name, l.code, l.name, e.lifecycle_state, to_char(e.end_date, 'YYYY-MM-DD'), e.work_location_id
	FROM pm.employee e JOIN pm.employment_status s ON s.id = e.employment_status_id
	LEFT JOIN pm.education_level d ON d.id = e.education_level_id LEFT JOIN pm.work_shift w ON w.id = e.work_shift_id
	LEFT JOIN pm.bank b ON b.id = e.bank_id LEFT JOIN pm.work_location l ON l.id = e.work_location_id`

func scan(row pgx.Row) (Employee, error) {
	var x Employee
	return x, x.Scan(row, &x.Nik, &x.Email, &x.JoinDate, &x.EmploymentStatusCode, &x.EducationLevelCode, &x.WorkShiftCode, &x.BankCode,
		&x.statusID, &x.educationID, &x.shiftID, &x.bankID, &x.PreferredName, &x.WorkLocationCode, &x.WorkLocationName, &x.LifecycleState,
		&x.EndDate, &x.locationID)
}

func (r repo) List(ctx context.Context) ([]Employee, error) {
	return master.Rows(ctx, r.db, scan, selectEmployee+` WHERE NOT e.is_deleted ORDER BY lower(e.name), e.code`)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (Employee, error) {
	q := selectEmployee + ` WHERE lower(e.code) = lower($1) AND NOT e.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF e`
	}
	return master.One(ctx, r.db, scan, q, code)
}

func (r repo) byID(ctx context.Context, id string) (Employee, error) {
	return master.One(ctx, r.db, scan, selectEmployee+` WHERE e.id = $1`, id)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (Employee, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.employee (code, name, description, is_active, valid_from, valid_to, created_by,
		nik, join_date, employment_status_id, education_level_id, work_shift_id, bank_id, email,
		preferred_name, work_location_id, lifecycle_state, end_date)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9::date, $10, $11, $12, $13, $14, $15, $16, $17, $18::date) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Nik, in.JoinDate, in.StatusID, in.EducationID, in.ShiftID, in.BankID, in.Email,
		in.PreferredName, in.WorkLocationID, *in.LifecycleState, in.EndDate).Scan(&id); err != nil {
		return Employee{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (Employee, error) {
	if err := master.Exec(ctx, r.db, `UPDATE pm.employee SET name = $2, description = $3, is_active = $4, valid_from = $5::date,
		valid_to = $6::date, nik = $7, join_date = $8::date, employment_status_id = $9, education_level_id = $10, work_shift_id = $11,
		bank_id = $12, email = $14, preferred_name = $15, work_location_id = $16, lifecycle_state = $17, end_date = $18::date,
		updated_at = now(), updated_by = $13, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Nik, in.JoinDate, in.StatusID, in.EducationID, in.ShiftID, in.BankID, actor, in.Email,
		in.PreferredName, in.WorkLocationID, *in.LifecycleState, in.EndDate); err != nil {
		return Employee{}, err
	}
	return r.byID(ctx, id)
}

func (r repo) SoftDelete(ctx context.Context, id, actor string) error {
	return master.SoftDelete(ctx, r.db, "employee", id, actor)
}

// source is where the company keeps its employees (System Parameter EMPLOYEE_SOURCE; PM when absent or unknown).
func source(ctx context.Context, db *database.DB) (string, error) {
	var v string
	err := db.Q(ctx).QueryRow(ctx, `SELECT param_value FROM pm.system_parameter WHERE upper(param_key) = $1 AND is_active AND NOT is_deleted
		ORDER BY created_at DESC LIMIT 1`, ParamSource).Scan(&v)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return SourcePM, nil
	case err != nil:
		return "", err
	}
	if strings.EqualFold(strings.TrimSpace(v), SourceEM) {
		return SourceEM, nil
	}
	return SourcePM, nil
}

// errManagedByEM refuses a change of Karyawan made outside Employee Management while it keeps the employees.
var errManagedByEM = &apperr.Error{Status: http.StatusForbidden, Code: "EMPLOYEE_MANAGED_BY_EM",
	Message: "Data karyawan perusahaan ini dikelola di Employee Management. Ubah dari modul Employee Management."}

// locked refuses changes by anyone but the Employee Management service while it keeps the company's employees.
func locked(ctx context.Context, db *database.DB, u access.User) error {
	if access.IsService(u, access.ServiceEM) {
		return nil
	}
	src, err := source(ctx, db)
	if err != nil {
		return err
	}
	if src == SourceEM {
		return errManagedByEM
	}
	return nil
}

// lifecycle settles the state, the end date and Status aktif. The Employee Management service sets the state (and
// Status aktif follows it); anyone else keeps Status aktif and the state follows it (active / left), the end date
// staying as it was.
func lifecycle(ctx context.Context, in *Input, stored *Employee, p *record.Problems) {
	u, _ := access.UserFrom(ctx)
	if access.IsService(u, access.ServiceEM) {
		if in.LifecycleState == nil {
			if stored == nil {
				p.Add("lifecycleState", "Pilih status siklus karyawan.")
				return
			}
			in.LifecycleState = &stored.LifecycleState
		}
		in.Active = *in.LifecycleState == "active" || *in.LifecycleState == "leaving"
	} else {
		st := "left"
		if in.Active {
			st = "active"
		}
		if stored != nil && stored.LifecycleState == "leaving" && in.Active {
			st = "leaving"
		}
		in.LifecycleState = &st
		in.EndDate = nil
		if stored != nil {
			in.EndDate = stored.EndDate
		}
	}
	if in.EndDate != nil && in.JoinDate != nil && *in.EndDate < *in.JoinDate && !p.Has("endDate") {
		p.Add("endDate", "Tanggal keluar tidak boleh sebelum tanggal masuk.")
	}
}
