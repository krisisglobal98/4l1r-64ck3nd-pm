package phone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Nomor Ekstensi (menu pm.phoneExtension): one extension at a place (building, floor, room) and whom it reaches:
// employees (holders, one extension per person marked primary), a unit, a Kontak Layanan, a meeting room or a
// reception post. Unique per telephone system; a number given up (inactive or deleted) waits
// PHONE_REUSE_COOLDOWN_DAYS before another extension takes it. Every change is kept in pm.phone_extension_event.

// Line statuses: in use, installed but unused, or given up.
var LineStatuses = []string{"active", "spare", "inactive"}

var LineStatusLabels = map[string]string{"active": "Aktif", "spare": "Cadangan", "inactive": "Nonaktif"}

// MaxHolders is the most employees one extension reaches.
const MaxHolders = 30

var digits = regexp.MustCompile(`^[0-9]+$`)

// reportRef is the number of a correction report (ALIR_PHONE_SERVICE, LPT-2026-00012) at the start of a change reason.
var reportRef = regexp.MustCompile(`(?i)^\s*LPT-\d{4}-\d+`)

type Holder struct {
	EmployeeCode string `json:"employeeCode"`
	EmployeeName string `json:"employeeName"` // read only
	Primary      bool   `json:"primary"`
}

type Extension struct {
	record.Base
	Number             string   `json:"number"`
	BuildingCode       string   `json:"buildingCode"`
	BuildingName       string   `json:"buildingName"` // read only
	Floor              *string  `json:"floor"`
	Room               *string  `json:"room"`
	LineStatus         string   `json:"lineStatus"`
	StatusSince        string   `json:"statusSince"` // read only: when the status last changed (YYYY-MM-DD)
	Shared             bool     `json:"shared"`
	PhoneSystemCode    *string  `json:"phoneSystemCode"` // read only: the system serving the building
	PhoneSystemName    *string  `json:"phoneSystemName"`
	Holders            []Holder `json:"holders"`
	OrgUnitCode        *string  `json:"orgUnitCode"`
	OrgUnitName        *string  `json:"orgUnitName"` // read only
	ServiceContactCode *string  `json:"serviceContactCode"`
	ServiceContactName *string  `json:"serviceContactName"` // read only
	MeetingRoomCode    *string  `json:"meetingRoomCode"`
	MeetingRoomName    *string  `json:"meetingRoomName"` // read only
	ReceptionPostCode  *string  `json:"receptionPostCode"`
	ReceptionPostName  *string  `json:"receptionPostName"` // read only
	buildingID         string
	holderIDs          []string
	refIDs             [4]*string // unit, service contact, meeting room, reception post
}

type holderIn struct {
	Code, ID, Name string
	Primary        bool
}

type ExtensionInput struct {
	record.Input
	AutoName     bool
	Number       string
	BuildingCode string
	BuildingID   string
	Floor        *string
	Room         *string
	LineStatus   string
	Shared       bool
	Holders      []holderIn
	Refs         [4]*string // codes: unit, service contact, meeting room, reception post
	RefIDs       [4]*string
	ChangeReason *string
}

// targets are the relations an extension may point to besides its holders, in the order of Refs.
var targets = [4]struct{ key, table, label string }{
	{"orgUnitCode", "org_unit", "Unit"},
	{"serviceContactCode", "service_contact", "Kontak layanan"},
	{"meetingRoomCode", "meeting_room", "Ruang rapat"},
	{"receptionPostCode", "reception_post", "Pos penerimaan"},
}

func ParseExtension(v record.Values) (ExtensionInput, record.Problems) {
	var p record.Problems
	v, auto := autoName(v)
	in := ExtensionInput{Input: record.ParseInput(v, &p), AutoName: auto}
	in.Number = record.RequiredText(v, "number", "Nomor ekstensi", 8, &p)
	if in.Number != "" && !p.Has("number") && !digits.MatchString(in.Number) {
		p.Add("number", "Nomor ekstensi hanya berisi angka, mis. 2314.")
	}
	in.BuildingCode = record.RequiredText(v, "buildingCode", "Gedung", record.MaxCode, &p)
	in.Floor = record.OptionalText(v, "floor", "Lantai", 20, &p)
	in.Room = record.OptionalText(v, "room", "Ruangan", 60, &p)
	in.LineStatus = record.ChoiceOr(v, "lineStatus", "Status ekstensi", LineStatuses, "active", &p)
	in.Shared = record.Bool(v, "shared", "Ekstensi bersama", false, &p)
	for i, r := range record.Rows(v, "holders", "Pemegang", MaxHolders, &p) {
		var q record.Problems
		h := holderIn{Code: record.RequiredText(r, "employeeCode", "Karyawan", record.MaxCode, &q), Primary: record.Bool(r, "primary", "Ekstensi utama", false, &q)}
		record.AddRow(&p, "holders", "Pemegang", i, q)
		in.Holders = append(in.Holders, h)
	}
	n := 0
	for i, t := range targets {
		in.Refs[i] = record.OptionalText(v, t.key, t.label, record.MaxCode, &p)
		if in.Refs[i] != nil {
			n++
		}
	}
	in.ChangeReason = record.OptionalText(v, "changeReason", "Alasan perubahan", 500, &p)
	switch {
	case in.LineStatus != "active" && (len(in.Holders) > 0 || n > 0):
		p.Add("lineStatus", "Ekstensi cadangan atau nonaktif tidak menjangkau siapa pun; lepaskan pemegang dan tujuannya lebih dulu.")
	case !in.Shared && (len(in.Holders) > 1 || len(in.Holders)+n > 1):
		p.Add("shared", "Ekstensi ini menjangkau lebih dari satu orang atau tujuan; tandai sebagai ekstensi bersama.")
	}
	return in, p
}

func extensionValues(x Extension) record.Values {
	v := record.ValuesOf(x.Base)
	holders := make([]any, len(x.Holders))
	for i, h := range x.Holders {
		holders[i] = map[string]any{"employeeCode": h.EmployeeCode, "primary": h.Primary}
	}
	v["number"], v["buildingCode"], v["floor"], v["room"] = x.Number, x.BuildingCode, record.Opt(x.Floor), record.Opt(x.Room)
	v["lineStatus"], v["shared"], v["holders"] = x.LineStatus, x.Shared, holders
	v["orgUnitCode"], v["serviceContactCode"] = record.Opt(x.OrgUnitCode), record.Opt(x.ServiceContactCode)
	v["meetingRoomCode"], v["receptionPostCode"] = record.Opt(x.MeetingRoomCode), record.Opt(x.ReceptionPostCode)
	return v
}

func NewExtensions(db *database.DB) *master.Service[Extension, ExtensionInput] {
	return &master.Service[Extension, ExtensionInput]{
		Spec: master.Spec[Extension, ExtensionInput]{
			Menu: "pm.phoneExtension", Table: "phone_extension", Noun: "Ekstensi", Import: extensionImport(db), Serialize: true,
			Base: func(x *Extension) *record.Base { return &x.Base }, Values: extensionValues, Parse: ParseExtension,
			SetCode: func(in *ExtensionInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *ExtensionInput, stored *Extension, p record.Problems) (record.Problems, error) {
				if stored != nil {
					if err := mayManage(ctx, db, &stored.buildingID); err != nil {
						return p, err
					}
				}
				p, err := checkExtension(ctx, db, in, stored, p)
				if err != nil || in.BuildingID == "" {
					return p, err
				}
				return p, mayManage(ctx, db, &in.BuildingID)
			},
			BeforeDelete: func(ctx context.Context, stored Extension) error {
				return mayManage(ctx, db, &stored.buildingID)
			},
		},
		Repo: extensionRepo{db}, DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func checkExtension(ctx context.Context, db *database.DB, in *ExtensionInput, stored *Extension, p record.Problems) (record.Problems, error) {
	self := ""
	var keptBuilding *string
	var keptHolders []string
	var keptRefs [4]*string
	if stored != nil {
		self, keptBuilding, keptHolders, keptRefs = stored.ID, &stored.buildingID, stored.holderIDs, stored.refIDs
	}
	var code *string
	if in.BuildingCode != "" {
		code = &in.BuildingCode
	}
	b, err := refs.Pick(ctx, db, "building", "buildingCode", "Gedung", code, keptBuilding, &p)
	if err != nil {
		return p, err
	}
	for i := range in.Holders {
		h := &in.Holders[i]
		if h.Code == "" {
			continue
		}
		var keep *string
		if r, err := refs.Lookup(ctx, db, "employee", h.Code); err == nil && slices.Contains(keptHolders, r.ID) {
			keep = &r.ID
		}
		field := record.RowField("holders", i, "employeeCode")
		e, err := refs.Pick(ctx, db, "employee", field, "Karyawan", &h.Code, keep, &p)
		if err != nil {
			return p, err
		}
		if e == nil {
			continue
		}
		for j := 0; j < i; j++ {
			if in.Holders[j].ID == e.ID {
				p.Add(field, fmt.Sprintf("Pemegang baris %d sama dengan baris %d.", i+1, j+1))
			}
		}
		h.ID, h.Name = e.ID, e.Name
	}
	refBuildings := [4]*string{}
	for i, t := range targets {
		if in.Refs[i] == nil {
			continue
		}
		r, err := refs.Pick(ctx, db, t.table, t.key, t.label, in.Refs[i], keptRefs[i], &p)
		if err != nil {
			return p, err
		}
		if r == nil {
			continue
		}
		in.RefIDs[i] = &r.ID
		if i > 0 { // service contacts, rooms and posts belong to a building
			var bid *string
			if err := db.Q(ctx).QueryRow(ctx, `SELECT building_id::text FROM pm.`+t.table+` WHERE id = $1`, r.ID).Scan(&bid); err != nil {
				return p, err
			}
			refBuildings[i] = bid
		}
	}
	if b == nil {
		return p, nil
	}
	in.BuildingID = b.ID
	for i, t := range targets {
		if bid := refBuildings[i]; bid != nil && *bid != b.ID {
			p.Add(t.key, fmt.Sprintf("%s ini ada di gedung lain; ekstensinya harus di gedung yang sama (%s).", t.label, b.Name))
		}
	}
	if in.Floor != nil && !p.Has("floor") {
		var floors *int16
		if err := db.Q(ctx).QueryRow(ctx, `SELECT floors FROM pm.building WHERE id = $1`, b.ID).Scan(&floors); err != nil {
			return p, err
		}
		if n, err := strconv.Atoi(*in.Floor); err == nil && floors != nil && (n < 0 || n > int(*floors)) {
			p.Add("floor", fmt.Sprintf("Gedung %s hanya %d lantai.", b.Name, *floors))
		}
	}
	sys, err := systemOf(ctx, db, b.ID)
	if err != nil {
		return p, err
	}
	if in.Number != "" && !p.Has("number") {
		if l := len(in.Number); l < sys.Min || l > sys.Max {
			span := fmt.Sprintf("%d–%d digit", sys.Min, sys.Max)
			if sys.Min == sys.Max {
				span = fmt.Sprintf("%d digit", sys.Min)
			}
			p.Add("number", fmt.Sprintf("Nomor ekstensi di %s %s.", strings.TrimSpace(sys.Name+" (gedung "+b.Name+")"), span))
		} else if len(sys.Prefixes) > 0 && !slices.ContainsFunc(sys.Prefixes, func(x string) bool { return strings.HasPrefix(in.Number, x) }) {
			p.Add("number", fmt.Sprintf("Nomor ekstensi di %s diawali %s.", sys.Name, strings.Join(sys.Prefixes, " atau ")))
		} else if in.LineStatus != "inactive" {
			if msg, err := numberTaken(ctx, db, in.Number, self, sys); err != nil {
				return p, err
			} else if msg != "" {
				p.Add("number", msg)
			}
		}
	}
	for i := range in.Holders {
		h := &in.Holders[i]
		if h.ID == "" {
			continue
		}
		var other, otherNumber string
		err := db.Q(ctx).QueryRow(ctx, `SELECT e.code, e.number FROM pm.phone_extension_holder x JOIN pm.phone_extension e ON e.id = x.phone_extension_id
			WHERE x.employee_id = $1 AND x.is_primary AND NOT e.is_deleted AND e.id::text <> $2 LIMIT 1`, h.ID, self).Scan(&other, &otherNumber)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			h.Primary = true // a person's only extension, or the first, is the one the directory shows
		case err != nil:
			return p, err
		case h.Primary:
			p.Add(record.RowField("holders", i, "primary"), fmt.Sprintf("%s sudah punya ekstensi utama %s (%s); lepaskan tanda utama di sana lebih dulu.", h.Name, otherNumber, other))
		}
	}
	if in.AutoName {
		in.Name = clip(fmt.Sprintf("Ext %s · %s", in.Number, b.Name))
	}
	return p, nil
}

// numberTaken says why number cannot be used in system sys ("" when it can): another live extension has it, or one
// gave it up less than the cooldown ago.
func numberTaken(ctx context.Context, db *database.DB, number, self string, sys system) (string, error) {
	days, err := intParam(ctx, db, ParamCooldown, DefaultCooldown)
	if err != nil {
		return "", err
	}
	var code, status string
	var deleted bool
	var free *string
	err = db.Q(ctx).QueryRow(ctx, `SELECT e.code, e.line_status, e.is_deleted,
		CASE WHEN e.is_deleted THEN to_char((e.deleted_at AT TIME ZONE 'UTC')::date + $4::int, 'YYYY-MM-DD')
		     WHEN e.line_status = 'inactive' THEN to_char(e.status_since + $4::int, 'YYYY-MM-DD') END
		FROM pm.phone_extension e
		WHERE e.number = $1 AND e.id::text <> $2 AND `+effectiveSystem+`::text = $3
		  AND ((NOT e.is_deleted AND e.line_status <> 'inactive')
		    OR (NOT e.is_deleted AND e.line_status = 'inactive' AND e.status_since + $4::int > current_date)
		    OR (e.is_deleted AND e.deleted_at + make_interval(days => $4::int) > now()))
		ORDER BY e.is_deleted, e.line_status = 'inactive' LIMIT 1`, number, self, sys.ID, days).Scan(&code, &status, &deleted, &free)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", nil
	case err != nil:
		return "", err
	case !deleted && status != "inactive":
		return fmt.Sprintf("Nomor %s sudah dipakai %s di %s. Bila memang dipakai bersama, tambahkan pemegangnya di ekstensi itu.", number, code, sys.Name), nil
	}
	when := ""
	if free != nil {
		when = " mulai " + longDate(*free)
	}
	return fmt.Sprintf("Nomor %s baru dilepas (%s) dan bisa dipakai lagi%s, agar penelepon lama tidak tersambung ke orang yang salah.", number, code, when), nil
}

type extensionRepo struct{ db *database.DB }

var extensionSel = `SELECT ` + record.ColumnsAs("x") + `, x.number, x.building_id, b.code, b.name, x.floor, x.room, x.line_status,
	to_char(x.status_since, 'YYYY-MM-DD'), x.shared, s.code, s.name,
	coalesce((SELECT json_agg(json_build_object('employeeCode', e.code, 'employeeName', e.name, 'primary', h.is_primary) ORDER BY h.seq)
		FROM pm.phone_extension_holder h JOIN pm.employee e ON e.id = h.employee_id WHERE h.phone_extension_id = x.id), '[]'),
	coalesce((SELECT array_agg(h.employee_id::text ORDER BY h.seq) FROM pm.phone_extension_holder h WHERE h.phone_extension_id = x.id), '{}'),
	u.code, u.name, x.org_unit_id::text, c.code, c.name, x.service_contact_id::text, m.code, m.name, x.meeting_room_id::text,
	r.code, r.name, x.reception_post_id::text
	FROM pm.phone_extension x JOIN pm.building b ON b.id = x.building_id
	LEFT JOIN pm.phone_system s ON s.id = (SELECT ` + strings.ReplaceAll(effectiveSystem, "e.building_id", "x.building_id") + `)
	LEFT JOIN pm.org_unit u ON u.id = x.org_unit_id LEFT JOIN pm.service_contact c ON c.id = x.service_contact_id
	LEFT JOIN pm.meeting_room m ON m.id = x.meeting_room_id LEFT JOIN pm.reception_post r ON r.id = x.reception_post_id`

func scanExtension(row pgx.Row) (Extension, error) {
	var x Extension
	if err := x.Scan(row, &x.Number, &x.buildingID, &x.BuildingCode, &x.BuildingName, &x.Floor, &x.Room, &x.LineStatus, &x.StatusSince,
		&x.Shared, &x.PhoneSystemCode, &x.PhoneSystemName, &x.Holders, &x.holderIDs, &x.OrgUnitCode, &x.OrgUnitName, &x.refIDs[0],
		&x.ServiceContactCode, &x.ServiceContactName, &x.refIDs[1], &x.MeetingRoomCode, &x.MeetingRoomName, &x.refIDs[2],
		&x.ReceptionPostCode, &x.ReceptionPostName, &x.refIDs[3]); err != nil {
		return x, err
	}
	return x, nil
}

func (r extensionRepo) List(ctx context.Context) ([]Extension, error) {
	return master.Rows(ctx, r.db, scanExtension, extensionSel+` WHERE NOT x.is_deleted ORDER BY lower(b.name), x.number`)
}

func (r extensionRepo) Get(ctx context.Context, code string, forUpdate bool) (Extension, error) {
	q := extensionSel + ` WHERE lower(x.code) = lower($1) AND NOT x.is_deleted`
	if forUpdate {
		q += ` FOR UPDATE OF x`
	}
	return master.One(ctx, r.db, scanExtension, q, code)
}

func (r extensionRepo) byID(ctx context.Context, id string) (Extension, error) {
	return master.One(ctx, r.db, scanExtension, extensionSel+` WHERE x.id = $1`, id)
}

func (r extensionRepo) saveHolders(ctx context.Context, id string, hs []holderIn) error {
	if _, err := r.db.Q(ctx).Exec(ctx, `DELETE FROM pm.phone_extension_holder WHERE phone_extension_id = $1`, id); err != nil {
		return err
	}
	// unit_ids: the holder's units now; a later transfer in Portal Master makes the extension "Perlu ditinjau" until
	// it is saved again (see review.go).
	for i, h := range hs {
		if _, err := r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.phone_extension_holder (phone_extension_id, employee_id, seq, is_primary, unit_ids)
			VALUES ($1, $2, $3, $4, ARRAY(SELECT DISTINCT p.org_unit_id FROM pm.position p WHERE NOT p.is_deleted AND p.is_active
				AND (p.holder_employee_id = $2 OR p.acting_employee_id = $2)))`,
			id, h.ID, i+1, h.Primary); err != nil {
			return err
		}
	}
	return nil
}

func (r extensionRepo) Insert(ctx context.Context, in ExtensionInput, actor string) (Extension, error) {
	var id string
	if err := r.db.Q(ctx).QueryRow(ctx, `INSERT INTO pm.phone_extension (code, name, description, is_active, valid_from, valid_to, created_by,
		number, building_id, floor, room, line_status, shared, org_unit_id, service_contact_id, meeting_room_id, reception_post_id)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) RETURNING id`,
		in.Code, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, actor, in.Number, in.BuildingID, in.Floor, in.Room, in.LineStatus,
		in.Shared, in.RefIDs[0], in.RefIDs[1], in.RefIDs[2], in.RefIDs[3]).Scan(&id); err != nil {
		return Extension{}, err
	}
	if err := r.saveHolders(ctx, id, in.Holders); err != nil {
		return Extension{}, err
	}
	x, err := r.byID(ctx, id)
	if err != nil {
		return x, err
	}
	return x, r.event(ctx, id, actor, "created", diff(nil, &x), in.ChangeReason)
}

func (r extensionRepo) Update(ctx context.Context, id string, in ExtensionInput, actor string) (Extension, error) {
	before, err := r.byID(ctx, id)
	if err != nil {
		return before, err
	}
	if err := master.Exec(ctx, r.db, `UPDATE pm.phone_extension SET name = $2, description = $3, is_active = $4, valid_from = $5::date, valid_to = $6::date,
		number = $7, building_id = $8, floor = $9, room = $10, line_status = $11::varchar, shared = $12, org_unit_id = $13, service_contact_id = $14,
		meeting_room_id = $15, reception_post_id = $16,
		status_since = CASE WHEN line_status = $11::varchar THEN status_since ELSE current_date END,
		updated_at = now(), updated_by = $17, version = version + 1 WHERE id = $1 AND NOT is_deleted`,
		id, in.Name, in.Description, in.Active, in.ValidFrom, in.ValidTo, in.Number, in.BuildingID, in.Floor, in.Room, in.LineStatus, in.Shared,
		in.RefIDs[0], in.RefIDs[1], in.RefIDs[2], in.RefIDs[3], actor); err != nil {
		return Extension{}, err
	}
	if err := r.saveHolders(ctx, id, in.Holders); err != nil {
		return Extension{}, err
	}
	x, err := r.byID(ctx, id)
	if err != nil {
		return x, err
	}
	if d := diff(&before, &x); len(d) > 0 {
		return x, r.event(ctx, id, actor, "updated", d, in.ChangeReason)
	}
	return x, nil
}

func (r extensionRepo) SoftDelete(ctx context.Context, id, actor string) error {
	if err := master.SoftDelete(ctx, r.db, "phone_extension", id, actor); err != nil {
		return err
	}
	return r.event(ctx, id, actor, "deleted", map[string][2]any{}, nil)
}

func (r extensionRepo) event(ctx context.Context, id, actor, kind string, changes map[string][2]any, reason *string) error {
	source := "manual"
	switch {
	case master.Importing(ctx):
		source = "excel"
	case reason != nil && reportRef.MatchString(*reason):
		source = "report" // a correction report of ALIR_PHONE_SERVICE (its number starts the reason)
	}
	body, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	var name *string
	if u, ok := access.UserFrom(ctx); ok && u.Username != "" {
		name = &u.Username
	}
	_, err = r.db.Q(ctx).Exec(ctx, `INSERT INTO pm.phone_extension_event (phone_extension_id, actor_id, actor_name, kind, source, changes, reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, actor, name, kind, source, body, reason)
	return err
}

// snapshot is an extension as its history shows it: readable values (names next to codes), keyed by form field.
func snapshot(x *Extension) map[string]any {
	named := func(code, name *string) any {
		if code == nil {
			return nil
		}
		if name == nil {
			return *code
		}
		return *name + " (" + *code + ")"
	}
	holders := make([]string, len(x.Holders))
	for i, h := range x.Holders {
		holders[i] = h.EmployeeName + " (" + h.EmployeeCode + ")"
		if h.Primary {
			holders[i] += " · utama"
		}
	}
	return map[string]any{
		"number": x.Number, "name": x.Name, "building": x.BuildingName + " (" + x.BuildingCode + ")", "floor": record.Opt(x.Floor),
		"room": record.Opt(x.Room), "lineStatus": LineStatusLabels[x.LineStatus], "shared": x.Shared, "active": x.Active,
		"holders": strings.Join(holders, ", "), "orgUnit": named(x.OrgUnitCode, x.OrgUnitName),
		"serviceContact": named(x.ServiceContactCode, x.ServiceContactName), "meetingRoom": named(x.MeetingRoomCode, x.MeetingRoomName),
		"receptionPost": named(x.ReceptionPostCode, x.ReceptionPostName), "description": record.Opt(x.Description),
	}
}

// diff is field → [before, after] of what differs (before nil: every filled field of a new extension).
func diff(before, after *Extension) map[string][2]any {
	out := map[string][2]any{}
	a := snapshot(after)
	var b map[string]any
	if before != nil {
		b = snapshot(before)
	}
	for k, v := range a {
		var old any
		if b != nil {
			old = b[k]
		}
		if fmt.Sprint(old) == fmt.Sprint(v) || before == nil && (v == nil || v == "" || v == false) {
			continue
		}
		out[k] = [2]any{old, v}
	}
	return out
}

// Event is one change in an extension's history.
type Event struct {
	At        time.Time         `json:"at"`
	ActorID   string            `json:"actorId"`
	ActorName *string           `json:"actorName"`
	Kind      string            `json:"kind"`
	Source    string            `json:"source"`
	Changes   map[string][2]any `json:"changes"`
	Reason    *string           `json:"reason"`
}

// HistoryRoutes serves the history of one extension to whoever may read the master:
//
//	GET /pm/phone-extensions/{code}/history   newest first: [{at, actorId, actorName, kind, source, changes{field: [before, after]}, reason}]
func HistoryRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/phone-extensions/{code}/history", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := access.Require(r.Context(), "pm.phoneExtension", "read"); err != nil {
			return err
		}
		code := r.PathValue("code")
		if !record.LookupKey(code) {
			return apperr.NotFound()
		}
		var id string
		err := db.Q(r.Context()).QueryRow(r.Context(), `SELECT id FROM pm.phone_extension WHERE lower(code) = lower($1) ORDER BY is_deleted LIMIT 1`, code).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		rows, err := db.Q(r.Context()).Query(r.Context(), `SELECT at, actor_id::text, actor_name, kind, source, changes, reason FROM pm.phone_extension_event
			WHERE phone_extension_id = $1 ORDER BY at DESC, id DESC LIMIT 500`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []Event{}
		for rows.Next() {
			var e Event
			if err := rows.Scan(&e.At, &e.ActorID, &e.ActorName, &e.Kind, &e.Source, &e.Changes, &e.Reason); err != nil {
				return err
			}
			e.At = e.At.UTC()
			out = append(out, e)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}

// employeesCell reads several Karyawan in one cell (codes, NIK or names, separated by a comma, semicolon or line).
func employeesCell(db *database.DB) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, "employee", "Karyawan", "code", "nik", "name")
	return func(ctx context.Context, s string) (any, string, error) {
		out := []any{}
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			if strings.TrimSpace(part) == "" {
				continue
			}
			x, problem, err := one(ctx, strings.TrimSpace(part))
			if problem != "" || err != nil {
				return nil, problem, err
			}
			out = append(out, x)
		}
		return out, "", nil
	}
}

func extensionImport(db *database.DB) *master.Import {
	return &master.Import{
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MNE0001"),
			{Header: "Nomor Ekstensi", Key: "number", Required: true, Text: true, Hint: "Angka saja, panjangnya sesuai Sistem Telepon gedung itu. Tidak boleh sama dalam satu sistem.", Example: "2314", Width: 12},
			{Header: "Gedung", Key: "buildingCode", Required: true, Convert: master.Lookup(db, "building", "Gedung", "code", "name"), Hint: "Kode atau nama di Gedung & Kantor (sheet Gedung).", Example: "Kantor Pusat", Width: 20},
			{Header: "Lantai", Key: "floor", Text: true, Hint: "Opsional, maks. 20 karakter.", Example: "3", Width: 8},
			{Header: "Ruangan", Key: "room", Hint: "Opsional, maks. 60 karakter, mis. Ruang Pengadaan.", Example: "Ruang Pengadaan", Width: 18},
			{Header: "Status", Key: "lineStatus", Choices: master.Labels(LineStatuses, LineStatusLabels), Convert: master.ByLabel(LineStatusLabels), Hint: "Aktif, Cadangan (pesawat terpasang, belum dipakai), atau Nonaktif. Kosong berarti Aktif. Cadangan dan Nonaktif melepas semua pemegang dan tujuan.", Example: "Aktif", Width: 12},
			{Header: "Bersama", Key: "shared", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya bila menjangkau lebih dari satu orang, atau orang dan unit sekaligus. Kosong berarti Tidak.", Example: "Tidak", Width: 10},
			{Header: "Pemegang", Key: "holderCodes", Convert: employeesCell(db), Hint: "Kode, NIK, atau nama Karyawan, pisahkan dengan koma (sheet Karyawan). Mengganti seluruh pemegang.", Example: "MKY0001", Width: 30},
			{Header: "Ekstensi Utama Pemegang", Key: "holderPrimary", Choices: []string{"Ya", "Tidak"}, Convert: master.YesNo, Hint: "Ya: ekstensi yang ditampilkan lebih dulu untuk pemegangnya. Ekstensi pertama seseorang selalu menjadi utama.", Example: "Ya", Width: 14},
			{Header: "Unit", Key: "orgUnitCode", Convert: master.Lookup(db, "org_unit", "Unit", "code", "name"), Hint: "Opsional: unit yang dijangkau ekstensi ini (sheet Unit).", Example: "", Width: 22},
			{Header: "Kontak Layanan", Key: "serviceContactCode", Convert: master.Lookup(db, "service_contact", "Kontak layanan", "code", "name"), Hint: "Opsional: kode atau nama Kontak Layanan.", Example: "", Width: 18},
			{Header: "Ruang Rapat", Key: "meetingRoomCode", Convert: master.Lookup(db, "meeting_room", "Ruang rapat", "code", "name"), Hint: "Opsional: kode atau nama Ruang Rapat di gedung yang sama.", Example: "", Width: 18},
			{Header: "Pos Penerimaan", Key: "receptionPostCode", Convert: master.Lookup(db, "reception_post", "Pos penerimaan", "code", "name"), Hint: "Opsional: kode atau nama Pos Penerimaan di gedung yang sama.", Example: "", Width: 18},
			{Header: "Label", Key: "name", Hint: "Opsional, mis. Meja Kasie Pengadaan. Kosong berarti \"Ext <nomor> · <gedung>\".", Example: "", Width: 22},
			{Header: "Alasan Perubahan", Key: "changeReason", Hint: "Opsional, dicatat di riwayat ekstensi.", Example: "Migrasi daftar ekstensi lama", Width: 24},
		}, master.TailColumns()),
		Alias: map[string]string{"holders": "Pemegang", "holders.*.employeeCode": "Pemegang", "holders.*.primary": "Ekstensi Utama Pemegang"},
		Describe: func(cells map[string]string) string {
			return strings.TrimSpace("Ext " + cells["number"] + " " + cells["buildingCode"])
		},
		Assemble: func(v, stored record.Values) record.Values {
			codes, has := v["holderCodes"].([]any)
			primary, _ := v["holderPrimary"].(bool)
			delete(v, "holderCodes")
			delete(v, "holderPrimary")
			status, _ := v["lineStatus"].(string)
			switch {
			case has:
				rows := make([]any, len(codes))
				for i, c := range codes {
					rows[i] = map[string]any{"employeeCode": c, "primary": primary}
				}
				v["holders"] = rows
			case status == "spare" || status == "inactive":
				v["holders"] = []any{}
				for _, t := range targets {
					v[t.key] = nil
				}
			}
			return v
		},
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			b, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.building WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			e, err := master.ListRows(ctx, db, `SELECT code, nik, name FROM pm.employee WHERE is_active AND NOT is_deleted ORDER BY name`, 3)
			if err != nil {
				return nil, err
			}
			u, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.org_unit WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Gedung", Header: []string{"Kode", "Nama"}, Rows: b}, {Sheet: "Karyawan", Header: []string{"Kode", "NIK", "Nama"}, Rows: e},
				{Sheet: "Unit", Header: []string{"Kode", "Nama"}, Rows: u}}, nil
		},
	}
}
