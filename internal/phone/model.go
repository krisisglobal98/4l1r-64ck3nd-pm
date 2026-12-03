package phone

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/database"
)

// The directory (menu phone.directory) reads the register together with the masters it points to, all in this one
// database: people and their positions from Karyawan/Posisi, units from Unit Organisasi, places from Gedung, rooms
// and posts. Nothing is copied: a transfer, a new job title or a resignation shows on the next search.
//
// Who is listed (decision P2): every active Karyawan holding an active position (definitive or Plt), with or
// without an extension. Pengecualian Direktori hides a person entirely or shows them "via" another extension; their
// own extensions are then left out of everything the directory shows.

type dirSystem struct {
	ID, Code, Name string
	Main           *string
	Did            *string // direct dialling prefix
	Default        bool
}

type dirBuilding struct {
	ID, Code, Name string
	Floors         *int16
	System         *dirSystem
}

type dirUnit struct {
	ID, Code, Name string
	Parent         *string // id
	Aliases        []string
	lines          []*dirExt // active extensions reaching the unit
	children       []*dirUnit
}

type dirRole struct {
	Position string // code
	JobTitle string
	Unit     *dirUnit
	Acting   bool
}

type dirPerson struct {
	ID, Code, Name string
	Email          *string
	Roles          []dirRole // definitive first
	Mode           string    // "", "hidden" or "via" (Pengecualian Direktori)
	Via            *dirExt
	ViaReason      string
	own            []*dirExt // active extensions held, primary first
}

type dirService struct {
	ID, Code, Name, Category string
	Description              *string
	Building                 *dirBuilding
	Emergency                bool
	External                 *string
	Aliases                  []string
	lines                    []*dirExt
}

type dirPlace struct {
	ID, Code, Name, Kind string // kind: room (meeting room) or post (reception post)
	Building             *dirBuilding
	Floor                *string
}

type dirHolder struct {
	Person  *dirPerson
	Primary bool
}

type dirExt struct {
	ID, Code, Name, Number string
	Building               *dirBuilding
	Floor, Room            *string
	Shared                 bool
	Holders                []dirHolder
	Unit                   *dirUnit
	Service                *dirService
	Place                  *dirPlace
}

// model is one tenant's directory, read in one go for a request.
type model struct {
	buildings map[string]*dirBuilding // by id
	units     map[string]*dirUnit
	people    map[string]*dirPerson
	services  map[string]*dirService
	places    map[string]*dirPlace
	exts      []*dirExt // active, by number
	def       *dirSystem
	scheme    string
	// pbx is the registration status of the latest recent PBX file per system and number ("<system id>/<number>").
	pbx map[string]PbxStatus
}

// PbxStatus is what the telephone system's own list says of an extension, with the date of that list.
type PbxStatus struct {
	Status string    `json:"status"` // registered | unregistered
	At     time.Time `json:"at"`
}

func queryEach(ctx context.Context, db *database.DB, sql string, scan func(pgx.Rows) error, args ...any) error {
	rows, err := db.Q(ctx).Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

const live = `is_active AND NOT is_deleted AND (valid_from IS NULL OR valid_from <= current_date) AND (valid_to IS NULL OR valid_to >= current_date)`

func splitAliases(s *string) []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, a := range strings.Split(*s, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

func loadModel(ctx context.Context, db *database.DB) (*model, error) {
	m := &model{buildings: map[string]*dirBuilding{}, units: map[string]*dirUnit{}, people: map[string]*dirPerson{},
		services: map[string]*dirService{}, places: map[string]*dirPlace{}}

	systems := map[string]*dirSystem{}
	var def *dirSystem
	if err := queryEach(ctx, db, `SELECT id::text, code, name, main_number, did_prefix, is_default FROM pm.phone_system WHERE NOT is_deleted`, func(r pgx.Rows) error {
		s := &dirSystem{}
		if err := r.Scan(&s.ID, &s.Code, &s.Name, &s.Main, &s.Did, &s.Default); err != nil {
			return err
		}
		systems[s.ID] = s
		if s.Default {
			def = s
			m.def = s
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := queryEach(ctx, db, `SELECT b.id::text, b.code, b.name, b.floors, sb.phone_system_id::text FROM pm.building b
		LEFT JOIN pm.phone_system_building sb ON sb.building_id = b.id WHERE NOT b.is_deleted`, func(r pgx.Rows) error {
		b := &dirBuilding{}
		var sys *string
		if err := r.Scan(&b.ID, &b.Code, &b.Name, &b.Floors, &sys); err != nil {
			return err
		}
		b.System = def
		if sys != nil && systems[*sys] != nil {
			b.System = systems[*sys]
		}
		m.buildings[b.ID] = b
		return nil
	}); err != nil {
		return nil, err
	}
	if err := queryEach(ctx, db, `SELECT u.id::text, u.code, u.name, u.parent_id::text, a.aliases FROM pm.org_unit u
		LEFT JOIN pm.unit_alias a ON a.org_unit_id = u.id AND a.is_active AND NOT a.is_deleted
		WHERE `+liveAs("u"), func(r pgx.Rows) error {
		u := &dirUnit{}
		var aliases *string
		if err := r.Scan(&u.ID, &u.Code, &u.Name, &u.Parent, &aliases); err != nil {
			return err
		}
		u.Aliases = splitAliases(aliases)
		m.units[u.ID] = u
		return nil
	}); err != nil {
		return nil, err
	}
	for _, u := range m.units {
		if u.Parent != nil {
			if p := m.units[*u.Parent]; p != nil {
				p.children = append(p.children, u)
			}
		}
	}
	// People: active employees with an active position in an active unit; definitive positions first.
	if err := queryEach(ctx, db, `SELECT e.id::text, e.code, e.name, e.email, p.code, coalesce(j.name, p.name), p.org_unit_id::text,
		p.acting_employee_id = e.id AND p.holder_employee_id IS DISTINCT FROM e.id
		FROM pm.employee e JOIN pm.position p ON (p.holder_employee_id = e.id OR p.acting_employee_id = e.id) AND p.is_active AND NOT p.is_deleted
		LEFT JOIN pm.jabatan j ON j.id = p.jabatan_id
		WHERE `+liveAs("e")+`
		ORDER BY e.id, (p.acting_employee_id = e.id AND p.holder_employee_id IS DISTINCT FROM e.id), p.is_head DESC, p.code`, func(r pgx.Rows) error {
		var id, code, name, pos, title, unit string
		var email *string
		var acting bool
		if err := r.Scan(&id, &code, &name, &email, &pos, &title, &unit, &acting); err != nil {
			return err
		}
		u := m.units[unit]
		if u == nil {
			return nil
		}
		p := m.people[id]
		if p == nil {
			p = &dirPerson{ID: id, Code: code, Name: name, Email: email}
			m.people[id] = p
		}
		p.Roles = append(p.Roles, dirRole{Position: pos, JobTitle: title, Unit: u, Acting: acting})
		return nil
	}); err != nil {
		return nil, err
	}
	if err := queryEach(ctx, db, `SELECT c.id::text, c.code, c.name, c.category, c.description, c.building_id::text, c.is_emergency,
		c.external_number, c.aliases FROM pm.service_contact c WHERE `+liveAs("c")+` AND `+inForce("c"), func(r pgx.Rows) error {
		s := &dirService{}
		var b *string
		var aliases *string
		if err := r.Scan(&s.ID, &s.Code, &s.Name, &s.Category, &s.Description, &b, &s.Emergency, &s.External, &aliases); err != nil {
			return err
		}
		if b != nil {
			s.Building = m.buildings[*b]
		}
		s.Aliases = splitAliases(aliases)
		m.services[s.ID] = s
		return nil
	}); err != nil {
		return nil, err
	}
	if err := queryEach(ctx, db, `SELECT id::text, code, name, 'room', building_id::text, floor FROM pm.meeting_room WHERE `+live+`
		UNION ALL SELECT id::text, code, name, 'post', building_id::text, floor FROM pm.reception_post WHERE `+live, func(r pgx.Rows) error {
		p := &dirPlace{}
		var b string
		if err := r.Scan(&p.ID, &p.Code, &p.Name, &p.Kind, &b, &p.Floor); err != nil {
			return err
		}
		p.Building = m.buildings[b]
		m.places[p.ID] = p
		return nil
	}); err != nil {
		return nil, err
	}

	byID := map[string]*dirExt{}
	if err := queryEach(ctx, db, `SELECT x.id::text, x.code, x.name, x.number, x.building_id::text, x.floor, x.room, x.shared,
		x.org_unit_id::text, x.service_contact_id::text, coalesce(x.meeting_room_id, x.reception_post_id)::text
		FROM pm.phone_extension x WHERE `+liveAs("x")+` AND x.line_status = 'active' ORDER BY x.number, x.code`, func(r pgx.Rows) error {
		x := &dirExt{}
		var b string
		var unit, svc, place *string
		if err := r.Scan(&x.ID, &x.Code, &x.Name, &x.Number, &b, &x.Floor, &x.Room, &x.Shared, &unit, &svc, &place); err != nil {
			return err
		}
		x.Building = m.buildings[b]
		if x.Building == nil {
			return nil
		}
		if unit != nil {
			if x.Unit = m.units[*unit]; x.Unit != nil {
				x.Unit.lines = append(x.Unit.lines, x)
			}
		}
		if svc != nil {
			if x.Service = m.services[*svc]; x.Service != nil {
				x.Service.lines = append(x.Service.lines, x)
			}
		}
		if place != nil {
			x.Place = m.places[*place]
		}
		m.exts = append(m.exts, x)
		byID[x.ID] = x
		return nil
	}); err != nil {
		return nil, err
	}
	if err := queryEach(ctx, db, `SELECT h.phone_extension_id::text, h.employee_id::text, h.is_primary FROM pm.phone_extension_holder h ORDER BY h.seq`, func(r pgx.Rows) error {
		var ext, emp string
		var primary bool
		if err := r.Scan(&ext, &emp, &primary); err != nil {
			return err
		}
		x, p := byID[ext], m.people[emp]
		if x == nil || p == nil {
			return nil
		}
		x.Holders = append(x.Holders, dirHolder{Person: p, Primary: primary})
		if primary {
			p.own = append([]*dirExt{x}, p.own...)
		} else {
			p.own = append(p.own, x)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := queryEach(ctx, db, `SELECT x.employee_id::text, x.mode, x.via_extension_id::text, x.reason FROM pm.directory_exception x WHERE `+liveAs("x")+` AND `+inForce("x"), func(r pgx.Rows) error {
		var emp, mode, reason string
		var via *string
		if err := r.Scan(&emp, &mode, &via, &reason); err != nil {
			return err
		}
		p := m.people[emp]
		if p == nil {
			return nil
		}
		p.Mode, p.ViaReason = mode, reason
		if via != nil {
			p.Via = byID[*via]
		}
		return nil
	}); err != nil {
		return nil, err
	}
	// Registration status only from a recent file (PHONE_PBX_STATUS_DAYS): an old one says nothing (concept §10).
	days, err := intParam(ctx, db, ParamPbxStatusDays, DefaultPbxStatusDays)
	if err != nil {
		return nil, err
	}
	m.pbx = map[string]PbxStatus{}
	if err := queryEach(ctx, db, `SELECT s.id::text, en.number, en.reg_status, up.uploaded_at FROM pm.phone_system s
		JOIN LATERAL (SELECT u.id, u.uploaded_at FROM pm.phone_pbx_upload u WHERE u.phone_system_id = s.id ORDER BY u.uploaded_at DESC LIMIT 1) up ON true
		JOIN pm.phone_pbx_entry en ON en.upload_id = up.id
		WHERE NOT s.is_deleted AND en.reg_status IS NOT NULL AND up.uploaded_at > now() - make_interval(days => $1)`, func(r pgx.Rows) error {
		var sys, number string
		var st PbxStatus
		if err := r.Scan(&sys, &number, &st.Status, &st.At); err != nil {
			return err
		}
		st.At = st.At.UTC()
		m.pbx[sys+"/"+number] = st
		return nil
	}, days); err != nil {
		return nil, err
	}
	scheme, err := textParam(ctx, db, ParamCallScheme, DefaultCallScheme)
	if err != nil {
		return nil, err
	}
	m.scheme = scheme
	return m, nil
}

// visible reports whether the directory may show p (not hidden). A "via" person is shown, reached through Via.
func (p *dirPerson) visible() bool { return p != nil && p.Mode != "hidden" }

// shows reports whether the directory shows extension x: an extension reaching only hidden or "via" people (their own
// desk telephones) is left out; shared ones stay, without those people.
func (x *dirExt) shows() bool {
	if x.Unit != nil || x.Service != nil || x.Place != nil {
		return true
	}
	for _, h := range x.Holders {
		if h.Person.Mode == "" {
			return true
		}
	}
	return len(x.Holders) == 0
}

// shownHolders are the holders the directory may name.
func (x *dirExt) shownHolders() []dirHolder {
	var out []dirHolder
	for _, h := range x.Holders {
		if h.Person.Mode == "" {
			out = append(out, h)
		}
	}
	return out
}

// path is a unit's chain from the top, e.g. [Keuangan, Akuntansi].
func (m *model) path(u *dirUnit) []string {
	var out []string
	for seen := 0; u != nil && seen < 30; seen++ {
		out = append([]string{u.Name}, out...)
		if u.Parent == nil {
			break
		}
		u = m.units[*u.Parent]
	}
	return out
}

// unitLines are the extensions of u, or of the nearest unit above it that has one.
func (m *model) unitLines(u *dirUnit) (*dirUnit, []*dirExt) {
	for seen := 0; u != nil && seen < 30; seen++ {
		if len(u.lines) > 0 {
			return u, u.lines
		}
		if u.Parent == nil {
			break
		}
		u = m.units[*u.Parent]
	}
	return nil, nil
}

func sortedPeople(m *model) []*dirPerson {
	out := make([]*dirPerson, 0, len(m.people))
	for _, p := range m.people {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}
