package phone

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/outbox"
)

// Rekonsiliasi PBX (concept §13.C stage 1, Tahap 6): the telephone system's own list of extensions, from its export,
// compared with the register. Works with any PBX brand that exports a list (CSV or Excel), without an integration.
// The file's columns are recognised by their heading: the number (Nomor, Ekstensi, Extension, Ext, Number), and
// optionally the name in the PBX (Nama, Name, Caller ID, Display), the device (Perangkat, Device, Model, MAC) and the
// registration status (Status, Registrasi, Registration: registered/unregistered, online/offline, ya/tidak).
//
//	POST /pm/phone-pbx/{system}?name=<file name>   the file as the body (central administrators: pm.phoneSystem update)
//	GET  /pm/phone-pbx/{system}                    the latest file and the differences today (pm.phoneExtension read)
//
// Differences (live: fixing the register clears them; also review items pbx_missing and pbx_unknown):
//
//	missing  an active extension of the register the PBX does not have
//	unknown  a number of the PBX the register does not have (or has only as inactive)
//	spare    a spare extension of the register the PBX shows registered (in use?)
//	names    a number on both sides whose PBX name differs from what the register reaches (information only)

const (
	ParamPbxStatusDays   = "PHONE_PBX_STATUS_DAYS"
	DefaultPbxStatusDays = 7
	maxPbxFile           = 5 << 20
	maxPbxRows           = 20000
)

type PbxEntry struct {
	Number string  `json:"number"`
	Name   *string `json:"name"`
	Device *string `json:"device"`
	Status *string `json:"status"` // registered | unregistered
}

type PbxDiff struct {
	Number        string  `json:"number"`
	ExtensionCode *string `json:"extensionCode"`
	Register      *string `json:"register"` // what the register reaches (or its label)
	BuildingName  *string `json:"buildingName"`
	PbxName       *string `json:"pbxName"`
	Status        *string `json:"status"`
}

type PbxReport struct {
	SystemCode   string     `json:"systemCode"`
	SystemName   string     `json:"systemName"`
	FileName     *string    `json:"fileName"`
	UploadedAt   *time.Time `json:"uploadedAt"`
	UploadedName *string    `json:"uploadedName"`
	Rows         int        `json:"rows"`
	Matched      int        `json:"matched"`
	Missing      []PbxDiff  `json:"missing"`
	Unknown      []PbxDiff  `json:"unknown"`
	Spare        []PbxDiff  `json:"spare"`
	Names        []PbxDiff  `json:"names"`
}

var headings = map[string][]string{
	"number": {"nomor", "ekstensi", "extension", "ext", "number", "no", "nomor ekstensi", "extension number"},
	"name":   {"nama", "name", "caller id", "callerid", "display", "display name", "nama di pbx"},
	"device": {"perangkat", "device", "model", "mac", "user agent", "useragent"},
	"status": {"status", "registrasi", "registration", "registered", "state"},
}

// readTable reads the file (Excel when it is a zip, else CSV with comma or semicolon) as rows of cells.
func readTable(data []byte) ([][]string, error) {
	if bytes.HasPrefix(data, []byte("PK")) {
		f, err := excelize.OpenReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return f.GetRows(f.GetSheetName(0))
	}
	text := strings.TrimPrefix(string(data), "\uFEFF")
	first, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	if strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	return r.ReadAll()
}

func regStatus(s string) *string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "registered", "online", "ok", "ya", "yes", "up", "terdaftar", "reachable", "available":
		v := "registered"
		return &v
	case "unregistered", "offline", "tidak", "no", "down", "unreachable", "unavailable", "tidak terdaftar":
		v := "unregistered"
		return &v
	}
	return nil
}

// parsePbx turns the table into entries, or says what is wrong with the file.
func parsePbx(rows [][]string) ([]PbxEntry, error) {
	bad := func(msg string) error { return apperr.Validation([]apperr.Problem{{Field: "file", Message: msg}}) }
	if len(rows) < 2 {
		return nil, bad("File kosong: baris pertama judul kolom, lalu satu baris per ekstensi.")
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		h = strings.ToLower(strings.TrimSpace(h))
		for key, names := range headings {
			if _, seen := col[key]; !seen && contains(names, h) {
				col[key] = i
			}
		}
	}
	ni, ok := col["number"]
	if !ok {
		return nil, bad("Kolom nomor tidak ditemukan: beri judul Nomor, Ekstensi, Extension, atau Number.")
	}
	cell := func(r []string, key string) *string {
		i, ok := col[key]
		if !ok || i >= len(r) {
			return nil
		}
		v := strings.TrimSpace(r[i])
		if v == "" {
			return nil
		}
		return &v
	}
	seen := map[string]int{}
	var out []PbxEntry
	for line, r := range rows[1:] {
		if ni >= len(r) || strings.TrimSpace(r[ni]) == "" {
			continue
		}
		n := strings.TrimSpace(r[ni])
		if !digits.MatchString(n) || len(n) > 8 {
			return nil, bad(fmt.Sprintf("Baris %d: nomor %q bukan nomor ekstensi (angka, paling banyak 8 digit).", line+2, n))
		}
		if prev, dup := seen[n]; dup {
			return nil, bad(fmt.Sprintf("Baris %d: nomor %s sudah ada di baris %d.", line+2, n, prev))
		}
		seen[n] = line + 2
		e := PbxEntry{Number: n, Name: cell(r, "name"), Device: cell(r, "device")}
		if s := cell(r, "status"); s != nil {
			e.Status = regStatus(*s)
		}
		if e.Name != nil && len([]rune(*e.Name)) > 150 {
			e.Name = ptr(string([]rune(*e.Name)[:150]))
		}
		if e.Device != nil && len([]rune(*e.Device)) > 100 {
			e.Device = ptr(string([]rune(*e.Device)[:100]))
		}
		out = append(out, e)
	}
	if len(out) == 0 {
		return nil, bad("Tidak ada nomor ekstensi di file.")
	}
	if len(out) > maxPbxRows {
		return nil, bad(fmt.Sprintf("Paling banyak %d baris.", maxPbxRows))
	}
	return out, nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func systemByCode(ctx context.Context, db *database.DB, code string) (id, name string, err error) {
	err = db.Q(ctx).QueryRow(ctx, `SELECT id::text, name FROM pm.phone_system WHERE lower(code) = lower($1) AND NOT is_deleted`, code).Scan(&id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", apperr.NotFound()
	}
	return id, name, err
}

func pbxReport(ctx context.Context, db *database.DB, code string) (PbxReport, error) {
	id, name, err := systemByCode(ctx, db, code)
	rep := PbxReport{SystemCode: strings.ToUpper(code), SystemName: name, Missing: []PbxDiff{}, Unknown: []PbxDiff{}, Spare: []PbxDiff{}, Names: []PbxDiff{}}
	if err != nil {
		return rep, err
	}
	var upload *string
	err = db.Q(ctx).QueryRow(ctx, `SELECT u.id::text, u.file_name, u.uploaded_at, u.uploaded_name, u.row_count FROM pm.phone_pbx_upload u
		WHERE u.phone_system_id = $1 ORDER BY u.uploaded_at DESC LIMIT 1`, id).Scan(&upload, &rep.FileName, &rep.UploadedAt, &rep.UploadedName, &rep.Rows)
	if errors.Is(err, pgx.ErrNoRows) {
		return rep, nil
	}
	if err != nil {
		return rep, err
	}
	t := rep.UploadedAt.UTC()
	rep.UploadedAt = &t
	m, err := loadModel(ctx, db)
	if err != nil {
		return rep, err
	}
	entries := map[string]PbxEntry{}
	err = queryEach(ctx, db, `SELECT number, pbx_name, device, reg_status FROM pm.phone_pbx_entry WHERE upload_id = $1`, func(r pgx.Rows) error {
		var e PbxEntry
		if err := r.Scan(&e.Number, &e.Name, &e.Device, &e.Status); err != nil {
			return err
		}
		entries[e.Number] = e
		return nil
	}, *upload)
	if err != nil {
		return rep, err
	}
	// The register's extensions of this system, any status but deleted.
	type regExt struct {
		code, label, building, status string
	}
	reg := map[string]regExt{}
	err = queryEach(ctx, db, `SELECT x.code, x.number, x.name, b.name, x.line_status FROM pm.phone_extension x JOIN pm.building b ON b.id = x.building_id
		WHERE NOT x.is_deleted AND `+strings.ReplaceAll(effectiveSystem, "e.building_id", "x.building_id")+` = $1::uuid`, func(r pgx.Rows) error {
		var e regExt
		var number string
		if err := r.Scan(&e.code, &number, &e.label, &e.building, &e.status); err != nil {
			return err
		}
		if prev, ok := reg[number]; ok && prev.status != "inactive" {
			return nil
		}
		reg[number] = e
		return nil
	}, id)
	if err != nil {
		return rep, err
	}
	reaches := map[string]string{} // code → what the directory names it after
	for _, x := range m.exts {
		if hs := x.shownHolders(); len(hs) > 0 {
			reaches[x.Code] = hs[0].Person.Name
		} else if x.Service != nil {
			reaches[x.Code] = x.Service.Name
		} else if x.Unit != nil {
			reaches[x.Code] = x.Unit.Name
		} else if x.Place != nil {
			reaches[x.Code] = x.Place.Name
		}
	}
	diff := func(n string, e PbxEntry, r *regExt) PbxDiff {
		d := PbxDiff{Number: n, PbxName: e.Name, Status: e.Status}
		if r != nil {
			label := r.label
			if v, ok := reaches[r.code]; ok {
				label = v
			}
			d.ExtensionCode, d.Register, d.BuildingName = &r.code, &label, &r.building
		}
		return d
	}
	for n, r := range reg {
		r := r
		e, inPbx := entries[n]
		switch {
		case r.status == "active" && !inPbx:
			rep.Missing = append(rep.Missing, diff(n, e, &r))
		case r.status == "spare" && inPbx && e.Status != nil && *e.Status == "registered":
			rep.Spare = append(rep.Spare, diff(n, e, &r))
		}
		if inPbx && r.status != "inactive" {
			rep.Matched++
			if e.Name != nil && !nameLike(*e.Name, reaches[r.code], r.label) {
				rep.Names = append(rep.Names, diff(n, e, &r))
			}
		}
	}
	for n, e := range entries {
		if r, ok := reg[n]; !ok || r.status == "inactive" {
			rep.Unknown = append(rep.Unknown, diff(n, e, nil))
		}
	}
	for _, l := range [][]PbxDiff{rep.Missing, rep.Unknown, rep.Spare, rep.Names} {
		sort.Slice(l, func(i, j int) bool { return l[i].Number < l[j].Number })
	}
	return rep, nil
}

// nameLike reports whether the PBX name and the register agree loosely: one contains a word of the other.
func nameLike(pbx string, names ...string) bool {
	p := norm(pbx)
	for _, n := range names {
		for _, w := range norm(n) {
			for _, x := range p {
				if len(w) >= 3 && (w == x || strings.HasPrefix(x, w) || strings.HasPrefix(w, x) && len(x) >= 3) {
					return true
				}
			}
		}
	}
	return len(p) == 0
}

func PbxRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("POST /pm/phone-pbx/{system}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		u, err := access.Require(r.Context(), "pm.phoneSystem", "update")
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, maxPbxFile+1))
		if err != nil {
			return err
		}
		if len(data) > maxPbxFile {
			return apperr.Validation([]apperr.Problem{{Field: "file", Message: "File paling besar 5 MB."}})
		}
		rows, err := readTable(data)
		if err != nil {
			return apperr.Validation([]apperr.Problem{{Field: "file", Message: "File tidak terbaca: unggah CSV (koma atau titik koma) atau Excel .xlsx."}})
		}
		entries, err := parsePbx(rows)
		if err != nil {
			return err
		}
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" {
			name = "ekspor-pbx"
		}
		if len([]rune(name)) > 200 {
			name = string([]rune(name)[:200])
		}
		sysID, _, err := systemByCode(r.Context(), db, r.PathValue("system"))
		if err != nil {
			return err
		}
		err = db.InTx(r.Context(), func(ctx context.Context) error {
			var id string
			if err := db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.phone_pbx_upload (phone_system_id, file_name, row_count, uploaded_by, uploaded_name)
				VALUES ($1, $2, $3, $4, nullif($5, '')) RETURNING id::text`, sysID, name, len(entries), u.ID, u.Username).Scan(&id); err != nil {
				return err
			}
			nums, names, devices, states := make([]string, len(entries)), make([]*string, len(entries)), make([]*string, len(entries)), make([]*string, len(entries))
			for i, e := range entries {
				nums[i], names[i], devices[i], states[i] = e.Number, e.Name, e.Device, e.Status
			}
			if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.phone_pbx_entry (upload_id, number, pbx_name, device, reg_status)
				SELECT $1::uuid, n, nm, dv, st FROM unnest($2::varchar[], $3::varchar[], $4::varchar[], $5::varchar[]) AS t(n, nm, dv, st)`,
				id, nums, names, devices, states); err != nil {
				return err
			}
			// Keep the last 10 files of a system.
			if _, err := db.Q(ctx).Exec(ctx, `DELETE FROM pm.phone_pbx_upload WHERE phone_system_id = $1 AND id NOT IN
				(SELECT id FROM pm.phone_pbx_upload WHERE phone_system_id = $1 ORDER BY uploaded_at DESC LIMIT 10)`, sysID); err != nil {
				return err
			}
			return outbox.Writer{DB: db}.Write(ctx, outbox.Event{AggregateType: "phone_system", AggregateID: sysID, AggregateCode: strings.ToUpper(r.PathValue("system")),
				Type: "pm.phone_pbx.uploaded", Payload: map[string]any{"file": name, "rows": len(entries)}, ActorID: u.ID})
		})
		if err != nil {
			return err
		}
		rep, err := pbxReport(r.Context(), db, r.PathValue("system"))
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusCreated, rep)
	}))
	mux.Handle("GET /pm/phone-pbx/{system}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := access.Require(r.Context(), "pm.phoneExtension", "read"); err != nil {
			return err
		}
		rep, err := pbxReport(r.Context(), db, r.PathValue("system"))
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, rep)
	}))
}
