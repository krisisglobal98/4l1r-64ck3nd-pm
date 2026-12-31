//go:build e2e

// Black-box tests of the Portal Master API: positive, negative, security and stress scenarios per master over HTTP
// against a running service, with the database read directly to check what was stored. `make test-e2e` runs them.
//
//	E2E_BASE_URL=http://localhost:8082 TEST_DATABASE_URL=… go test -tags e2e -count=1 -v ./test/e2e/
//
// Run the service against the TEST database only: the suite commits and cleans up after itself.
// One file per master (levels_test.go is the pilot); this file holds what they share.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	userID   = "00000000-0000-7000-8000-000000000001"
	systemID = "00000000-0000-7000-8000-000000000000"
)

var (
	baseURL string
	db      *pgxpool.Pool // the application role in tenant A: the suite sees what the service sees
	owner   *pgxpool.Pool // the table owner: reset() clears every tenant
	client  = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConns: 300, MaxIdleConnsPerHost: 300}}
	uuidV7  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	genCode = regexp.MustCompile(`^ML\d{3,}$`)
	utcTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$`)
)

func TestMain(m *testing.M) {
	baseURL = strings.TrimRight(os.Getenv("E2E_BASE_URL"), "/")
	dsn, appDSN := os.Getenv("TEST_DATABASE_URL"), os.Getenv("TEST_APP_DATABASE_URL")
	if baseURL == "" || dsn == "" || appDSN == "" {
		fmt.Println("E2E_BASE_URL, TEST_DATABASE_URL and TEST_APP_DATABASE_URL are required")
		os.Exit(2)
	}
	if !strings.Contains(dsn, "_test") || !strings.Contains(appDSN, "_test") {
		fmt.Println("refusing to run: TEST_DATABASE_URL and TEST_APP_DATABASE_URL must point to a *_test database")
		os.Exit(2)
	}
	var err error
	if owner, err = pgxpool.New(context.Background(), dsn); err != nil {
		panic(err)
	}
	cfg, err := pgxpool.ParseConfig(appDSN)
	if err != nil {
		panic(err)
	}
	// Every direct read and insert of the suite is in the migrated tenant, under Row-Level Security.
	cfg.ConnConfig.RuntimeParams["app.tenant_id"] = tenantA
	if db, err = pgxpool.NewWithConfig(context.Background(), cfg); err != nil {
		panic(err)
	}
	reset()
	code := m.Run()
	reset()
	db.Close()
	owner.Close()
	os.Exit(code)
}

// tenantA is the tenant migrated from before tenants existed (the default user's tenant).
const tenantA = "00000000-0000-7000-8000-0000000000a1"

// reset puts the test database back to the migration seed.
func reset() {
	ctx := context.Background()
	for _, q := range []string{
		`DELETE FROM pm.outbox`,
		`DELETE FROM pm.work_location_building`,
		`DELETE FROM pm.custom_flow_step`, `DELETE FROM pm.custom_flow`,
		`DELETE FROM pm.delegation_rule`, `DELETE FROM pm.delegation`,
		`DELETE FROM pm.approval_rule_band`, `DELETE FROM pm.approval_rule`,
		`DELETE FROM pm.position`,
		`UPDATE pm.unit_type SET head_jabatan_id = NULL`,
		`DELETE FROM pm.jabatan`, `DELETE FROM pm.grade`,
		// Accounting foundation: rules, registrations, legal entities, own dimensions (the core ones of tenant A stay as seeded),
		// the accounts' links to tax types, then (after the accounts) the global templates.
		`DELETE FROM pm.account_determination`, `DELETE FROM pm.account_dimension`, `DELETE FROM pm.tax_registration`, `DELETE FROM pm.dimension_entity`,
		`DELETE FROM pm.legal_entity`, `UPDATE pm.dimension_value SET parent_value_id = NULL`, `DELETE FROM pm.dimension_value`,
		`UPDATE pm.dimension SET parent_dimension_id = NULL`, `DELETE FROM pm.dimension WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.tax_type SET output_vat_account_id = NULL, input_vat_account_id = NULL, wht_payable_account_id = NULL, wht_prepaid_account_id = NULL`,
		`DELETE FROM pm.exchange_rate`, `DELETE FROM pm.charge_code_rate`, `DELETE FROM pm.charge_code`, `DELETE FROM pm.company_bank_account`, `UPDATE pm.bank_statement_profile SET bank_id = NULL`, `DELETE FROM pm.bank_statement_profile WHERE created_by <> '` + systemID + `'`, `DELETE FROM pm.company_profile`, `DELETE FROM pm.system_parameter`, `DELETE FROM pm.form_setting`, `DELETE FROM pm.approval_setting`, `UPDATE pm.account SET parent_id = NULL`, `DELETE FROM pm.account`,
		`DELETE FROM pm.coa_template_account`, `DELETE FROM pm.coa_template`,
		`DELETE FROM pm.business_partner_address`, `DELETE FROM pm.business_partner_contact`, `DELETE FROM pm.business_partner_bank_account`,
		`DELETE FROM pm.business_partner`, `DELETE FROM pm.sales_person`,
		// Phone Extension: everything a test made goes; the default system each company got is put back as seeded.
		`DELETE FROM pm.phone_pbx_entry`, `DELETE FROM pm.phone_pbx_upload`,
		`DELETE FROM pm.directory_exception`, `DELETE FROM pm.unit_alias`, `DELETE FROM pm.phone_extension_event`, `DELETE FROM pm.phone_extension_holder`,
		`DELETE FROM pm.phone_extension`, `DELETE FROM pm.service_contact`, `DELETE FROM pm.phone_system_admin`, `DELETE FROM pm.phone_system_building`,
		`DELETE FROM pm.phone_system WHERE created_by <> '` + systemID + `'`,
		`UPDATE pm.phone_system SET is_default = true, is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, main_number = NULL,
		   ext_min_length = 3, ext_max_length = 5, name = 'Sistem Telepon Utama', updated_at = NULL, updated_by = NULL, version = 1`,
		// Buku Tamu: posts and unit receivers go; the seeded kinds and purposes of the migrated tenant stay (as seeded).
		`DELETE FROM pm.unit_receiver_member`, `DELETE FROM pm.unit_receiver`, `DELETE FROM pm.reception_post_officer`, `DELETE FROM pm.reception_post`,
		`DELETE FROM pm.visit_purpose WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.visit_purpose_type pt USING pm.visitor_type t WHERE t.id = pt.visitor_type_id AND (t.tenant_id <> '` + tenantA + `' OR t.created_by <> '` + systemID + `')`,
		`DELETE FROM pm.visitor_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.visitor_type SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, valid_from = NULL, valid_to = NULL,
		   updated_at = NULL, updated_by = NULL, version = 1`,
		`UPDATE pm.visit_purpose SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, valid_from = NULL, valid_to = NULL,
		   updated_at = NULL, updated_by = NULL, version = 1`,
		`DELETE FROM pm.calendar_group_member`, `DELETE FROM pm.calendar_group`,
		`DELETE FROM pm.meeting_room_amenity`, `DELETE FROM pm.meeting_room`, `DELETE FROM pm.room_amenity`, `DELETE FROM pm.building`,
		`DELETE FROM pm.employee`, `DELETE FROM pm.employment_status`, `DELETE FROM pm.education_level`, `DELETE FROM pm.work_shift`, `DELETE FROM pm.bank`,
		// Employee Management: work locations go; the seeded change reasons of the migrated tenant stay (as seeded).
		`DELETE FROM pm.work_location`,
		`DELETE FROM pm.change_reason WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.change_reason SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, valid_from = NULL, valid_to = NULL,
		   updated_at = NULL, updated_by = NULL, version = 1`,
		// The seeded document types of the migrated tenant stay too (as seeded).
		`DELETE FROM pm.employee_document_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.employee_document_type SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, valid_from = NULL, valid_to = NULL,
		   updated_at = NULL, updated_by = NULL, version = 1, retention_schedule_id = NULL, employment_type_codes = '{}', jabatan_codes = '{}'`,
		// Employee Self Service: the seeded catalog and central team of the migrated tenant stay (as seeded).
		`DELETE FROM pm.employee_service_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.employee_service_team WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.employee_service_team SET member_codes = '{}', work_location_codes = '{}', is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, version = 1`,
		// Ticket Support and Project Management: what the migrated tenant was seeded with stays, everything else goes.
		`DELETE FROM pm.ticket_team WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.ticket_category WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.ticket_priority WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.ticket_resolution WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.project_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.project_template WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.project_status WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		// Absensi: the seeded codes and leave types of the migrated tenant stay.
		`DELETE FROM pm.work_pattern`,
		`DELETE FROM pm.attendance_location`,
		`DELETE FROM pm.overtime_rule WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.leave_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.attendance_code WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		// Reference masters: the standard rows of the migrated tenant stay (as seeded), everything else goes.
		`DELETE FROM pm.commodity`, `DELETE FROM pm.location`,
		`DELETE FROM pm.city`, `DELETE FROM pm.payment_term`, `DELETE FROM pm.tax_type`,
		// Global reference masters: the standard rows (seeded by the system) stay, the ones a test added go.
		`UPDATE pm.country SET currency_id = NULL WHERE currency_id IN (SELECT id FROM pm.currency WHERE created_by <> '` + systemID + `')`,
		`DELETE FROM pm.country WHERE created_by <> '` + systemID + `'`,
		`DELETE FROM pm.currency WHERE created_by <> '` + systemID + `'`,
		`UPDATE pm.country SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		// Logistics reference rows: the seeded ones of the migrated tenant stay, everything else goes.
		`DELETE FROM pm.incoterm WHERE created_by <> '` + systemID + `'`,
		`DELETE FROM pm.container_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.packaging WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.uom WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.doc_numbering WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.doc_numbering SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`DELETE FROM pm.document_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.service_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.document_type SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`UPDATE pm.service_type SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`UPDATE pm.incoterm SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`UPDATE pm.container_type SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`UPDATE pm.packaging SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`UPDATE pm.uom SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`UPDATE pm.currency SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		// Kalender Perusahaan: the seeded default calendar and agenda types of the migrated tenant stay (as seeded).
		`DELETE FROM pm.holiday`,
		`DELETE FROM pm.work_calendar WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.work_calendar SET work_days = '{1,2,3,4,5}', start_time = '08:00', end_time = '17:00', time_zone = 'Asia/Jakarta', is_active = true,
		   is_deleted = false, deleted_at = NULL, deleted_by = NULL, valid_from = NULL, valid_to = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`DELETE FROM pm.agenda_type WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.agenda_type SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, valid_from = NULL, valid_to = NULL,
		   updated_at = NULL, updated_by = NULL, version = 1`,
		// e-Arsip: classes and schedules go; the seeded security levels and protection categories of the migrated tenant stay.
		`DELETE FROM pm.archive_source_map`, `DELETE FROM pm.archive_source`, `UPDATE pm.archive_class SET parent_id = NULL`, `DELETE FROM pm.archive_class`, `DELETE FROM pm.retention_schedule`,
		`DELETE FROM pm.security_level WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`DELETE FROM pm.protection_category WHERE tenant_id <> '` + tenantA + `' OR created_by <> '` + systemID + `'`,
		`UPDATE pm.security_level SET is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`UPDATE pm.protection_category SET holder_roles = '{}', is_active = true, is_deleted = false, deleted_at = NULL, deleted_by = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`DELETE FROM pm.org_unit`,
		`DELETE FROM pm.org_level WHERE code NOT IN ('group','region','wilayah','company','unit','org1','org2','org3')`,
		`UPDATE pm.org_level SET name = CASE code WHEN 'group' THEN 'Group' WHEN 'region' THEN 'Region' WHEN 'wilayah' THEN 'Wilayah'
		   WHEN 'company' THEN 'Perusahaan' WHEN 'unit' THEN 'Unit Operasional' WHEN 'org1' THEN 'Organisasi Level 1'
		   WHEN 'org2' THEN 'Organisasi Level 2' ELSE 'Organisasi Level 3' END,
		   rank = CASE code WHEN 'group' THEN 1 WHEN 'region' THEN 2 WHEN 'wilayah' THEN 3 WHEN 'company' THEN 4 WHEN 'unit' THEN 5
		   WHEN 'org1' THEN 6 WHEN 'org2' THEN 7 ELSE 8 END,
		   description = NULL, is_active = true, valid_from = NULL, valid_to = NULL, updated_at = NULL, updated_by = NULL, version = 1`,
		`DELETE FROM pm.unit_type WHERE code NOT IN ('EST','PKS','PLS','BLK','KTR')`,
		`UPDATE pm.unit_type SET name = CASE code WHEN 'EST' THEN 'Kebun Inti' WHEN 'PKS' THEN 'Pabrik Kelapa Sawit' WHEN 'PLS' THEN 'Kebun Plasma'
		   WHEN 'BLK' THEN 'Gudang Bulking' ELSE 'Kantor Perwakilan' END,
		   description = NULL, is_active = true, valid_from = NULL, valid_to = NULL, updated_at = NULL, updated_by = NULL, version = 1,
		   is_deleted = false, deleted_at = NULL, deleted_by = NULL`,
		// Tenants other than the migrated one (the isolation suite) leave nothing behind.
		`DELETE FROM pm.org_level WHERE tenant_id <> '` + tenantA + `'`, `DELETE FROM pm.unit_type WHERE tenant_id <> '` + tenantA + `'`,
		`DELETE FROM pm.code_prefix WHERE tenant_id <> '` + tenantA + `'`,
		`UPDATE pm.code_prefix SET last_number = 0, is_active = true WHERE code IN ('org_level', 'unit_type', 'org_unit', 'grade', 'jabatan', 'position', 'approval_rule', 'delegation', 'custom_flow', 'employment_status', 'education_level', 'work_shift', 'bank', 'employee', 'city', 'payment_term', 'tax_type', 'business_partner', 'sales_person', 'location', 'commodity', 'exchange_rate', 'charge_code', 'company_bank_account', 'building', 'room_amenity', 'meeting_room', 'holiday', 'calendar_group', 'retention_schedule', 'archive_class', 'archive_source', 'archive_source_map', 'reception_post', 'unit_receiver', 'work_location')`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.security_level c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'security_level'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.protection_category c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'protection_category'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.work_calendar c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'work_calendar'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.agenda_type c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'agenda_type'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.visitor_type c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'visitor_type'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.visit_purpose c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'visit_purpose'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.change_reason c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'change_reason'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.employee_document_type c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'employee_document_type'`,
		// The seeded currencies and countries keep their numbers: the counter continues after them.
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.container_type c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'container_type'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.packaging c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'packaging'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.uom c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'uom'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.document_type c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'document_type'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.service_type c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'service_type'`,
		`UPDATE pm.code_prefix p SET last_number = (SELECT count(*) FROM pm.doc_numbering c WHERE c.tenant_id = p.tenant_id), is_active = true WHERE code = 'doc_numbering'`,
	} {
		if _, err := owner.Exec(ctx, q); err != nil {
			panic(err)
		}
	}
}

/* ---------------- HTTP helpers ---------------- */

type resp struct {
	Status int
	Header http.Header
	Raw    []byte
	Obj    map[string]any
	List   []map[string]any
}

func (r resp) str(k string) string {
	if s, ok := r.Obj[k].(string); ok {
		return s
	}
	return ""
}

// problem is the message of a field in a 422 answer.
func (r resp) problem(field string) string {
	d, _ := r.Obj["details"].(map[string]any)
	ps, _ := d["problems"].([]any)
	for _, p := range ps {
		m := p.(map[string]any)
		if m["field"] == field {
			return m["message"].(string)
		}
	}
	return ""
}

func call(t testing.TB, method, path string, body any, hdr ...string) resp {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, baseURL+path, rd)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := client.Do(req)
	if err != nil {
		t.Errorf("%s %s: %v", method, path, err)
		return resp{}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{Status: res.StatusCode, Header: res.Header, Raw: raw}
	if len(raw) > 0 && raw[0] == '[' {
		_ = json.Unmarshal(raw, &out.List)
	} else {
		_ = json.Unmarshal(raw, &out.Obj)
	}
	return out
}

func want(t testing.TB, r resp, status int) bool {
	t.Helper()
	if r.Status != status {
		t.Errorf("status %d, want %d: %s", r.Status, status, trunc(r.Raw))
		return false
	}
	return true
}

func trunc(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "…"
	}
	return string(b)
}

/* ---------------- Load helpers ---------------- */

func parallel(n, workers int, fn func(i int)) {
	var wg sync.WaitGroup
	jobs := make(chan int)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				fn(i)
			}
		}()
	}
	for i := range n {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}
