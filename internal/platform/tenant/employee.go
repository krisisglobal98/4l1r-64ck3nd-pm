package tenant

import (
	"context"
	"encoding/json"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// ChangeReasons are the Alasan Perubahan a company starts with (it renames, changes or adds its own). Voluntary is for
// exit reasons only.
var ChangeReasons = []struct {
	Event, Name      string
	Voluntary        *bool
	RequiresDocument bool
}{
	{"assignment", "Mutasi", nil, true},
	{"assignment", "Rotasi", nil, true},
	{"assignment", "Promosi", nil, true},
	{"assignment", "Demosi", nil, true},
	{"assignment", "Penugasan Sementara", nil, true},
	{"assignment", "Reorganisasi", nil, false},
	{"status", "Pengangkatan Karyawan Tetap", nil, true},
	{"status", "Perpanjangan Kontrak", nil, true},
	{"status", "Akhir Masa Percobaan", nil, false},
	{"exit", "Mengundurkan Diri", flag(true), true},
	{"exit", "Akhir Kontrak", flag(false), false},
	{"exit", "Pemutusan Hubungan Kerja", flag(false), true},
	{"exit", "Pensiun", flag(false), true},
	{"exit", "Meninggal Dunia", flag(false), true},
	{"correction", "Salah Input", nil, false},
}

func flag(b bool) *bool { return &b }

// EmployeeDocumentTypes are the Jenis Dokumen Karyawan a company starts with (concept §8). The perjanjian kerja has no expiry
// of its own: the contract's end is the employment's.
var EmployeeDocumentTypes = []struct {
	Name, Category                                            string
	Sensitive, Required, Number, Expiry, Multiple, SelfUpload bool
}{
	{"KTP", "identity", true, true, true, false, false, true},
	{"Kartu Keluarga", "identity", true, false, true, false, false, true},
	{"Perjanjian Kerja / SK Pengangkatan", "employment", false, true, true, false, true, false},
	{"SK Mutasi / Promosi", "decree", false, false, true, false, true, false},
	{"Ijazah Terakhir", "education", false, false, true, false, false, true},
	{"Sertifikat Kompetensi", "license", false, false, true, true, true, true},
	{"SIM", "license", false, false, true, true, true, true},
	{"NPWP", "finance", true, false, true, false, false, true},
	{"Kartu BPJS Kesehatan", "finance", true, false, true, false, false, true},
	{"Kartu BPJS Ketenagakerjaan", "finance", true, false, true, false, false, true},
	{"Buku Rekening", "finance", true, false, true, false, false, true},
	{"Surat Pengunduran Diri", "exit", false, false, false, false, false, false},
	{"Surat Keterangan Kerja", "exit", false, false, true, false, false, false},
}

// seedEmployee adds the default change reasons and document types to a company that has none yet.
func seedEmployee(ctx context.Context, db *database.DB) error {
	if err := seedChangeReasons(ctx, db); err != nil {
		return err
	}
	if err := seedDocumentTypes(ctx, db); err != nil {
		return err
	}
	return seedServices(ctx, db)
}

func seedChangeReasons(ctx context.Context, db *database.DB) error {
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.change_reason)`).Scan(&any); err != nil || any {
		return err
	}
	codes := codeprefix.Postgres{DB: db}
	for _, r := range ChangeReasons {
		code, err := codes.Next(ctx, "change_reason")
		if err != nil {
			return err
		}
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.change_reason (code, name, event, voluntary, requires_document, created_by)
			VALUES ($1, $2, $3, $4, $5, $6)`, code, r.Name, r.Event, r.Voluntary, r.RequiresDocument, systemUser); err != nil {
			return err
		}
	}
	return nil
}

// seedDocumentTypes adds the default Jenis Dokumen Karyawan to a company that has none yet.
func seedDocumentTypes(ctx context.Context, db *database.DB) error {
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.employee_document_type)`).Scan(&any); err != nil || any {
		return err
	}
	codes := codeprefix.Postgres{DB: db}
	for _, d := range EmployeeDocumentTypes {
		code, err := codes.Next(ctx, "employee_document_type")
		if err != nil {
			return err
		}
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.employee_document_type (code, name, category, sensitive, required, number_required, has_expiry,
			multiple, self_upload, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, code, d.Name, d.Category, d.Sensitive, d.Required,
			d.Number, d.Expiry, d.Multiple, d.SelfUpload, systemUser); err != nil {
			return err
		}
	}
	return nil
}

// serviceForm is a field of a seeded service (Jenis Layanan Karyawan.fields).
type serviceForm = map[string]any

func field(key, label, typ string, required bool, choices ...string) serviceForm {
	f := serviceForm{"key": key, "label": label, "type": typ, "required": required}
	if len(choices) > 0 {
		f["choices"] = choices
	}
	return f
}

// LetterSKK is the seeded text of the Surat Keterangan Kerja (HR edits it in Jenis Layanan Karyawan).
const LetterSKK = `Yang bertanda tangan di bawah ini menerangkan bahwa:

Nama: {nama}
No. Induk Karyawan: {noInduk}
Jabatan: {jabatan}
Unit kerja: {unit}
Lokasi kerja: {lokasi}

adalah karyawan {perusahaan} dengan status {jenisHubungan} sejak {tanggalMasuk} sampai dengan surat ini diterbitkan.

Surat keterangan ini dibuat untuk keperluan {isian:tujuan_surat}.`

// Services are the Jenis Layanan Karyawan a company starts with (concept §6, decision S5): the HR services of the
// first catalog, the optional ones switched off, and the two entries Employee Management already serves.
var Services = []struct {
	Name, Description, Category, Owner, Approval, Result string
	Link, Feed, Numbering, Template                      *string
	SLA                                                  int
	Sensitive, Active                                    bool
	Fields                                               []serviceForm
}{
	{Name: "Surat Keterangan Kerja", Description: "Surat yang menerangkan Anda bekerja di perusahaan ini, untuk bank, kedutaan, sekolah, atau keperluan lain. Data diri diambil dari data kepegawaian Anda.",
		Category: "letter", Owner: "hr", Approval: "none", Result: "letter", Numbering: str("ESS.SKK"), Template: str(LetterSKK), SLA: 2, Active: true,
		Fields: []serviceForm{field("tujuan_surat", "Tujuan surat", "choice", true, "Pengajuan kredit / KPR", "Pengajuan visa", "Keperluan sekolah anak", "Lainnya"),
			field("lembaga_tujuan", "Lembaga tujuan", "text", false), field("bahasa", "Bahasa", "choice", true, "Indonesia", "Inggris"),
			field("keterangan_tambahan", "Keterangan tambahan", "textarea", false)}},
	{Name: "Salinan / Legalisir Dokumen Kepegawaian", Description: "Salinan resmi SK, perjanjian kerja, atau dokumen kepegawaian lain atas nama Anda.",
		Category: "document", Owner: "hr", Approval: "none", Result: "document", SLA: 3, Active: true,
		Fields: []serviceForm{field("dokumen_yang_diminta", "Dokumen yang diminta", "text", true), field("jumlah_salinan", "Jumlah salinan", "number", true),
			field("keperluan", "Keperluan", "textarea", false)}},
	{Name: "Laporan Data Pekerjaan Salah", Description: "Laporkan bila unit, jabatan, atasan, lokasi, atau tanggal mulai bekerja Anda tercatat salah. HR memeriksa dan memperbaikinya.",
		Category: "data", Owner: "hr", Approval: "none", Result: "action", SLA: 3, Active: true,
		Fields: []serviceForm{field("data_yang_salah", "Data yang salah", "choice", true, "Unit kerja", "Jabatan", "Atasan langsung", "Lokasi kerja", "Tanggal mulai bekerja", "Jenis hubungan kerja", "Lainnya"),
			field("seharusnya", "Seharusnya", "textarea", true), field("bukti_pendukung", "Bukti pendukung", "file", false)}},
	{Name: "Pertanyaan Administrasi HR", Description: "Tanyakan BPJS, kebijakan perusahaan, hari kerja, atau administrasi kepegawaian. Jawaban tertulis tersimpan di pengajuan Anda.",
		Category: "question", Owner: "hr", Approval: "none", Result: "answer", SLA: 3, Active: true,
		Fields: []serviceForm{field("topik", "Topik", "choice", true, "BPJS", "Kebijakan perusahaan", "Hari kerja & libur", "Administrasi kepegawaian", "Lainnya"),
			field("pertanyaan", "Pertanyaan", "textarea", true)}},
	{Name: "Surat Keterangan Penghasilan", Description: "Surat yang menerangkan penghasilan Anda. Diproses petugas yang berwenang atas data penghasilan.",
		Category: "letter", Owner: "hr", Approval: "none", Result: "letter", Numbering: str("ESS.SKP"), SLA: 3, Sensitive: true,
		Fields: []serviceForm{field("tujuan_surat", "Tujuan surat", "text", true), field("lembaga_tujuan", "Lembaga tujuan", "text", false)}},
	{Name: "Permohonan Pindah Lokasi Kerja", Description: "Permohonan pindah lokasi kerja atas keinginan sendiri. Atasan memberi pendapat, HR memutuskan.",
		Category: "request", Owner: "hr", Approval: "supervisor", Result: "action", SLA: 10,
		Fields: []serviceForm{field("lokasi_yang_diinginkan", "Lokasi yang diinginkan", "text", true), field("alasan", "Alasan", "textarea", true),
			field("mulai_yang_diharapkan", "Mulai yang diharapkan", "date", false)}},
	{Name: "Kartu Identitas Karyawan Pengganti", Description: "Kartu identitas karyawan baru karena hilang atau rusak.",
		Category: "request", Owner: "hr", Approval: "none", Result: "action", SLA: 5,
		Fields: []serviceForm{field("alasan", "Alasan", "choice", true, "Hilang", "Rusak", "Perubahan data"), field("keterangan", "Keterangan", "textarea", false)}},
	{Name: "Perubahan Data Pribadi", Description: "Ubah kontak sendiri, atau ajukan perubahan alamat, status perkawinan, dan data identitas dengan bukti.",
		Category: "data", Owner: "em", Approval: "none", Result: "action", Link: str("/employee-self-service/profile"), Feed: str("em.request"), SLA: 3, Active: true},
	{Name: "Unggah Dokumen Kepegawaian", Description: "Unggah dokumen yang diminta HR (KTP, ijazah, sertifikat, SIM); HR memverifikasinya.",
		Category: "document", Owner: "em", Approval: "none", Result: "action", Link: str("/employee-self-service/documents"), Feed: str("em.document"), SLA: 3, Active: true},
}

func str(s string) *string { return &s }

// seedServices adds the default catalog and the central HR team to a company that has none yet.
func seedServices(ctx context.Context, db *database.DB) error {
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.employee_service_type)`).Scan(&any); err != nil {
		return err
	}
	codes := codeprefix.Postgres{DB: db}
	if !any {
		for _, x := range Services {
			code, err := codes.Next(ctx, "employee_service_type")
			if err != nil {
				return err
			}
			fields, _ := json.Marshal(x.Fields)
			if x.Fields == nil {
				fields = []byte("[]")
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.employee_service_type (code, name, description, is_active, category, owner, link_path, feed_kind,
				approval, sla_days, sensitive, result_kind, fields, numbering_doc_type, letter_template, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`, code, x.Name, x.Description, x.Active, x.Category, x.Owner,
				x.Link, x.Feed, x.Approval, x.SLA, x.Sensitive, x.Result, fields, x.Numbering, x.Template, systemUser); err != nil {
				return err
			}
		}
	}
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.employee_service_team)`).Scan(&any); err != nil || any {
		return err
	}
	code, err := codes.Next(ctx, "employee_service_team")
	if err != nil {
		return err
	}
	_, err = db.Q(ctx).Exec(ctx, `INSERT INTO pm.employee_service_team (code, name, description, central, created_by)
		VALUES ($1, 'Tim Layanan HR Pusat', 'Tim bawaan: melayani karyawan di lokasi kerja yang tidak punya tim sendiri. Tambahkan anggotanya.', true, $2)`, code, systemUser)
	return err
}
