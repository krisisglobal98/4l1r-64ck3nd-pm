package tenant

import (
	"context"
	"encoding/json"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// TicketPriorities are the Prioritas & SLA a company starts with (requirements §SLA): targets in working minutes and
// the impact × urgency matrix (person|unit|company : low|medium|high). A company changes the numbers in the master.
var TicketPriorities = []struct {
	Name, Color             string
	Rank, Response, Resolve int
	Escalate1, Escalate2    *int
	Cells                   []string
}{
	{"P1 Kritis", "red", 1, 30, 240, num(30), num(60), []string{"unit:high", "company:medium", "company:high"}},
	{"P2 Tinggi", "orange", 2, 60, 480, num(60), num(240), []string{"person:high", "unit:medium", "company:low"}},
	{"P3 Sedang", "yellow", 3, 240, 1440, num(240), nil, []string{"person:medium", "unit:low"}},
	{"P4 Rendah", "blue", 4, 480, 2400, nil, nil, []string{"person:low"}},
}

// ticketCategory is a seeded Kategori Tiket; Children are its subcategories.
type ticketCategory struct {
	Name, Kind, Approval, Module string
	Resolve                      int // replaces the priority's target when not 0
	Fields                       []serviceForm
	Children                     []ticketCategory
}

// TicketCategories are the Kategori Tiket a company starts with: the usual IT helpdesk tree, and "Aplikasi ALIR" with a
// subcategory per module in use (T1).
var TicketCategories = []ticketCategory{
	{Name: "Perangkat Keras", Kind: "incident", Children: []ticketCategory{
		{Name: "Laptop / Komputer", Kind: "incident"}, {Name: "Monitor & Aksesori", Kind: "incident"}, {Name: "Permintaan Perangkat Baru", Kind: "request", Approval: "supervisor"},
	}},
	{Name: "Printer & Scanner", Kind: "incident"},
	{Name: "Jaringan & Internet", Kind: "incident", Children: []ticketCategory{
		{Name: "Internet Lambat / Putus", Kind: "incident"}, {Name: "Wi-Fi", Kind: "incident"}, {Name: "VPN", Kind: "incident"},
	}},
	{Name: "Akun & Akses", Kind: "request", Children: []ticketCategory{
		{Name: "Reset Kata Sandi", Kind: "request", Resolve: 60, Fields: []serviceForm{field("nama_akun", "Nama akun", "text", true)}},
		{Name: "Permintaan Akses", Kind: "request", Approval: "supervisor", Fields: []serviceForm{field("aplikasi", "Aplikasi atau folder", "text", true),
			field("alasan", "Alasan", "textarea", true)}},
	}},
	{Name: "Email", Kind: "incident"},
	{Name: "Aplikasi & Perangkat Lunak", Kind: "incident", Children: []ticketCategory{
		{Name: "Instalasi Aplikasi", Kind: "request", Approval: "supervisor"}, {Name: "Aplikasi Error", Kind: "incident"},
	}},
	{Name: "Aplikasi ALIR", Kind: "incident", Children: []ticketCategory{
		{Name: "Authentication", Kind: "incident", Module: "authentication"},
		{Name: "Portal Master Data", Kind: "incident", Module: "portal-master"},
		{Name: "Employee Self Service", Kind: "incident", Module: "employee-self-service"},
		{Name: "Employee Management", Kind: "incident", Module: "employee-management"},
		{Name: "Akunting & Finance", Kind: "incident", Module: "accounting"},
		{Name: "Analytic", Kind: "incident", Module: "analytic"},
		{Name: "Freight Forwarding", Kind: "incident", Module: "freight-forwarding"},
		{Name: "e-Knowledge", Kind: "incident", Module: "e-knowledge"},
		{Name: "Meeting Room", Kind: "incident", Module: "meeting-room"},
		{Name: "Phone Extension", Kind: "incident", Module: "phone-extension"},
		{Name: "e-Arsip", Kind: "incident", Module: "e-archive"},
		{Name: "Kalender Perusahaan", Kind: "incident", Module: "calendar"},
		{Name: "Buku Tamu", Kind: "incident", Module: "visitor"},
		{Name: "Ticket Support", Kind: "incident", Module: "ticket-support"},
		{Name: "Project Management", Kind: "incident", Module: "project"},
	}},
	{Name: "Pertanyaan Umum", Kind: "question"},
}

// TicketResolutions are the Kode Penyelesaian a company starts with.
var TicketResolutions = []struct{ Name, Outcome string }{
	{"Masalah diselesaikan", "resolved"},
	{"Solusi sementara", "workaround"},
	{"Pertanyaan dijawab", "answered"},
	{"Tidak dapat direproduksi", "not_reproducible"},
	{"Duplikat tiket lain", "duplicate"},
	{"Permintaan ditolak", "rejected"},
}

// TicketCentralTeam is the team a company starts with: central for every top-level category, members to be added.
const TicketCentralTeam = "Tim Helpdesk TI"

func num(n int) *int { return &n }

// seedTicketSupport adds the default priorities, categories, resolution codes and central team to a company that has
// none of each yet.
func seedTicketSupport(ctx context.Context, db *database.DB) error {
	codes := codeprefix.Postgres{DB: db}
	empty := func(table string) (bool, error) {
		var any bool
		err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.`+table+`)`).Scan(&any)
		return !any, err
	}
	if ok, err := empty("ticket_priority"); err != nil {
		return err
	} else if ok {
		for _, x := range TicketPriorities {
			code, err := codes.Next(ctx, "ticket_priority")
			if err != nil {
				return err
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.ticket_priority (code, name, rank, color, response_minutes, resolve_minutes, escalate1_minutes,
				escalate2_minutes, matrix_cells, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
				code, x.Name, x.Rank, x.Color, x.Response, x.Resolve, x.Escalate1, x.Escalate2, x.Cells, systemUser); err != nil {
				return err
			}
		}
	}
	if ok, err := empty("ticket_category"); err != nil {
		return err
	} else if ok {
		var insert func(c ticketCategory, parent *string, order int) (string, error)
		insert = func(c ticketCategory, parent *string, order int) (string, error) {
			code, err := codes.Next(ctx, "ticket_category")
			if err != nil {
				return "", err
			}
			fields := []byte("[]")
			if c.Fields != nil {
				fields, _ = json.Marshal(c.Fields)
			}
			approval := c.Approval
			if approval == "" {
				approval = "none"
			}
			var module *string
			if c.Module != "" {
				module = &c.Module
			}
			var resolve *int
			if c.Resolve > 0 {
				resolve = &c.Resolve
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.ticket_category (code, name, parent_code, kind, module_key, approval, resolve_minutes, fields,
				sort_order, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
				code, c.Name, parent, c.Kind, module, approval, resolve, fields, order, systemUser); err != nil {
				return "", err
			}
			for i, ch := range c.Children {
				if _, err := insert(ch, &code, (i+1)*10); err != nil {
					return "", err
				}
			}
			return code, nil
		}
		for i, c := range TicketCategories {
			if _, err := insert(c, nil, (i+1)*10); err != nil {
				return err
			}
		}
	}
	if ok, err := empty("ticket_resolution"); err != nil {
		return err
	} else if ok {
		for i, x := range TicketResolutions {
			code, err := codes.Next(ctx, "ticket_resolution")
			if err != nil {
				return err
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.ticket_resolution (code, name, outcome, sort_order, created_by) VALUES ($1, $2, $3, $4, $5)`,
				code, x.Name, x.Outcome, (i+1)*10, systemUser); err != nil {
				return err
			}
		}
	}
	ok, err := empty("ticket_team")
	if err != nil || !ok {
		return err
	}
	var top []string
	if err := db.Q(ctx).QueryRow(ctx, `SELECT coalesce(array_agg(code ORDER BY sort_order), '{}') FROM pm.ticket_category
		WHERE parent_code IS NULL AND is_active AND NOT is_deleted`).Scan(&top); err != nil || len(top) == 0 {
		return err
	}
	code, err := codes.Next(ctx, "ticket_team")
	if err != nil {
		return err
	}
	_, err = db.Q(ctx).Exec(ctx, `INSERT INTO pm.ticket_team (code, name, description, category_codes, central, created_by) VALUES ($1, $2, $3, $4, true, $5)`,
		code, TicketCentralTeam, "Tim pusat bawaan: menangani semua kategori di setiap lokasi yang belum punya tim. Tambahkan anggotanya.", top, systemUser)
	return err
}
