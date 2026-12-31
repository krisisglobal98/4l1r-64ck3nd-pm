// Package refs reads the rows one master refers to in another, and who still uses a row. Every master table has
// the standard columns, so one lookup serves them all; the table names are constants of this service, never input.
package refs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/record"
)

// ErrNotFound: no live (not deleted) row has the code.
var ErrNotFound = errors.New("not found")

// Ref is a live row of a master table as another one refers to it.
type Ref struct {
	ID, Code, Name string
	Active         bool
}

// Lookup finds the live row of table with code (any case) and locks it against change until the transaction ends,
// so it cannot be deleted under the record that is being saved.
func Lookup(ctx context.Context, db *database.DB, table, code string) (Ref, error) {
	var r Ref
	err := db.Q(ctx).QueryRow(ctx, `SELECT id, code, name, is_active FROM pm.`+table+
		` WHERE lower(code) = lower($1) AND NOT is_deleted FOR SHARE`, code).Scan(&r.ID, &r.Code, &r.Name, &r.Active)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// CodeTaken reports whether any row of table, deleted ones included, has code (any case).
func CodeTaken(ctx context.Context, db *database.DB, table, code string) (bool, error) {
	var taken bool
	err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.`+table+` WHERE lower(code) = lower($1))`, code).Scan(&taken)
	return taken, err
}

// user is one place a row can still be used: a count of live rows that point to it.
type user struct {
	what string // shown as "<n> <what>"
	sql  string // counts live users of $1
}

// usage lists, per master table, who points to its rows. A row in use is not deleted (deactivate it instead).
var usage = map[string][]user{
	"archive_class": {
		{"klasifikasi di bawahnya", `SELECT count(*) FROM pm.archive_class WHERE parent_id = $1 AND NOT is_deleted`},
		{"peta klasifikasi sumber", `SELECT count(*) FROM pm.archive_source_map WHERE archive_class_id = $1 AND NOT is_deleted`},
	},
	"archive_source": {{"peta klasifikasi sumber", `SELECT count(*) FROM pm.archive_source_map WHERE archive_source_id = $1 AND NOT is_deleted`}},
	"retention_schedule": {
		{"klasifikasi arsip", `SELECT count(*) FROM pm.archive_class WHERE retention_schedule_id = $1 AND NOT is_deleted`},
		{"jenis dokumen karyawan", `SELECT count(*) FROM pm.employee_document_type WHERE retention_schedule_id = $1 AND NOT is_deleted`},
	},
	"security_level": {
		{"klasifikasi arsip", `SELECT count(*) FROM pm.archive_class WHERE security_level_id = $1 AND NOT is_deleted`},
		{"peta klasifikasi sumber", `SELECT count(*) FROM pm.archive_source_map WHERE security_level_id = $1 AND NOT is_deleted`},
	},
	"protection_category": {{"klasifikasi arsip", `SELECT count(*) FROM pm.archive_class WHERE protection_category_id = $1 AND NOT is_deleted`}},
	"account": {
		{"akun di bawahnya", `SELECT count(*) FROM pm.account WHERE parent_id = $1 AND NOT is_deleted`},
		{"kode biaya", `SELECT count(*) FROM pm.charge_code WHERE (revenue_account_id = $1 OR cost_account_id = $1) AND NOT is_deleted`},
		{"jenis pajak", `SELECT count(*) FROM pm.tax_type WHERE $1 IN (output_vat_account_id, input_vat_account_id, wht_payable_account_id, wht_prepaid_account_id) AND NOT is_deleted`},
		{"rekening perusahaan", `SELECT count(*) FROM pm.company_bank_account WHERE gl_account_id = $1 AND NOT is_deleted`},
		{"aturan penentuan akun", `SELECT count(*) FROM pm.account_determination WHERE account_id = $1 AND NOT is_deleted`},
	},
	"coa_template":         {{"akun template", `SELECT count(*) FROM pm.coa_template_account WHERE coa_template_id = $1 AND NOT is_deleted`}},
	"coa_template_account": {{"akun perusahaan", `SELECT count(*) FROM pm.account WHERE coa_template_account_id = $1 AND NOT is_deleted`}},
	"legal_entity": {
		{"tempat kegiatan usaha", `SELECT count(*) FROM pm.tax_registration WHERE legal_entity_id = $1 AND NOT is_deleted`},
		{"dimensi", `SELECT count(*) FROM pm.dimension_entity WHERE legal_entity_id = $1`},
		{"aturan penentuan akun", `SELECT count(*) FROM pm.account_determination WHERE legal_entity_id = $1 AND NOT is_deleted`},
	},
	"dimension": {
		{"dimensi di bawahnya", `SELECT count(*) FROM pm.dimension WHERE parent_dimension_id = $1 AND NOT is_deleted`},
		{"nilai dimensi", `SELECT count(*) FROM pm.dimension_value WHERE dimension_id = $1 AND NOT is_deleted`},
		{"aturan dimensi akun", `SELECT count(*) FROM pm.account_dimension ad JOIN pm.account a ON a.id = ad.account_id WHERE ad.dimension_id = $1 AND NOT a.is_deleted`},
	},
	"dimension_value": {{"nilai di bawahnya", `SELECT count(*) FROM pm.dimension_value WHERE parent_value_id = $1 AND NOT is_deleted`}},
	"org_level": {
		{"unit", `SELECT count(*) FROM pm.org_unit WHERE org_level_id = $1 AND NOT is_deleted`},
		{"jabatan", `SELECT count(*) FROM pm.jabatan WHERE org_level_id = $1 AND NOT is_deleted`},
		{"aturan approval", `SELECT count(DISTINCT r.id) FROM pm.approval_rule r LEFT JOIN pm.approval_rule_band b ON b.approval_rule_id = r.id
			WHERE (r.reach_level_id = $1 OR b.org_level_id = $1) AND NOT r.is_deleted`},
	},
	"unit_type": {
		{"unit", `SELECT count(*) FROM pm.org_unit WHERE unit_type_id = $1 AND NOT is_deleted`},
	},
	"org_unit": {
		{"unit di bawahnya", `SELECT count(*) FROM pm.org_unit WHERE parent_id = $1 AND NOT is_deleted`},
		{"tim penanganan tiket", `SELECT count(*) FROM pm.ticket_team t, pm.org_unit u WHERE u.id = $1 AND NOT t.is_deleted AND lower(t.unit_code) = lower(u.code)`},
		{"posisi", `SELECT count(*) FROM pm.position WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"approval custom", `SELECT count(*) FROM pm.custom_flow WHERE scope_unit_id = $1 AND NOT is_deleted`},
		{"tenaga penjualan", `SELECT count(*) FROM pm.sales_person WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"rekening perusahaan", `SELECT count(*) FROM pm.company_bank_account WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"gedung", `SELECT count(*) FROM pm.building WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"kalender kerja", `SELECT count(*) FROM pm.work_calendar WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"penerima tamu unit", `SELECT count(*) FROM pm.unit_receiver WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"nomor ekstensi", `SELECT count(*) FROM pm.phone_extension WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"alias unit", `SELECT count(*) FROM pm.unit_alias WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"lokasi kerja", `SELECT count(*) FROM pm.work_location WHERE org_unit_id = $1 AND NOT is_deleted`},
		{"badan hukum", `SELECT count(*) FROM pm.legal_entity WHERE org_unit_id = $1 AND NOT is_deleted`},
	},
	"grade": {
		{"jabatan", `SELECT count(*) FROM pm.jabatan WHERE grade_id = $1 AND NOT is_deleted`},
		{"aturan lembur", `SELECT count(*) FROM pm.overtime_rule o, pm.grade x WHERE x.id = $1 AND NOT o.is_deleted AND EXISTS (SELECT 1 FROM unnest(o.exempt_grades) c WHERE lower(c) = lower(x.code))`},
	},
	"jabatan": {
		{"posisi", `SELECT count(*) FROM pm.position WHERE jabatan_id = $1 AND NOT is_deleted`},
		{"jenis unit", `SELECT count(*) FROM pm.unit_type WHERE head_jabatan_id = $1 AND NOT is_deleted`},
		{"aturan lembur", `SELECT count(*) FROM pm.overtime_rule o, pm.jabatan x WHERE x.id = $1 AND NOT o.is_deleted AND EXISTS (SELECT 1 FROM unnest(o.exempt_jabatan) c WHERE lower(c) = lower(x.code))`},
	},
	"position": {
		{"posisi yang melapor ke sini", `SELECT count(*) FROM pm.position WHERE reports_to_id = $1 AND NOT is_deleted`},
		{"delegasi", `SELECT count(*) FROM pm.delegation WHERE position_id = $1 AND NOT is_deleted`},
		{"approval custom", `SELECT count(DISTINCT f.id) FROM pm.custom_flow f JOIN pm.custom_flow_step s ON s.custom_flow_id = f.id
			WHERE s.position_id = $1 AND NOT f.is_deleted`},
	},
	"work_location": {
		{"karyawan", `SELECT count(*) FROM pm.employee WHERE work_location_id = $1 AND NOT is_deleted`},
		{"lokasi absen", `SELECT count(*) FROM pm.attendance_location a, pm.work_location w WHERE w.id = $1 AND NOT a.is_deleted AND lower(a.work_location_code) = lower(w.code)`},
		{"tim layanan karyawan", `SELECT count(*) FROM pm.employee_service_team t, pm.work_location w WHERE w.id = $1 AND NOT t.is_deleted
			AND EXISTS (SELECT 1 FROM unnest(t.work_location_codes) c WHERE lower(c) = lower(w.code))`},
		{"jenis layanan karyawan", `SELECT count(*) FROM pm.employee_service_type t, pm.work_location w WHERE w.id = $1 AND NOT t.is_deleted
			AND EXISTS (SELECT 1 FROM unnest(t.work_location_codes) c WHERE lower(c) = lower(w.code))`},
		{"tim penanganan tiket", `SELECT count(*) FROM pm.ticket_team t, pm.work_location w WHERE w.id = $1 AND NOT t.is_deleted
			AND EXISTS (SELECT 1 FROM unnest(t.work_location_codes) c WHERE lower(c) = lower(w.code))`},
	},
	"employment_status": {
		{"karyawan", `SELECT count(*) FROM pm.employee WHERE employment_status_id = $1 AND NOT is_deleted`},
		{"jenis layanan karyawan", `SELECT count(*) FROM pm.employee_service_type t, pm.employment_status x WHERE x.id = $1 AND NOT t.is_deleted
			AND EXISTS (SELECT 1 FROM unnest(t.employment_type_codes) c WHERE lower(c) = lower(x.code))`},
	},
	"education_level": {{"karyawan", `SELECT count(*) FROM pm.employee WHERE education_level_id = $1 AND NOT is_deleted`}},
	"work_shift": {
		{"karyawan", `SELECT count(*) FROM pm.employee WHERE work_shift_id = $1 AND NOT is_deleted`},
		{"pola jadwal", `SELECT count(*) FROM pm.work_pattern t, pm.work_shift x WHERE x.id = $1 AND NOT t.is_deleted
			AND EXISTS (SELECT 1 FROM jsonb_array_elements(t.days) d WHERE lower(d->>'shiftCode') = lower(x.code))`},
	},
	"attendance_code": {{"jenis cuti dan izin", `SELECT count(*) FROM pm.leave_type t, pm.attendance_code x WHERE x.id = $1 AND NOT t.is_deleted
		AND lower(t.attendance_code) = lower(x.code)`}},
	"bank": {
		{"karyawan", `SELECT count(*) FROM pm.employee WHERE bank_id = $1 AND NOT is_deleted`},
		{"rekening mitra bisnis", `SELECT count(DISTINCT x.id) FROM pm.business_partner x JOIN pm.business_partner_bank_account a ON a.business_partner_id = x.id WHERE a.bank_id = $1 AND NOT x.is_deleted`},
		{"rekening perusahaan", `SELECT count(*) FROM pm.company_bank_account WHERE bank_id = $1 AND NOT is_deleted`},
		{"profil mutasi bank", `SELECT count(*) FROM pm.bank_statement_profile WHERE bank_id = $1 AND NOT is_deleted`},
	},
	"bank_statement_profile": {
		{"rekening perusahaan", `SELECT count(*) FROM pm.company_bank_account WHERE statement_profile_id = $1 AND NOT is_deleted`},
	},
	"currency": {
		{"negara", `SELECT count(*) FROM pm.country WHERE currency_id = $1 AND NOT is_deleted`},
		{"mitra bisnis", `SELECT count(*) FROM pm.business_partner WHERE (customer_currency_id = $1 OR vendor_currency_id = $1) AND NOT is_deleted`},
		{"rekening mitra bisnis", `SELECT count(DISTINCT x.id) FROM pm.business_partner x JOIN pm.business_partner_bank_account a ON a.business_partner_id = x.id WHERE a.currency_id = $1 AND NOT x.is_deleted`},
		{"kurs", `SELECT count(*) FROM pm.exchange_rate WHERE (from_currency_id = $1 OR to_currency_id = $1) AND NOT is_deleted`},
		{"kode biaya", `SELECT count(DISTINCT x.id) FROM pm.charge_code x LEFT JOIN pm.charge_code_rate r ON r.charge_code_id = x.id WHERE (x.currency_id = $1 OR r.currency_id = $1) AND NOT x.is_deleted`},
		{"rekening perusahaan", `SELECT count(*) FROM pm.company_bank_account WHERE currency_id = $1 AND NOT is_deleted`},
		{"akun", `SELECT count(*) FROM pm.account WHERE currency_id = $1 AND NOT is_deleted`},
		{"badan hukum", `SELECT count(*) FROM pm.legal_entity WHERE functional_currency_id = $1 AND NOT is_deleted`},
		{"aturan penentuan akun", `SELECT count(*) FROM pm.account_determination WHERE currency_id = $1 AND NOT is_deleted`},
	},
	"country": {
		{"kota", `SELECT count(*) FROM pm.city WHERE country_id = $1 AND NOT is_deleted`},
		{"bank", `SELECT count(*) FROM pm.bank WHERE country_id = $1 AND NOT is_deleted`},
		{"mitra bisnis", `SELECT count(*) FROM pm.business_partner WHERE country_id = $1 AND NOT is_deleted`},
		{"lokasi", `SELECT count(*) FROM pm.location WHERE country_id = $1 AND NOT is_deleted`},
	},
	"city": {
		{"alamat mitra bisnis", `SELECT count(DISTINCT x.id) FROM pm.business_partner x JOIN pm.business_partner_address a ON a.business_partner_id = x.id WHERE a.city_id = $1 AND NOT x.is_deleted`},
		{"lokasi", `SELECT count(*) FROM pm.location WHERE city_id = $1 AND NOT is_deleted`},
		{"gedung", `SELECT count(*) FROM pm.building WHERE city_id = $1 AND NOT is_deleted`},
		{"lokasi kerja", `SELECT count(*) FROM pm.work_location WHERE city_id = $1 AND NOT is_deleted`},
	},
	"building": {
		{"ruang rapat", `SELECT count(*) FROM pm.meeting_room WHERE building_id = $1 AND NOT is_deleted`},
		{"pos penerimaan", `SELECT count(*) FROM pm.reception_post WHERE building_id = $1 AND NOT is_deleted`},
		{"nomor ekstensi", `SELECT count(*) FROM pm.phone_extension WHERE building_id = $1 AND NOT is_deleted`},
		{"kontak layanan", `SELECT count(*) FROM pm.service_contact WHERE building_id = $1 AND NOT is_deleted`},
		{"sistem telepon", `SELECT count(DISTINCT s.id) FROM pm.phone_system s LEFT JOIN pm.phone_system_building b ON b.phone_system_id = s.id
			LEFT JOIN pm.phone_system_admin a ON a.phone_system_id = s.id WHERE (b.building_id = $1 OR a.building_id = $1) AND NOT s.is_deleted`},
		{"lokasi kerja", `SELECT count(DISTINCT l.id) FROM pm.work_location l JOIN pm.work_location_building b ON b.work_location_id = l.id WHERE b.building_id = $1 AND NOT l.is_deleted`},
	},
	"meeting_room":    {{"nomor ekstensi", `SELECT count(*) FROM pm.phone_extension WHERE meeting_room_id = $1 AND NOT is_deleted`}},
	"reception_post":  {{"nomor ekstensi", `SELECT count(*) FROM pm.phone_extension WHERE reception_post_id = $1 AND NOT is_deleted`}},
	"service_contact": {{"nomor ekstensi", `SELECT count(*) FROM pm.phone_extension WHERE service_contact_id = $1 AND NOT is_deleted`}},
	"phone_extension": {{"pengecualian direktori", `SELECT count(*) FROM pm.directory_exception WHERE via_extension_id = $1 AND NOT is_deleted`}},
	"visitor_type":    {{"tujuan kunjungan", `SELECT count(DISTINCT x.id) FROM pm.visit_purpose x JOIN pm.visit_purpose_type t ON t.visit_purpose_id = x.id WHERE t.visitor_type_id = $1 AND NOT x.is_deleted`}},
	"room_amenity":    {{"ruang rapat", `SELECT count(DISTINCT x.id) FROM pm.meeting_room x JOIN pm.meeting_room_amenity a ON a.meeting_room_id = x.id WHERE a.room_amenity_id = $1 AND NOT x.is_deleted`}},
	"payment_term":    {{"mitra bisnis", `SELECT count(*) FROM pm.business_partner WHERE (customer_payment_term_id = $1 OR vendor_payment_term_id = $1) AND NOT is_deleted`}},
	"tax_type": {
		{"mitra bisnis", `SELECT count(*) FROM pm.business_partner WHERE vendor_tax_type_id = $1 AND NOT is_deleted`},
		{"kode biaya", `SELECT count(*) FROM pm.charge_code WHERE (ppn_tax_type_id = $1 OR pph_tax_type_id = $1) AND NOT is_deleted`},
	},
	"container_type": {{"kode biaya", `SELECT count(DISTINCT x.id) FROM pm.charge_code x JOIN pm.charge_code_rate r ON r.charge_code_id = x.id WHERE r.container_type_id = $1 AND NOT x.is_deleted`}},
	"uom":            {{"komoditas", `SELECT count(*) FROM pm.commodity WHERE uom_id = $1 AND NOT is_deleted`}},
	"packaging":      {{"komoditas", `SELECT count(*) FROM pm.commodity WHERE packaging_id = $1 AND NOT is_deleted`}},
	"sales_person":   {{"mitra bisnis", `SELECT count(*) FROM pm.business_partner WHERE sales_person_id = $1 AND NOT is_deleted`}},
	"employee": {
		{"posisi (pemegang)", `SELECT count(*) FROM pm.position WHERE holder_employee_id = $1 AND NOT is_deleted`},
		{"posisi (Plt)", `SELECT count(*) FROM pm.position WHERE acting_employee_id = $1 AND NOT is_deleted`},
		{"delegasi", `SELECT count(*) FROM pm.delegation WHERE delegate_employee_id = $1 AND NOT is_deleted`},
		{"tenaga penjualan", `SELECT count(*) FROM pm.sales_person WHERE employee_id = $1 AND NOT is_deleted`},
		{"ruang rapat (penanggung jawab)", `SELECT count(*) FROM pm.meeting_room WHERE pic_employee_id = $1 AND NOT is_deleted`},
		{"grup kalender", `SELECT count(*) FROM pm.calendar_group_member m JOIN pm.calendar_group g ON g.id = m.calendar_group_id WHERE m.employee_id = $1 AND NOT g.is_deleted`},
		{"pos penerimaan (petugas)", `SELECT count(*) FROM pm.reception_post_officer o JOIN pm.reception_post x ON x.id = o.reception_post_id WHERE o.employee_id = $1 AND NOT x.is_deleted`},
		{"penerima tamu unit", `SELECT count(*) FROM pm.unit_receiver_member m JOIN pm.unit_receiver x ON x.id = m.unit_receiver_id WHERE m.employee_id = $1 AND NOT x.is_deleted`},
		{"nomor ekstensi (pemegang)", `SELECT count(*) FROM pm.phone_extension_holder h JOIN pm.phone_extension x ON x.id = h.phone_extension_id WHERE h.employee_id = $1 AND NOT x.is_deleted`},
		{"sistem telepon (pengelola)", `SELECT count(DISTINCT x.id) FROM pm.phone_system_admin a JOIN pm.phone_system x ON x.id = a.phone_system_id WHERE a.employee_id = $1 AND NOT x.is_deleted`},
		{"pengecualian direktori", `SELECT count(*) FROM pm.directory_exception WHERE employee_id = $1 AND NOT is_deleted`},
		{"tim layanan karyawan", `SELECT count(*) FROM pm.employee_service_team t, pm.employee e WHERE e.id = $1 AND NOT t.is_deleted
			AND EXISTS (SELECT 1 FROM unnest(t.member_codes) c WHERE lower(c) = lower(e.code))`},
		{"tim penanganan tiket", `SELECT count(*) FROM pm.ticket_team t, pm.employee e WHERE e.id = $1 AND NOT t.is_deleted
			AND EXISTS (SELECT 1 FROM unnest(t.member_codes) c WHERE lower(c) = lower(e.code))`},
	},
	"ticket_category": {
		{"subkategori", `SELECT count(*) FROM pm.ticket_category c, pm.ticket_category x WHERE x.id = $1 AND NOT c.is_deleted AND lower(c.parent_code) = lower(x.code)`},
		{"tim penanganan tiket", `SELECT count(*) FROM pm.ticket_team t, pm.ticket_category x WHERE x.id = $1 AND NOT t.is_deleted
			AND EXISTS (SELECT 1 FROM unnest(t.category_codes) c WHERE lower(c) = lower(x.code))`},
	},
	"ticket_priority": {{"kategori tiket (prioritas bawaan)", `SELECT count(*) FROM pm.ticket_category c, pm.ticket_priority x WHERE x.id = $1 AND NOT c.is_deleted
		AND lower(c.priority_code) = lower(x.code)`}},
	"project_status": {{"template proyek", `SELECT count(*) FROM pm.project_template t, pm.project_status x WHERE x.id = $1 AND NOT t.is_deleted
		AND EXISTS (SELECT 1 FROM jsonb_array_elements(t.statuses) s WHERE lower(s->>'statusCode') = lower(x.code))`}},
	"project_template": {{"jenis proyek", `SELECT count(*) FROM pm.project_type p, pm.project_template x WHERE x.id = $1 AND NOT p.is_deleted
		AND lower(p.template_code) = lower(x.code)`}},
	"approval_rule": {
		{"delegasi", `SELECT count(*) FROM pm.delegation d JOIN pm.delegation_rule x ON x.delegation_id = d.id
			WHERE x.approval_rule_id = $1 AND NOT d.is_deleted`},
		{"approval custom", `SELECT count(*) FROM pm.custom_flow WHERE approval_rule_id = $1 AND NOT is_deleted`},
	},
}

// UsedBy says who still uses the row id of table, e.g. ["6 unit", "4 jabatan"]; empty when nothing does.
func UsedBy(ctx context.Context, db *database.DB, table, id string) ([]string, error) {
	var out []string
	for _, u := range usage[table] {
		var n int
		if err := db.Q(ctx).QueryRow(ctx, u.sql, id).Scan(&n); err != nil {
			return nil, fmt.Errorf("usage of %s by %s: %w", table, u.what, err)
		}
		if n > 0 {
			out = append(out, fmt.Sprintf("%d %s", n, u.what))
		}
	}
	return out, nil
}

// InUseMessage is the refusal of a delete: "<Noun> <name> masih dipakai 6 unit, 4 jabatan; …".
func InUseMessage(noun, name string, used []string) string {
	return fmt.Sprintf("%s %s masih dipakai %s; tidak dapat dihapus. Nonaktifkan saja.", noun, name, strings.Join(used, ", "))
}

// Pick resolves the relation in field to a live row of table by code. A missing row is a problem; so is an inactive
// one, unless it is the row the record already points to (keptID): old choices stay readable after deactivation.
// label names the master in messages ("Grade"); nil code is no relation. It answers nil when there is none.
func Pick(ctx context.Context, db *database.DB, table, field, label string, code, keptID *string, p *record.Problems) (*Ref, error) {
	if code == nil || p.Has(field) {
		return nil, nil
	}
	r, err := Lookup(ctx, db, table, *code)
	switch {
	case errors.Is(err, ErrNotFound):
		p.Add(field, fmt.Sprintf("%s \"%s\" tidak ditemukan.", label, *code))
		return nil, nil
	case err != nil:
		return nil, err
	case !r.Active && (keptID == nil || *keptID != r.ID):
		p.Add(field, fmt.Sprintf("%s %s nonaktif; pilih %s lain.", label, r.Name, strings.ToLower(label)))
		return nil, nil
	}
	return &r, nil
}

// PickCodes keeps the codes of a list that name live rows of table, in their stored spelling; an unknown one is a
// problem of field. An inactive one stays when the record already holds it (kept), so old choices stay readable.
func PickCodes(ctx context.Context, db *database.DB, table, field, label string, codes, kept []string, p *record.Problems) ([]string, error) {
	out := []string{}
	for _, c := range codes {
		r, err := Lookup(ctx, db, table, c)
		switch {
		case errors.Is(err, ErrNotFound):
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

// Duplicate is the name of another live row of table whose column equals value (case-insensitive when ci), ""
// when none; selfID is the row being saved ("" on create). Table and column are constants of the caller.
func Duplicate(ctx context.Context, db *database.DB, table, column, value, selfID string, ci bool) (string, error) {
	cond := column + ` = $1`
	if ci {
		cond = `lower(` + column + `) = lower($1)`
	}
	var other string
	err := db.Q(ctx).QueryRow(ctx, `SELECT name FROM pm.`+table+` WHERE `+cond+` AND NOT is_deleted AND id::text <> $2`, value, selfID).Scan(&other)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return other, err
}
