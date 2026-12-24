// Package ticketsupport holds the masters of Ticket Support (requirements 2026-12-23, decisions T1, T9 and T18):
// "Kategori Tiket" (menu pm.ticketCategory), what a ticket is about, in two levels, with "Aplikasi ALIR" carrying a
// subcategory per ALIR module; "Prioritas & SLA" (pm.ticketPriority), the targets of each priority and the
// impact × urgency matrix that picks one; "Tim Penanganan" (pm.ticketTeam), the agents who work a set of categories
// at a set of work locations, one central team per category for every location without a team; and "Kode
// Penyelesaian" (pm.ticketResolution), how a ticket ended. The tickets live in ALIR_TICKETSUPPORT_SERVICE, which reads
// these at GET /pm/ticket-categories, /pm/ticket-priorities, /pm/ticket-teams and /pm/ticket-resolutions.
package ticketsupport

import "strings"

// Kinds of category: incident (something broke), request (something is asked for), question.
var Kinds = []string{"incident", "request", "question"}

var KindLabels = map[string]string{"incident": "Gangguan", "request": "Permintaan", "question": "Pertanyaan"}

// Approvals of a request: none, the reporter's supervisor, or the team's coordinator approves before work starts.
var Approvals = []string{"none", "supervisor", "coordinator"}

var ApprovalLabels = map[string]string{"none": "Tanpa persetujuan", "supervisor": "Atasan pelapor", "coordinator": "Koordinator tim"}

// Modules a category may be about (T1: every ALIR module): the Beranda application ids of the modules in use, and
// the company calendar.
var Modules = []string{"authentication", "portal-master", "employee-self-service", "employee-management", "accounting", "analytic",
	"freight-forwarding", "e-knowledge", "meeting-room", "phone-extension", "e-archive", "calendar", "visitor", "ticket-support", "project"}

var ModuleLabels = map[string]string{"authentication": "Authentication", "portal-master": "Portal Master Data",
	"employee-self-service": "Employee Self Service", "employee-management": "Employee Management", "accounting": "Akunting & Finance",
	"analytic": "Analytic", "freight-forwarding": "Freight Forwarding", "e-knowledge": "e-Knowledge", "meeting-room": "Meeting Room",
	"phone-extension": "Phone Extension", "e-archive": "e-Arsip", "calendar": "Kalender Perusahaan", "visitor": "Buku Tamu",
	"ticket-support": "Ticket Support", "project": "Project Management"}

// Impacts and urgencies of the priority matrix; a cell is "<impact>:<urgency>".
var (
	Impacts           = []string{"person", "unit", "company"}
	Urgencies         = []string{"low", "medium", "high"}
	ImpactLabels      = map[string]string{"person": "Satu orang", "unit": "Satu unit atau gedung", "company": "Seluruh perusahaan"}
	UrgencyLabels     = map[string]string{"low": "Rendah", "medium": "Sedang", "high": "Tinggi"}
	Cells, CellLabels = cells()
)

func cells() ([]string, map[string]string) {
	var out []string
	labels := map[string]string{}
	for _, i := range Impacts {
		for _, u := range Urgencies {
			c := i + ":" + u
			out = append(out, c)
			labels[c] = ImpactLabels[i] + " / " + UrgencyLabels[u]
		}
	}
	return out, labels
}

// Outcomes of a resolution code, for the root-cause report.
var Outcomes = []string{"resolved", "workaround", "answered", "not_reproducible", "duplicate", "rejected"}

var OutcomeLabels = map[string]string{"resolved": "Terselesaikan", "workaround": "Solusi sementara", "answered": "Terjawab",
	"not_reproducible": "Tidak dapat direproduksi", "duplicate": "Duplikat", "rejected": "Ditolak"}

const (
	MaxMinutes = 43200 // the longest target: 30 days around the clock
	MaxScope   = 50    // categories or locations of one team
	MaxMembers = 50
	MaxSort    = 9999
)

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

func lower(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = strings.ToLower(x)
	}
	return out
}

func containsFold(xs []string, s string) bool {
	for _, x := range xs {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
