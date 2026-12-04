// Package employeedoctype is the master "Jenis Dokumen Karyawan" (Employee Management, menu pm.employeeDocumentType):
// the documents an employee's file holds — KTP, Kartu Keluarga, perjanjian kerja, SK, ijazah, sertifikat, SIM, NPWP,
// BPJS, buku rekening, surat keterangan kerja, … Employee Management keeps the documents themselves (files in the File
// service); this master says per kind which category it is, whether it is sensitive (K4: identity, tax, insurance,
// bank), who must hold one (every employee, or those of the listed Jenis Hubungan Kerja or Jabatan), whether its number
// and expiry are recorded, whether an employee may hold several at once, whether employees upload it themselves, and
// the Jadwal Retensi its files follow in e-Arsip. A new company starts with the common ones.
package employeedoctype

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Categories of a document, in form order.
var Categories = []string{"identity", "employment", "decree", "education", "license", "finance", "exit", "other"}

// CategoryLabels name them as the form and the Excel template show them.
var CategoryLabels = map[string]string{"identity": "Identitas", "employment": "Perjanjian kerja", "decree": "Surat keputusan (SK)",
	"education": "Pendidikan", "license": "Sertifikat & lisensi", "finance": "Pajak, BPJS & rekening", "exit": "Keluar", "other": "Lainnya"}

// MaxScope is the most codes one list (Jenis Hubungan Kerja, Jabatan) holds.
const MaxScope = 50

type DocType struct {
	record.Base
	Category            string   `json:"category"`
	Sensitive           bool     `json:"sensitive"`
	Required            bool     `json:"required"`
	EmploymentTypeCodes []string `json:"employmentTypeCodes"`
	JabatanCodes        []string `json:"jabatanCodes"`
	NumberRequired      bool     `json:"numberRequired"`
	HasExpiry           bool     `json:"hasExpiry"`
	Multiple            bool     `json:"multiple"`
	SelfUpload          bool     `json:"selfUpload"`
	RetentionCode       *string  `json:"retentionCode"`
	RetentionName       *string  `json:"retentionName"`
	retentionID         *string
}

type Input struct {
	record.Input
	Category            string
	Sensitive           bool
	Required            bool
	EmploymentTypeCodes []string
	JabatanCodes        []string
	NumberRequired      bool
	HasExpiry           bool
	Multiple            bool
	SelfUpload          bool
	RetentionCode       *string
	retentionID         *string
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Category = record.Choice(v, "category", "Kategori", Categories, &p)
	in.Sensitive = record.Bool(v, "sensitive", "Data sensitif", false, &p)
	in.Required = record.Bool(v, "required", "Wajib", false, &p)
	in.EmploymentTypeCodes = record.Codes(v, "employmentTypeCodes", "Jenis hubungan kerja", &p)
	in.JabatanCodes = record.Codes(v, "jabatanCodes", "Jabatan", &p)
	for _, l := range []struct {
		key   string
		codes []string
	}{{"employmentTypeCodes", in.EmploymentTypeCodes}, {"jabatanCodes", in.JabatanCodes}} {
		switch {
		case p.Has(l.key):
		case len(l.codes) > MaxScope:
			p.Add(l.key, fmt.Sprintf("Paling banyak %d kode.", MaxScope))
		case len(l.codes) > 0 && !in.Required:
			p.Add(l.key, "Hanya untuk dokumen wajib; centang Wajib atau kosongkan daftar ini.")
		}
	}
	if in.EmploymentTypeCodes == nil {
		in.EmploymentTypeCodes = []string{}
	}
	if in.JabatanCodes == nil {
		in.JabatanCodes = []string{}
	}
	in.NumberRequired = record.Bool(v, "numberRequired", "Wajib nomor", false, &p)
	in.HasExpiry = record.Bool(v, "hasExpiry", "Punya masa berlaku", false, &p)
	in.Multiple = record.Bool(v, "multiple", "Boleh lebih dari satu", false, &p)
	in.SelfUpload = record.Bool(v, "selfUpload", "Diunggah karyawan", false, &p)
	in.RetentionCode = record.OptionalText(v, "retentionCode", "Jadwal retensi", record.MaxCode, &p)
	return in, p
}

func list(codes []string) []any {
	out := make([]any, len(codes))
	for i, c := range codes {
		out[i] = c
	}
	return out
}

func values(x DocType) record.Values {
	v := record.ValuesOf(x.Base)
	v["category"], v["sensitive"], v["required"], v["numberRequired"] = x.Category, x.Sensitive, x.Required, x.NumberRequired
	v["employmentTypeCodes"], v["jabatanCodes"] = list(x.EmploymentTypeCodes), list(x.JabatanCodes)
	v["hasExpiry"], v["multiple"], v["selfUpload"], v["retentionCode"] = x.HasExpiry, x.Multiple, x.SelfUpload, record.Opt(x.RetentionCode)
	return v
}

var cols = []string{"category", "sensitive", "required", "employment_type_codes", "jabatan_codes", "number_required", "has_expiry",
	"multiple", "self_upload", "retention_schedule_id::text"}

func scan(row pgx.Row) (DocType, error) {
	var x DocType
	err := x.Scan(row, &x.Category, &x.Sensitive, &x.Required, &x.EmploymentTypeCodes, &x.JabatanCodes, &x.NumberRequired, &x.HasExpiry,
		&x.Multiple, &x.SelfUpload, &x.retentionID)
	if x.EmploymentTypeCodes == nil {
		x.EmploymentTypeCodes = []string{}
	}
	if x.JabatanCodes == nil {
		x.JabatanCodes = []string{}
	}
	return x, err
}

// checkCodes keeps the codes of a list that name live rows of table (in their stored spelling); an unknown one is a
// problem. An inactive one stays when the record already holds it.
func checkCodes(ctx context.Context, db *database.DB, table, field, label string, codes, kept []string, p *record.Problems) ([]string, error) {
	out := []string{}
	for _, c := range codes {
		r, err := refs.Lookup(ctx, db, table, c)
		switch {
		case errors.Is(err, refs.ErrNotFound):
			p.Add(field, fmt.Sprintf("%s \"%s\" tidak ditemukan.", label, c))
			return codes, nil
		case err != nil:
			return nil, err
		case !r.Active && !containsFold(kept, r.Code):
			p.Add(field, fmt.Sprintf("%s %s nonaktif.", label, r.Name))
			return codes, nil
		}
		out = append(out, r.Code)
	}
	return out, nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func New(db *database.DB) *master.Service[DocType, Input] {
	return &master.Service[DocType, Input]{
		Spec: master.Spec[DocType, Input]{
			Menu: "pm.employeeDocumentType", Table: "employee_document_type", Noun: "Jenis dokumen karyawan", Import: importSpec(db),
			Base: func(x *DocType) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *DocType, p record.Problems) (record.Problems, error) {
				var keptTypes, keptJabatan []string
				var keptRetention *string
				self := ""
				if stored != nil {
					keptTypes, keptJabatan, keptRetention, self = stored.EmploymentTypeCodes, stored.JabatanCodes, stored.retentionID, stored.ID
				}
				var err error
				if !p.Has("employmentTypeCodes") {
					if in.EmploymentTypeCodes, err = checkCodes(ctx, db, "employment_status", "employmentTypeCodes", "Jenis hubungan kerja", in.EmploymentTypeCodes, keptTypes, &p); err != nil {
						return p, err
					}
				}
				if !p.Has("jabatanCodes") {
					if in.JabatanCodes, err = checkCodes(ctx, db, "jabatan", "jabatanCodes", "Jabatan", in.JabatanCodes, keptJabatan, &p); err != nil {
						return p, err
					}
				}
				r, err := refs.Pick(ctx, db, "retention_schedule", "retentionCode", "Jadwal retensi", in.RetentionCode, keptRetention, &p)
				if err != nil {
					return p, err
				}
				if r != nil {
					in.retentionID = &r.ID
				}
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				other, err := refs.Duplicate(ctx, db, "employee_document_type", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Jenis dokumen %s sudah memakai nama ini.", other))
				}
				return p, err
			},
		},
		Repo: repo{master.TableRepo[DocType, Input]{DB: db, Table: "employee_document_type", Cols: cols, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args: func(in Input) []any {
				return []any{in.Category, in.Sensitive, in.Required, in.EmploymentTypeCodes, in.JabatanCodes, in.NumberRequired, in.HasExpiry,
					in.Multiple, in.SelfUpload, in.retentionID}
			},
			Order: "array_position(ARRAY['identity','employment','decree','education','license','finance','exit','other']::varchar[], category), lower(name)",
		}},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

// repo is the table's, with the Jadwal Retensi's code and name filled in.
type repo struct {
	master.TableRepo[DocType, Input]
}

func (r repo) fill(ctx context.Context, xs []DocType) error {
	for i := range xs {
		if xs[i].retentionID == nil {
			continue
		}
		var code, name string
		if err := r.DB.Q(ctx).QueryRow(ctx, `SELECT code, name FROM pm.retention_schedule WHERE id = $1`, *xs[i].retentionID).Scan(&code, &name); err != nil {
			return err
		}
		xs[i].RetentionCode, xs[i].RetentionName = &code, &name
	}
	return nil
}

func (r repo) one(ctx context.Context, x DocType, err error) (DocType, error) {
	if err != nil {
		return x, err
	}
	xs := []DocType{x}
	err = r.fill(ctx, xs)
	return xs[0], err
}

func (r repo) List(ctx context.Context) ([]DocType, error) {
	xs, err := r.TableRepo.List(ctx)
	if err != nil {
		return nil, err
	}
	return xs, r.fill(ctx, xs)
}

func (r repo) Get(ctx context.Context, code string, forUpdate bool) (DocType, error) {
	x, err := r.TableRepo.Get(ctx, code, forUpdate)
	return r.one(ctx, x, err)
}

func (r repo) Insert(ctx context.Context, in Input, actor string) (DocType, error) {
	x, err := r.TableRepo.Insert(ctx, in, actor)
	return r.one(ctx, x, err)
}

func (r repo) Update(ctx context.Context, id string, in Input, actor string) (DocType, error) {
	x, err := r.TableRepo.Update(ctx, id, in, actor)
	return r.one(ctx, x, err)
}
