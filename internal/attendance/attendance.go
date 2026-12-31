// Package attendance holds the masters of Absensi (concept 2026-12-30, decisions A1–A10): "Pola Jadwal" (menu
// pm.workPattern), a cycle of shifts and days off; "Kode Kehadiran" (pm.attendanceCode), what a day counts as; "Jenis Cuti
// dan Izin" (pm.leaveType), who may ask for which leave, for how long and with what; and "Aturan Lembur"
// (pm.overtimeRule), how the hours of an overtime count; and "Lokasi Absen" (pm.attendanceLocation), where attendance may be
// recorded with a phone. Shift Kerja is package workshift. Schedules, punches, balances and requests live in
// ALIR_ATTENDANCE_SERVICE, which reads these at GET /pm/work-shifts, /pm/work-patterns, /pm/attendance-codes, /pm/leave-types,
// /pm/overtime-rules and /pm/attendance-locations.
package attendance

import (
	"context"
	"fmt"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

const maxSort = 9999

// byOrder sorts the rows of table alias t: by their order, those without one (0) last.
func byOrder(t string) string {
	return t + "sort_order = 0, " + t + "sort_order, lower(" + t + "name)"
}

func sortColumn() master.ImportColumn {
	return master.ImportColumn{Header: "Urutan Tampil", Key: "sortOrder", Convert: master.Integer, Hint: "1 sampai 9999, kecil tampil lebih dulu. Kosong atau 0: tampil paling akhir.", Example: "10", Width: 12}
}

// intOr reads an optional whole number in [lo, hi]; blank is def.
func intOr(v record.Values, key, label string, def, lo, hi int, p *record.Problems) int {
	n := record.OptionalInt(v, key, label, lo, p)
	switch {
	case n == nil:
		return def
	case *n > hi:
		p.Add(key, fmt.Sprintf("%s paling besar %d.", label, hi))
		return def
	}
	return *n
}

func sortOrder(v record.Values, p *record.Problems) int {
	return intOr(v, "sortOrder", "Urutan tampil", 0, 0, maxSort, p)
}

// uniqueName refuses a name another live record of table has.
func uniqueName(ctx context.Context, db *database.DB, table, noun, name, self string, p record.Problems) (record.Problems, error) {
	if name == "" || p.Has("name") {
		return p, nil
	}
	other, err := refs.Duplicate(ctx, db, table, "name", name, self, true)
	if other != "" {
		p.Add("name", fmt.Sprintf("%s %s sudah ada.", noun, other))
	}
	return p, err
}
