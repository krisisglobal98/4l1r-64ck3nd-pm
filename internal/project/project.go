// Package project holds the masters of Project Management (requirements 2026-12-24, decisions P1–P10): "Status Tugas"
// (menu pm.projectStatus), the steps of a board, each in one of three categories; "Template Proyek"
// (pm.projectTemplate), what a new project starts with — its way of working (Kanban, Scrum, Bertahap), the board, the
// labels, the phases and the first work items; and "Jenis Proyek" (pm.projectType), the kind of project and the template
// offered for it. The projects live in ALIR_PROJECT_SERVICE, which reads these at GET /pm/project-types,
// /pm/project-statuses and /pm/project-templates. A project copies its template when it is made: changing these masters
// never changes a running project.
package project

import (
	"fmt"
	"strings"

	"alir.local/pm-service/internal/platform/record"
)

// Categories of a status: what progress and the reports across projects read.
var Categories = []string{"todo", "doing", "done"}

var CategoryLabels = map[string]string{"todo": "Belum mulai", "doing": "Dikerjakan", "done": "Selesai"}

// Methods are the ways of working of a project.
var Methods = []string{"kanban", "scrum", "phased"}

var MethodLabels = map[string]string{"kanban": "Kanban", "scrum": "Scrum", "phased": "Bertahap"}

// Kinds of a work item a template starts with (an epic and a subtask are made in the project).
var Kinds = []string{"task", "story", "bug"}

var KindLabels = map[string]string{"task": "Tugas", "story": "Story", "bug": "Bug"}

const (
	MaxStatuses = 12 // statuses on one board
	MaxLabels   = 20
	MaxLabel    = 40
	MaxPhases   = 30
	MaxDays     = 1000 // working days of one phase
	MaxTasks    = 100
	MaxTitle    = 200
	MaxColumn   = 60
	MaxWIP      = 999
	MaxSort     = 9999
)

// byOrder sorts the rows of table alias t: by their order, those without one (0) last — a new template without an order
// does not become the default.
func byOrder(t string) string {
	return t + "sort_order = 0, " + t + "sort_order, lower(" + t + "name)"
}

func sortOrder(v record.Values, p *record.Problems) int {
	n := intUpTo(v, "sortOrder", "Urutan tampil", 0, MaxSort, p)
	if n == nil {
		return 0
	}
	return *n
}

// intUpTo reads an optional whole number in [lo, hi].
func intUpTo(v record.Values, key, label string, lo, hi int, p *record.Problems) *int {
	n := record.OptionalInt(v, key, label, lo, p)
	if n != nil && *n > hi {
		p.Add(key, fmt.Sprintf("%s paling besar %d.", label, hi))
		return nil
	}
	return n
}

func optInt(n *int) any {
	if n == nil {
		return nil
	}
	return *n
}

// labelsOf reads the labels of a project from text, separated by a comma, semicolon or line; a label named twice is
// kept once.
func labelsOf(s string) ([]string, string) {
	out := []string{}
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
		part = strings.TrimSpace(part)
		switch {
		case part == "" || seen[strings.ToLower(part)]:
			continue
		case len([]rune(part)) > MaxLabel:
			return nil, fmt.Sprintf("Label \"%s\" terlalu panjang (paling banyak %d karakter).", part, MaxLabel)
		}
		seen[strings.ToLower(part)] = true
		out = append(out, part)
	}
	if len(out) > MaxLabels {
		return nil, fmt.Sprintf("Paling banyak %d label.", MaxLabels)
	}
	return out, ""
}
