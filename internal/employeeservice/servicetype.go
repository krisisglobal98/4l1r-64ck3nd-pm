// Package employeeservice holds the masters of Employee Self Service (concept 2026-12-04, decisions S4 and S19):
// "Jenis Layanan Karyawan" (menu pm.employeeServiceType), the catalog of what an employee can ask for — the HR
// services the ESS service handles itself (a certificate of employment, a copy of a decree, a question) and the
// entries that lead to the module that owns a process (Employee Management's personal data changes, later leave or
// claims) — and "Tim Layanan Karyawan" (menu pm.employeeServiceTeam), the HR teams that work the requests of the
// employees of their work locations, one team being the company's central team for every location without one.
package employeeservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Categories group the catalog for employees (Surat & Dokumen, Data Saya, Pertanyaan HR, Permohonan).
var Categories = []string{"letter", "document", "data", "question", "request", "other"}

var CategoryLabels = map[string]string{"letter": "Surat", "document": "Dokumen", "data": "Data saya", "question": "Pertanyaan HR",
	"request": "Permohonan", "other": "Lainnya"}

// Owners: hr is the ESS service's own HR service (Layanan HR); every other owner is the module whose page the entry
// opens (decision S1: ESS never copies another module's form).
var Owners = []string{"hr", "em", "attendance", "leave", "payroll", "asset", "reimbursement", "business-travel", "learning", "ticket-support", "correspondence"}

var OwnerLabels = map[string]string{"hr": "Layanan HR (ESS)", "em": "Employee Management", "attendance": "Absensi", "leave": "Cuti",
	"payroll": "Payroll", "asset": "Manajemen Aset", "reimbursement": "Reimbursement", "business-travel": "Perjalanan Dinas",
	"learning": "Pelatihan", "ticket-support": "Ticket Support", "correspondence": "Persuratan"}

// Approvals: none (HR verifies), supervisor (the employee's supervisor gives an opinion first; HR decides), manager
// (HR Manager approves before it is done), chain (tiered: the steps of ApprovalSteps, in order).
var Approvals = []string{"none", "supervisor", "manager", "chain"}

var ApprovalLabels = map[string]string{"none": "Verifikasi HR", "supervisor": "Pendapat atasan", "manager": "Persetujuan HR Manager", "chain": "Persetujuan berjenjang"}

// Steps of a tiered approval: the supervisors decide before HR works the request, HR Manager after HR is done.
var Steps = []string{"supervisor", "supervisor2", "hr_manager"}

var StepLabels = map[string]string{"supervisor": "Atasan langsung", "supervisor2": "Atasan dari atasan", "hr_manager": "HR Manager"}

// Results: what the employee gets.
var Results = []string{"letter", "document", "answer", "action"}

var ResultLabels = map[string]string{"letter": "Surat bernomor", "document": "Dokumen", "answer": "Jawaban tertulis", "action": "Tindakan / data diperbaiki"}

const (
	MaxScope = 50
	MaxSLA   = 60
)

var linkPath = regexp.MustCompile(`^/[a-z0-9][a-z0-9/_-]{0,198}$`)
var feedKind = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z][a-z0-9.-]*$`)

type ServiceType struct {
	record.Base
	Category            string   `json:"category"`
	Owner               string   `json:"owner"`
	LinkPath            *string  `json:"linkPath"`
	FeedKind            *string  `json:"feedKind"`
	EmploymentTypeCodes []string `json:"employmentTypeCodes"`
	WorkLocationCodes   []string `json:"workLocationCodes"`
	Approval            string   `json:"approval"`
	ApprovalSteps       []string `json:"approvalSteps"`
	SLADays             int      `json:"slaDays"`
	Sensitive           bool     `json:"sensitive"`
	ResultKind          string   `json:"resultKind"`
	Fields              []Field  `json:"fields"`
	FormSpec            string   `json:"formSpec"`
	NumberingDocType    *string  `json:"numberingDocType"`
	LetterTemplate      *string  `json:"letterTemplate"`
	RequiredDocTypes    []string `json:"requiredDocumentTypeCodes"`
	OnBehalf            bool     `json:"onBehalf"`
	EmailNotify         bool     `json:"emailNotify"`
}

type Input struct {
	record.Input
	Category            string
	Owner               string
	LinkPath            *string
	FeedKind            *string
	EmploymentTypeCodes []string
	WorkLocationCodes   []string
	Approval            string
	ApprovalSteps       []string
	SLADays             int
	Sensitive           bool
	ResultKind          string
	Fields              []Field
	NumberingDocType    *string
	LetterTemplate      *string
	RequiredDocTypes    []string
	OnBehalf            bool
	EmailNotify         bool
}

func Parse(v record.Values) (Input, record.Problems) {
	var p record.Problems
	in := Input{Input: record.ParseInput(v, &p)}
	in.Category = record.Choice(v, "category", "Kelompok", Categories, &p)
	in.Owner = record.ChoiceOr(v, "owner", "Pemilik layanan", Owners, "hr", &p)
	in.LinkPath = record.OptionalText(v, "linkPath", "Halaman tujuan", 200, &p)
	in.FeedKind = record.OptionalText(v, "feedKind", "Jenis status", 60, &p)
	in.EmploymentTypeCodes = nonNil(record.Codes(v, "employmentTypeCodes", "Jenis hubungan kerja", &p))
	in.WorkLocationCodes = nonNil(record.Codes(v, "workLocationCodes", "Lokasi kerja", &p))
	in.RequiredDocTypes = nonNil(record.Codes(v, "requiredDocumentTypeCodes", "Dokumen yang dilampirkan", &p))
	for _, l := range []struct {
		key  string
		list []string
	}{{"employmentTypeCodes", in.EmploymentTypeCodes}, {"workLocationCodes", in.WorkLocationCodes}, {"requiredDocumentTypeCodes", in.RequiredDocTypes}} {
		if len(l.list) > MaxScope && !p.Has(l.key) {
			p.Add(l.key, fmt.Sprintf("Paling banyak %d kode.", MaxScope))
		}
	}
	in.Approval = record.ChoiceOr(v, "approval", "Persetujuan", Approvals, "none", &p)
	in.ApprovalSteps = nonNil(record.Codes(v, "approvalSteps", "Tahap persetujuan", &p))
	if !p.Has("approvalSteps") && !p.Has("approval") {
		seen := map[string]bool{}
		for i, st := range in.ApprovalSteps {
			st = strings.ToLower(st)
			in.ApprovalSteps[i] = st
			switch {
			case !containsFold(Steps, st):
				p.Add("approvalSteps", "Tahap persetujuan: supervisor, supervisor2, atau hr_manager.")
			case seen[st]:
				p.Add("approvalSteps", "Setiap tahap hanya sekali.")
			case st == "supervisor2" && !seen["supervisor"]:
				p.Add("approvalSteps", "Atasan dari atasan menyusul atasan langsung.")
			case seen["hr_manager"]:
				p.Add("approvalSteps", "HR Manager adalah tahap terakhir.")
			}
			seen[st] = true
			if p.Has("approvalSteps") {
				break
			}
		}
		switch {
		case p.Has("approvalSteps"):
		case in.Approval == "chain" && len(in.ApprovalSteps) == 0:
			p.Add("approvalSteps", "Pilih tahap persetujuan berjenjang.")
		case in.Approval != "chain" && len(in.ApprovalSteps) > 0:
			p.Add("approvalSteps", "Hanya untuk Persetujuan berjenjang.")
		}
	}
	in.SLADays = 3
	if n := record.OptionalInt(v, "slaDays", "Target selesai (hari kerja)", 1, &p); n != nil {
		in.SLADays = *n
	}
	if in.SLADays > MaxSLA && !p.Has("slaDays") {
		p.Add("slaDays", fmt.Sprintf("Target selesai paling lama %d hari kerja.", MaxSLA))
	}
	in.Sensitive = record.Bool(v, "sensitive", "Layanan sensitif", false, &p)
	in.ResultKind = record.ChoiceOr(v, "resultKind", "Hasil", Results, "answer", &p)
	in.OnBehalf = record.Bool(v, "onBehalf", "Boleh diajukan atas nama", true, &p)
	in.EmailNotify = record.Bool(v, "emailNotify", "Kabar lewat email", true, &p)
	in.NumberingDocType = record.OptionalText(v, "numberingDocType", "Format nomor surat", 40, &p)
	in.LetterTemplate = record.OptionalText(v, "letterTemplate", "Templat surat", MaxTemplate, &p)
	in.Fields = []Field{}
	if spec := record.OptionalText(v, "formSpec", "Isian formulir", 4000, &p); spec != nil && !p.Has("formSpec") {
		fields, problem := ParseForm(*spec)
		if problem != "" {
			p.Add("formSpec", problem)
		} else {
			in.Fields = fields
		}
	}
	if in.NumberingDocType != nil {
		s := strings.ToUpper(*in.NumberingDocType)
		in.NumberingDocType = &s
	}
	hr := in.Owner == "hr"
	switch {
	case p.Has("owner") || p.Has("linkPath"):
	case !hr && in.LinkPath == nil:
		p.Add("linkPath", "Wajib untuk layanan milik modul lain: halaman modul itu yang dibuka, mis. /employee-self-service/profile.")
	case !hr && !linkPath.MatchString(*in.LinkPath):
		p.Add("linkPath", "Alamat halaman ALIR diawali /, huruf kecil, angka, - dan /.")
	case hr && in.LinkPath != nil:
		p.Add("linkPath", "Hanya untuk layanan milik modul lain; Layanan HR memakai formulir ESS.")
	}
	if in.FeedKind != nil && !p.Has("feedKind") && !feedKind.MatchString(*in.FeedKind) {
		p.Add("feedKind", "Berbentuk <modul>.<jenis>, mis. em.request.")
	}
	if !hr && len(in.Fields) > 0 && !p.Has("formSpec") {
		p.Add("formSpec", "Layanan milik modul lain memakai formulir modul itu; kosongkan isian.")
	}
	if !hr && in.Approval != "none" && !p.Has("approval") {
		p.Add("approval", "Persetujuan layanan milik modul lain diatur modul itu; pilih Verifikasi HR.")
	}
	letter := in.ResultKind == "letter"
	switch {
	case p.Has("numberingDocType") || p.Has("resultKind"):
	case letter && !hr:
		p.Add("resultKind", "Surat bernomor hanya untuk Layanan HR.")
	case letter && in.NumberingDocType == nil:
		p.Add("numberingDocType", "Wajib untuk hasil Surat bernomor: jenis dokumen di Format Penomoran Dokumen, mis. ESS.SKK.")
	case !letter && in.NumberingDocType != nil:
		p.Add("numberingDocType", "Hanya untuk hasil Surat bernomor.")
	}
	switch {
	case p.Has("letterTemplate") || p.Has("formSpec"):
	case in.LetterTemplate != nil && !letter:
		p.Add("letterTemplate", "Templat hanya untuk hasil Surat bernomor.")
	case in.LetterTemplate != nil:
		if problem := CheckTemplate(*in.LetterTemplate, in.Fields); problem != "" {
			p.Add("letterTemplate", problem)
		}
	}
	return in, p
}

func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

func list(codes []string) []any {
	out := make([]any, len(codes))
	for i, c := range codes {
		out[i] = c
	}
	return out
}

func values(x ServiceType) record.Values {
	v := record.ValuesOf(x.Base)
	v["category"], v["owner"], v["linkPath"], v["feedKind"] = x.Category, x.Owner, record.Opt(x.LinkPath), record.Opt(x.FeedKind)
	v["employmentTypeCodes"], v["workLocationCodes"], v["requiredDocumentTypeCodes"] = list(x.EmploymentTypeCodes), list(x.WorkLocationCodes), list(x.RequiredDocTypes)
	v["approval"], v["slaDays"], v["sensitive"], v["resultKind"] = x.Approval, float64(x.SLADays), x.Sensitive, x.ResultKind
	v["approvalSteps"] = list(x.ApprovalSteps)
	v["formSpec"], v["numberingDocType"], v["letterTemplate"] = x.FormSpec, record.Opt(x.NumberingDocType), record.Opt(x.LetterTemplate)
	v["onBehalf"], v["emailNotify"] = x.OnBehalf, x.EmailNotify
	return v
}

var cols = []string{"category", "owner", "link_path", "feed_kind", "employment_type_codes", "work_location_codes", "approval", "sla_days",
	"sensitive", "result_kind", "fields", "numbering_doc_type", "letter_template", "required_doc_type_codes", "on_behalf", "email_notify", "approval_steps"}

func scan(row pgx.Row) (ServiceType, error) {
	var x ServiceType
	var fields []byte
	err := x.Scan(row, &x.Category, &x.Owner, &x.LinkPath, &x.FeedKind, &x.EmploymentTypeCodes, &x.WorkLocationCodes, &x.Approval, &x.SLADays,
		&x.Sensitive, &x.ResultKind, &fields, &x.NumberingDocType, &x.LetterTemplate, &x.RequiredDocTypes, &x.OnBehalf, &x.EmailNotify, &x.ApprovalSteps)
	if err != nil {
		return x, err
	}
	x.Fields = []Field{}
	if len(fields) > 0 {
		if err := json.Unmarshal(fields, &x.Fields); err != nil {
			return x, err
		}
	}
	x.FormSpec = FormatForm(x.Fields)
	x.EmploymentTypeCodes, x.WorkLocationCodes, x.RequiredDocTypes = nonNil(x.EmploymentTypeCodes), nonNil(x.WorkLocationCodes), nonNil(x.RequiredDocTypes)
	x.ApprovalSteps = nonNil(x.ApprovalSteps)
	return x, nil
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

func New(db *database.DB) *master.Service[ServiceType, Input] {
	return &master.Service[ServiceType, Input]{
		Spec: master.Spec[ServiceType, Input]{
			Menu: "pm.employeeServiceType", Table: "employee_service_type", Noun: "Jenis layanan karyawan", Import: importSpec(db),
			Base: func(x *ServiceType) *record.Base { return &x.Base }, Values: values, Parse: Parse,
			SetCode: func(in *Input, c string) { in.Code = c },
			Check: func(ctx context.Context, in *Input, stored *ServiceType, p record.Problems) (record.Problems, error) {
				var keptTypes, keptLocations, keptDocs []string
				self := ""
				if stored != nil {
					keptTypes, keptLocations, keptDocs, self = stored.EmploymentTypeCodes, stored.WorkLocationCodes, stored.RequiredDocTypes, stored.ID
				}
				var err error
				for _, l := range []struct {
					table, field, label string
					codes               *[]string
					kept                []string
				}{
					{"employment_status", "employmentTypeCodes", "Jenis hubungan kerja", &in.EmploymentTypeCodes, keptTypes},
					{"work_location", "workLocationCodes", "Lokasi kerja", &in.WorkLocationCodes, keptLocations},
					{"employee_document_type", "requiredDocumentTypeCodes", "Jenis dokumen karyawan", &in.RequiredDocTypes, keptDocs},
				} {
					if p.Has(l.field) {
						continue
					}
					if *l.codes, err = checkCodes(ctx, db, l.table, l.field, l.label, *l.codes, l.kept, &p); err != nil {
						return p, err
					}
				}
				if in.NumberingDocType != nil && !p.Has("numberingDocType") {
					var ok bool
					if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.doc_numbering WHERE doc_type = $1 AND NOT is_deleted)`, *in.NumberingDocType).Scan(&ok); err != nil {
						return p, err
					}
					if !ok {
						p.Add("numberingDocType", fmt.Sprintf("Format nomor %s belum ada di Format Penomoran Dokumen.", *in.NumberingDocType))
					}
				}
				if in.Name == "" || p.Has("name") {
					return p, nil
				}
				other, err := refs.Duplicate(ctx, db, "employee_service_type", "name", in.Name, self, true)
				if other != "" {
					p.Add("name", fmt.Sprintf("Jenis layanan %s sudah memakai nama ini.", other))
				}
				return p, err
			},
		},
		Repo: master.TableRepo[ServiceType, Input]{DB: db, Table: "employee_service_type", Cols: cols, Scan: scan,
			Input: func(in *Input) *record.Input { return &in.Input },
			Args: func(in Input) []any {
				fields, _ := json.Marshal(in.Fields)
				return []any{in.Category, in.Owner, in.LinkPath, in.FeedKind, in.EmploymentTypeCodes, in.WorkLocationCodes, in.Approval, in.SLADays,
					in.Sensitive, in.ResultKind, fields, in.NumberingDocType, in.LetterTemplate, in.RequiredDocTypes, in.OnBehalf, in.EmailNotify, in.ApprovalSteps}
			},
			Order: "array_position(ARRAY['letter','document','data','question','request','other']::varchar[], category), lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}
