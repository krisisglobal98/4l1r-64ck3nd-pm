package phone

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
)

// DirectoryRoutes serve the Phone Extension directory (menu phone.directory, read) to signed-in employees:
//
//	GET /pm/phone-directory/context              callScheme, the caller (me), telephone systems, canManage
//	GET /pm/phone-directory/search?q=&kind=&building=&unit=&limit=   ranked hits (limit ≤ 50); suggestions when none
//	GET /pm/phone-directory/people/{code}        contact card of a Karyawan (404 when hidden)
//	GET /pm/phone-directory/units                every active unit (flat; parentCode builds the tree) with its numbers
//	GET /pm/phone-directory/units/{code}         unit card: its extensions, members, sub-units
//	GET /pm/phone-directory/buildings            buildings with their extension count and telephone system
//	GET /pm/phone-directory/buildings/{code}     the building's extensions by floor
//	GET /pm/phone-directory/services?building=   Kontak Layanan, emergency first, the caller's building next
//	GET /pm/phone-directory/services/{code}      one Kontak Layanan
//	GET /pm/phone-directory/extensions/{code}    one extension and whom it reaches
//	GET /pm/phone-directory/places/{room|post}/{code}   the extension of a meeting room or reception post
//	POST /pm/phone-directory/resolve             what kept favourites reach today (resolve.go)
//
// Only active extensions are shown; spare and inactive ones stay in the master. Nobody downloads the whole directory
// here: a search returns at most 50 hits and the master's export is for its administrators.
func DirectoryRoutes(mux *http.ServeMux, db *database.DB) {
	h := func(pattern string, fn func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error) {
		mux.Handle(pattern, httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
			u, err := access.Require(r.Context(), "phone.directory", "read")
			if err != nil {
				return err
			}
			m, err := loadModel(r.Context(), db)
			if err != nil {
				return err
			}
			return fn(w, r, m, m.people[u.Employee])
		}))
	}
	resolveRoute(mux, db, h)
	h("GET /pm/phone-directory/context", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		u, _ := access.UserFrom(r.Context())
		months, err := intParam(r.Context(), db, ParamVerifyMonths, DefaultVerifyMonths)
		if err != nil {
			return err
		}
		sc, err := scopeOf(r.Context(), db)
		if err != nil {
			return err
		}
		out := Context{CallScheme: m.scheme, Systems: []SystemView{}, CanManage: access.Can(u, "pm.phoneExtension", "update"), VerifyMonths: months, Scope: sc}
		if me != nil {
			v := MeView{EmployeeCode: me.Code, Name: me.Name}
			if b := me.building(); b != nil {
				v.BuildingCode, v.BuildingName = &b.Code, &b.Name
			}
			if len(me.own) > 0 {
				v.Number = &me.own[0].Number
			}
			out.Me = &v
		}
		seen := map[string]bool{}
		for _, b := range sortedBuildings(m) {
			if s := b.System; s != nil && !seen[s.ID] {
				seen[s.ID] = true
				out.Systems = append(out.Systems, SystemView{Code: s.Code, Name: s.Name, MainNumber: s.Main, IsDefault: s.Default})
			}
		}
		if s := m.def; s != nil && !seen[s.ID] {
			out.Systems = append(out.Systems, SystemView{Code: s.Code, Name: s.Name, MainNumber: s.Main, IsDefault: true})
		}
		return httpx.JSON(w, http.StatusOK, out)
	})
	h("GET /pm/phone-directory/search", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 20
		}
		limit = min(limit, 50)
		kind := q.Get("kind")
		if kind != "" && kind != "person" && kind != "unit" && kind != "service" && kind != "place" && kind != "extension" {
			return apperr.Validation([]apperr.Problem{{Field: "kind", Message: "Jenis berisi person, unit, service, place atau extension."}})
		}
		text := strings.TrimSpace(q.Get("q"))
		if len([]rune(text)) > 100 {
			text = string([]rune(text)[:100])
		}
		res := m.search(text, kind, q.Get("building"), q.Get("unit"), me, limit)
		return httpx.JSON(w, http.StatusOK, res)
	})
	h("GET /pm/phone-directory/people/{code}", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		p := m.personByCode(r.PathValue("code"))
		if !p.visible() {
			return apperr.NotFound()
		}
		return httpx.JSON(w, http.StatusOK, m.personCard(p))
	})
	h("GET /pm/phone-directory/units", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		members := m.membersByUnit()
		out := []UnitNode{}
		for _, u := range m.units {
			n := UnitNode{Code: u.Code, Name: u.Name, Numbers: []string{}, People: len(members[u.ID])}
			if u.Parent != nil && m.units[*u.Parent] != nil {
				n.ParentCode = &m.units[*u.Parent].Code
			}
			for _, x := range u.lines {
				n.Numbers = append(n.Numbers, x.Number)
			}
			out = append(out, n)
		}
		sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
		return httpx.JSON(w, http.StatusOK, out)
	})
	h("GET /pm/phone-directory/units/{code}", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		u := m.unitByCode(r.PathValue("code"))
		if u == nil {
			return apperr.NotFound()
		}
		return httpx.JSON(w, http.StatusOK, m.unitCard(u))
	})
	h("GET /pm/phone-directory/buildings", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		count := map[string]int{}
		for _, x := range m.exts {
			if x.shows() {
				count[x.Building.ID]++
			}
		}
		out := []BuildingView{}
		for _, b := range sortedBuildings(m) {
			v := BuildingView{Code: b.Code, Name: b.Name, Floors: b.Floors, Extensions: count[b.ID]}
			if b.System != nil {
				v.SystemName, v.MainNumber, v.DidPrefix = &b.System.Name, b.System.Main, b.System.Did
			}
			out = append(out, v)
		}
		return httpx.JSON(w, http.StatusOK, out)
	})
	h("GET /pm/phone-directory/buildings/{code}", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		b := m.buildingByCode(r.PathValue("code"))
		if b == nil {
			return apperr.NotFound()
		}
		return httpx.JSON(w, http.StatusOK, m.buildingFloors(b))
	})
	h("GET /pm/phone-directory/services", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		building := r.URL.Query().Get("building")
		var mine string
		if b := me.building(); b != nil {
			mine = b.ID
		}
		var list []*dirService
		for _, s := range m.services {
			if building == "" || s.Building == nil || strings.EqualFold(s.Building.Code, building) {
				list = append(list, s)
			}
		}
		sort.Slice(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.Emergency != b.Emergency {
				return a.Emergency
			}
			am, bm := a.Building != nil && a.Building.ID == mine, b.Building != nil && b.Building.ID == mine
			if am != bm {
				return am
			}
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		})
		out := []ServiceCard{}
		for _, s := range list {
			out = append(out, m.serviceCard(s))
		}
		return httpx.JSON(w, http.StatusOK, out)
	})
	h("GET /pm/phone-directory/services/{code}", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		for _, s := range m.services {
			if strings.EqualFold(s.Code, r.PathValue("code")) {
				return httpx.JSON(w, http.StatusOK, m.serviceCard(s))
			}
		}
		return apperr.NotFound()
	})
	// The extension of a meeting room or a reception post, for other modules' pages (Meeting Room, Buku Tamu).
	h("GET /pm/phone-directory/places/{kind}/{code}", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		kind := r.PathValue("kind")
		if kind != "room" && kind != "post" {
			return apperr.NotFound()
		}
		for _, x := range m.exts {
			if x.Place != nil && x.Place.Kind == kind && strings.EqualFold(x.Place.Code, r.PathValue("code")) {
				return httpx.JSON(w, http.StatusOK, m.line(x, false))
			}
		}
		return apperr.NotFound()
	})
	h("GET /pm/phone-directory/extensions/{code}", func(w http.ResponseWriter, r *http.Request, m *model, me *dirPerson) error {
		for _, x := range m.exts {
			if strings.EqualFold(x.Code, r.PathValue("code")) && x.shows() {
				return httpx.JSON(w, http.StatusOK, m.line(x, false))
			}
		}
		return apperr.NotFound()
	})
}

// --- views ---

type SystemView struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	MainNumber *string `json:"mainNumber"`
	IsDefault  bool    `json:"isDefault"`
}

type MeView struct {
	EmployeeCode string  `json:"employeeCode"`
	Name         string  `json:"name"`
	BuildingCode *string `json:"buildingCode"`
	BuildingName *string `json:"buildingName"`
	Number       *string `json:"number"`
}

type Context struct {
	CallScheme string       `json:"callScheme"`
	Me         *MeView      `json:"me"`
	Systems    []SystemView `json:"systems"`
	CanManage  bool         `json:"canManage"` // may change Nomor Ekstensi and see "Perlu ditinjau"
	// VerifyMonths is how often a unit verifies its contacts (System Parameter PHONE_VERIFY_MONTHS).
	VerifyMonths int `json:"verifyMonths"`
	// Scope is which buildings the caller keeps (central administrators: every building).
	Scope Scope `json:"scope"`
}

// Target is something an extension reaches.
type Target struct {
	Kind   string  `json:"kind"` // person, unit, service, room, post
	Code   string  `json:"code"`
	Name   string  `json:"name"`
	Detail *string `json:"detail"` // job title of a person
}

// Line is one extension as the directory shows it.
type Line struct {
	Code         string  `json:"code"`
	Number       string  `json:"number"`
	Name         string  `json:"name"`
	BuildingCode string  `json:"buildingCode"`
	BuildingName string  `json:"buildingName"`
	Floor        *string `json:"floor"`
	Room         *string `json:"room"`
	Shared       bool    `json:"shared"`
	Primary      bool    `json:"primary"`
	SystemName   *string `json:"systemName"`
	MainNumber   *string `json:"mainNumber"` // the system's main number: from outside, dial it then the extension
	// OutsideNumber is the extension's own number from outside when its system dials directly (DID prefix + number).
	OutsideNumber *string `json:"outsideNumber"`
	// Pbx is the device's registration in the telephone system's latest recent list (nil: not known; never guessed).
	Pbx     *PbxStatus `json:"pbx"`
	Reaches []Target   `json:"reaches"`
}

// Reach is how a person is reached: their own extension, via another one (Pengecualian Direktori), their unit's
// extension, or the main number of the office.
type Reach struct {
	How    string  `json:"how"` // own, via, unit, operator, none
	Label  *string `json:"label"`
	Line   *Line   `json:"line"`
	Number *string `json:"number"` // operator: the main number
}

type Role struct {
	PositionCode string   `json:"positionCode"`
	JobTitle     string   `json:"jobTitle"`
	UnitCode     string   `json:"unitCode"`
	UnitName     string   `json:"unitName"`
	UnitPath     []string `json:"unitPath"`
	Acting       bool     `json:"acting"`
}

type PersonCard struct {
	Kind     string  `json:"kind"`
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Email    *string `json:"email"`
	Roles    []Role  `json:"roles"`
	Lines    []Line  `json:"lines"` // own extensions, primary first (empty when reached via another)
	Reach    Reach   `json:"reach"`
	Building *string `json:"buildingName"`
}

type Member struct {
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	JobTitle string  `json:"jobTitle"`
	Acting   bool    `json:"acting"`
	Number   *string `json:"number"`
	How      string  `json:"how"`
}

type UnitRef struct {
	Code    string   `json:"code"`
	Name    string   `json:"name"`
	Numbers []string `json:"numbers"`
}

type UnitCard struct {
	Kind     string    `json:"kind"`
	Code     string    `json:"code"`
	Name     string    `json:"name"`
	Path     []string  `json:"path"`
	Aliases  []string  `json:"aliases"`
	Lines    []Line    `json:"lines"`
	Inherit  *UnitRef  `json:"inherited"` // no extension of its own: the nearest unit above that has one
	Members  []Member  `json:"members"`
	Children []UnitRef `json:"children"`
}

type UnitNode struct {
	Code       string   `json:"code"`
	Name       string   `json:"name"`
	ParentCode *string  `json:"parentCode"`
	Numbers    []string `json:"numbers"`
	People     int      `json:"people"`
}

type ServiceCard struct {
	Kind           string   `json:"kind"`
	Code           string   `json:"code"`
	Name           string   `json:"name"`
	Category       string   `json:"category"`
	CategoryLabel  string   `json:"categoryLabel"`
	Description    *string  `json:"description"`
	BuildingCode   *string  `json:"buildingCode"`
	BuildingName   *string  `json:"buildingName"`
	Emergency      bool     `json:"emergency"`
	ExternalNumber *string  `json:"externalNumber"`
	Aliases        []string `json:"aliases"`
	Lines          []Line   `json:"lines"`
}

type BuildingView struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Floors     *int16  `json:"floors"`
	Extensions int     `json:"extensions"`
	SystemName *string `json:"systemName"`
	MainNumber *string `json:"mainNumber"`
	DidPrefix  *string `json:"didPrefix"` // direct dialling: outside number = prefix + extension
}

type FloorView struct {
	Floor *string `json:"floor"` // nil: no floor recorded
	Lines []Line  `json:"lines"`
}

type BuildingFloors struct {
	BuildingView
	FloorsList []FloorView `json:"floorList"`
}

// Hit is one search result: enough to call without opening the card.
type Hit struct {
	Kind       string  `json:"kind"` // person, unit, service, place, extension
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Subtitle   *string `json:"subtitle"`
	Place      *string `json:"place"` // building · floor
	Number     *string `json:"number"`
	How        string  `json:"how"` // own, via, unit, operator, line, external, none
	HowLabel   *string `json:"howLabel"`
	Shared     bool    `json:"shared"`
	Emergency  bool    `json:"emergency"`
	MainNumber *string `json:"mainNumber"`
	// OutsideNumber: the number's direct outside number (DID), when its system has one.
	OutsideNumber *string `json:"outsideNumber"`
	LineCode      *string `json:"lineCode"`
	score         int
	building      string
}

type SearchResult struct {
	Query       string `json:"query"`
	Hits        []Hit  `json:"hits"`
	Suggestions []Hit  `json:"suggestions"` // when nothing matched: the nearest names
}

// --- building blocks ---

func ptr(s string) *string { return &s }

func (p *dirPerson) building() *dirBuilding {
	if p == nil || len(p.own) == 0 {
		return nil
	}
	return p.own[0].Building
}

func placeOf(b *dirBuilding, floor *string) *string {
	if b == nil {
		return nil
	}
	s := b.Name
	if floor != nil && *floor != "" {
		s += " · Lt. " + *floor
	}
	return &s
}

func (m *model) line(x *dirExt, primary bool) Line {
	l := Line{Code: x.Code, Number: x.Number, Name: x.Name, BuildingCode: x.Building.Code, BuildingName: x.Building.Name, Floor: x.Floor,
		Room: x.Room, Shared: x.Shared, Primary: primary, Reaches: []Target{}}
	if s := x.Building.System; s != nil {
		l.SystemName, l.MainNumber = &s.Name, s.Main
		if s.Did != nil {
			l.OutsideNumber = ptr(*s.Did + x.Number)
		}
		if st, ok := m.pbx[s.ID+"/"+x.Number]; ok {
			l.Pbx = &st
		}
	}
	for _, h := range x.shownHolders() {
		t := Target{Kind: "person", Code: h.Person.Code, Name: h.Person.Name}
		if len(h.Person.Roles) > 0 {
			t.Detail = ptr(h.Person.Roles[0].JobTitle)
		}
		l.Reaches = append(l.Reaches, t)
	}
	if x.Unit != nil {
		l.Reaches = append(l.Reaches, Target{Kind: "unit", Code: x.Unit.Code, Name: x.Unit.Name})
	}
	if x.Service != nil {
		l.Reaches = append(l.Reaches, Target{Kind: "service", Code: x.Service.Code, Name: x.Service.Name})
	}
	if x.Place != nil {
		l.Reaches = append(l.Reaches, Target{Kind: x.Place.Kind, Code: x.Place.Code, Name: x.Place.Name})
	}
	return l
}

// reach is how p is reached: own primary extension; the "via" extension; the extension of their unit (or the nearest
// unit above); the main number of the company's telephone system.
func (m *model) reach(p *dirPerson) Reach {
	if p.Mode == "via" && p.Via != nil {
		l := m.line(p.Via, false)
		label := "Dihubungi lewat " + viaName(p.Via)
		return Reach{How: "via", Label: &label, Line: &l}
	}
	if p.Mode == "" && len(p.own) > 0 {
		l := m.line(p.own[0], true)
		return Reach{How: "own", Line: &l}
	}
	for _, r := range p.Roles {
		if u, lines := m.unitLines(r.Unit); u != nil {
			l := m.line(lines[0], false)
			label := "Tidak punya ekstensi pribadi · lewat unit " + u.Name
			return Reach{How: "unit", Label: &label, Line: &l}
		}
	}
	if m.def != nil && m.def.Main != nil {
		label := "Tidak punya ekstensi pribadi · lewat nomor kantor"
		return Reach{How: "operator", Label: &label, Number: m.def.Main}
	}
	label := "Belum ada nomor yang bisa dihubungi"
	return Reach{How: "none", Label: &label}
}

// named reports whether the extension has a label of its own ("Sekretaris Direksi"), not the "Ext <number> · <building>"
// the master gives an extension without one.
func (x *dirExt) named() bool { return !strings.HasPrefix(x.Name, "Ext "+x.Number+" ") }

// viaName names what a "via" extension reaches: its own label, else its unit, service or first holder.
func viaName(x *dirExt) string {
	switch {
	case x.named():
		return x.Name + " " + x.Number
	case x.Unit != nil:
		return x.Unit.Name + " " + x.Number
	case x.Service != nil:
		return x.Service.Name + " " + x.Number
	}
	if hs := x.shownHolders(); len(hs) > 0 {
		name := hs[0].Person.Name
		if len(hs[0].Person.Roles) > 0 {
			name = hs[0].Person.Roles[0].JobTitle
		}
		return name + " " + x.Number
	}
	return x.Name + " " + x.Number
}

func (m *model) personByCode(code string) *dirPerson {
	for _, p := range m.people {
		if strings.EqualFold(p.Code, code) {
			return p
		}
	}
	return nil
}

func (m *model) unitByCode(code string) *dirUnit {
	for _, u := range m.units {
		if strings.EqualFold(u.Code, code) {
			return u
		}
	}
	return nil
}

func (m *model) buildingByCode(code string) *dirBuilding {
	for _, b := range m.buildings {
		if strings.EqualFold(b.Code, code) {
			return b
		}
	}
	return nil
}

func sortedBuildings(m *model) []*dirBuilding {
	out := make([]*dirBuilding, 0, len(m.buildings))
	for _, b := range m.buildings {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func (m *model) personCard(p *dirPerson) PersonCard {
	c := PersonCard{Kind: "person", Code: p.Code, Name: p.Name, Email: p.Email, Roles: []Role{}, Lines: []Line{}, Reach: m.reach(p)}
	for _, r := range p.Roles {
		c.Roles = append(c.Roles, Role{PositionCode: r.Position, JobTitle: r.JobTitle, UnitCode: r.Unit.Code, UnitName: r.Unit.Name, UnitPath: m.path(r.Unit), Acting: r.Acting})
	}
	if p.Mode == "" {
		for i, x := range p.own {
			c.Lines = append(c.Lines, m.line(x, i == 0))
		}
	}
	if b := p.building(); b != nil && p.Mode == "" {
		c.Building = &b.Name
	}
	return c
}

// membersByUnit are the visible people of each unit (unit id → people), definitive holders before Plt.
func (m *model) membersByUnit() map[string][]*dirPerson {
	out := map[string][]*dirPerson{}
	for _, p := range sortedPeople(m) {
		if !p.visible() {
			continue
		}
		for _, r := range p.Roles {
			if l := out[r.Unit.ID]; len(l) == 0 || l[len(l)-1] != p {
				out[r.Unit.ID] = append(l, p)
			}
		}
	}
	return out
}

func (m *model) unitCard(u *dirUnit) UnitCard {
	c := UnitCard{Kind: "unit", Code: u.Code, Name: u.Name, Path: m.path(u), Aliases: u.Aliases, Lines: []Line{}, Members: []Member{}, Children: []UnitRef{}}
	if c.Aliases == nil {
		c.Aliases = []string{}
	}
	for _, x := range u.lines {
		c.Lines = append(c.Lines, m.line(x, false))
	}
	if len(u.lines) == 0 && u.Parent != nil {
		if up, lines := m.unitLines(m.units[*u.Parent]); up != nil {
			ref := UnitRef{Code: up.Code, Name: up.Name, Numbers: []string{}}
			for _, x := range lines {
				ref.Numbers = append(ref.Numbers, x.Number)
			}
			c.Inherit = &ref
		}
	}
	for _, p := range m.membersByUnit()[u.ID] {
		for _, r := range p.Roles {
			if r.Unit != u {
				continue
			}
			mb := Member{Code: p.Code, Name: p.Name, JobTitle: r.JobTitle, Acting: r.Acting}
			rc := m.reach(p)
			mb.How = rc.How
			switch {
			case rc.Line != nil:
				mb.Number = &rc.Line.Number
			case rc.Number != nil:
				mb.Number = rc.Number
			}
			c.Members = append(c.Members, mb)
			break
		}
	}
	kids := append([]*dirUnit(nil), u.children...)
	sort.Slice(kids, func(i, j int) bool { return strings.ToLower(kids[i].Name) < strings.ToLower(kids[j].Name) })
	for _, k := range kids {
		ref := UnitRef{Code: k.Code, Name: k.Name, Numbers: []string{}}
		for _, x := range k.lines {
			ref.Numbers = append(ref.Numbers, x.Number)
		}
		c.Children = append(c.Children, ref)
	}
	return c
}

var categoryLabels = map[string]string{"helpdesk": "Helpdesk", "security": "Keamanan", "health": "Kesehatan", "emergency": "Darurat",
	"facility": "Fasilitas", "general": "Umum"}

func (m *model) serviceCard(s *dirService) ServiceCard {
	c := ServiceCard{Kind: "service", Code: s.Code, Name: s.Name, Category: s.Category, CategoryLabel: categoryLabels[s.Category],
		Description: s.Description, Emergency: s.Emergency, ExternalNumber: s.External, Aliases: s.Aliases, Lines: []Line{}}
	if c.Aliases == nil {
		c.Aliases = []string{}
	}
	if s.Building != nil {
		c.BuildingCode, c.BuildingName = &s.Building.Code, &s.Building.Name
	}
	for _, x := range s.lines {
		c.Lines = append(c.Lines, m.line(x, false))
	}
	return c
}

// floorKey orders floors as numbers where they are numbers (B1, G, 1, 2, 10), others after them by text.
func floorKey(f *string) (int, int, string) {
	if f == nil || *f == "" {
		return 2, 0, ""
	}
	if n, err := strconv.Atoi(*f); err == nil {
		return 0, n, ""
	}
	return 1, 0, strings.ToLower(*f)
}

func (m *model) buildingFloors(b *dirBuilding) BuildingFloors {
	v := BuildingFloors{BuildingView: BuildingView{Code: b.Code, Name: b.Name, Floors: b.Floors}, FloorsList: []FloorView{}}
	if b.System != nil {
		v.SystemName, v.MainNumber, v.DidPrefix = &b.System.Name, b.System.Main, b.System.Did
	}
	by := map[string]*FloorView{}
	var order []string
	for _, x := range m.exts {
		if x.Building != b || !x.shows() {
			continue
		}
		v.Extensions++
		k := ""
		if x.Floor != nil {
			k = *x.Floor
		}
		f := by[k]
		if f == nil {
			f = &FloorView{Floor: x.Floor, Lines: []Line{}}
			by[k] = f
			order = append(order, k)
		}
		f.Lines = append(f.Lines, m.line(x, false))
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		ga, na, ta := floorKey(&a)
		gb, nb, tb := floorKey(&b)
		if ga != gb {
			return ga < gb
		}
		if na != nb {
			return na < nb
		}
		return ta < tb
	})
	for _, k := range order {
		v.FloorsList = append(v.FloorsList, *by[k])
	}
	return v
}

// --- search ---

func (m *model) search(text, kind, building, unit string, me *dirPerson, limit int) SearchResult {
	res := SearchResult{Query: text, Hits: []Hit{}, Suggestions: []Hit{}}
	q := norm(text)
	if len(q) == 0 {
		return res
	}
	var mine string
	if b := me.building(); b != nil {
		mine = b.ID
	}
	var inUnit map[string]bool
	if unit != "" {
		if u := m.unitByCode(unit); u != nil {
			inUnit = map[string]bool{}
			var walk func(*dirUnit)
			walk = func(u *dirUnit) {
				if inUnit[u.ID] {
					return
				}
				inUnit[u.ID] = true
				for _, k := range u.children {
					walk(k)
				}
			}
			walk(u)
		} else {
			return res
		}
	}
	inBuilding := func(b *dirBuilding) bool { return building == "" || b != nil && strings.EqualFold(b.Code, building) }
	want := func(k string) bool { return kind == "" || kind == k }
	var hits []Hit
	add := func(h Hit, score int, b *dirBuilding) {
		if score <= 0 {
			return
		}
		h.score = score
		if b != nil {
			h.building = b.ID
			if mine != "" && b.ID == mine {
				h.score += 5 // the caller's own building first among equals
			}
		}
		hits = append(hits, h)
	}

	digits := allDigits(strings.ReplaceAll(text, " ", ""))
	number := strings.ReplaceAll(text, " ", "")

	// Extensions by number (F3: who called me from 3105?).
	if digits && want("extension") && inUnit == nil {
		for _, x := range m.exts {
			if !x.shows() || !inBuilding(x.Building) {
				continue
			}
			s := 0
			switch {
			case x.Number == number:
				s = 1000
			case strings.HasPrefix(x.Number, number):
				s = 800 - len(x.Number)
			}
			if s > 0 {
				add(m.extensionHit(x), s, x.Building)
			}
		}
	}
	if want("service") && inUnit == nil {
		for _, s := range m.services {
			if building != "" && s.Building != nil && !inBuilding(s.Building) {
				continue
			}
			var bname string
			if s.Building != nil {
				bname = s.Building.Name
			}
			sc := entry{name: words(s.Name), other: words(strings.Join(s.Aliases, " "), categoryLabels[s.Category], bname)}.score(q)
			if digits && s.External != nil && strings.ReplaceAll(*s.External, " ", "") == number {
				sc = 900
			}
			if sc > 0 {
				add(m.serviceHit(s), sc+150, s.Building) // services before people at the same strength
			}
		}
	}
	if want("person") && !digits {
		for _, p := range m.people {
			if !p.visible() {
				continue
			}
			if inUnit != nil {
				ok := false
				for _, r := range p.Roles {
					ok = ok || inUnit[r.Unit.ID]
				}
				if !ok {
					continue
				}
			}
			b := p.building()
			if p.Mode != "" {
				b = nil
			}
			if building != "" && !inBuilding(b) {
				continue
			}
			var other []string
			for _, r := range p.Roles {
				other = append(other, words(r.JobTitle, r.Unit.Name, strings.Join(r.Unit.Aliases, " "))...)
			}
			if b != nil {
				other = append(other, words(b.Name)...)
			}
			add(m.personHit(p), entry{name: words(p.Name), other: other}.score(q), b)
		}
	}
	if want("unit") && !digits && building == "" {
		for _, u := range m.units {
			if inUnit != nil && !inUnit[u.ID] {
				continue
			}
			add(m.unitHit(u), entry{name: append(words(u.Name, u.Code), words(strings.Join(u.Aliases, " "))...)}.score(q), nil)
		}
	}
	if want("place") && !digits {
		for _, x := range m.exts {
			if x.Place == nil || !inBuilding(x.Building) || inUnit != nil {
				continue
			}
			add(m.extensionHit(x), entry{name: words(x.Place.Name), other: words(x.Building.Name)}.score(q), x.Building)
		}
	}
	if want("extension") && !digits && inUnit == nil {
		// Shared extensions with a name of their own ("Admin Gudang Dumai") that reach nobody searchable otherwise.
		for _, x := range m.exts {
			if x.Place != nil || x.Service != nil || x.Unit != nil || !x.Shared || !x.shows() || !inBuilding(x.Building) {
				continue
			}
			add(m.extensionHit(x), entry{name: words(x.Name)}.score(q)-20, x.Building)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return strings.ToLower(hits[i].Name) < strings.ToLower(hits[j].Name)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	res.Hits = append(res.Hits, hits...)
	if len(res.Hits) == 0 && !digits {
		res.Suggestions = m.suggest(q, me)
	}
	return res
}

// suggest are the nearest service contacts and units (two letters off per word at most) when nothing matched.
func (m *model) suggest(q []string, me *dirPerson) []Hit {
	near := func(name []string) int {
		best := 99
		for _, t := range q {
			allowed := 1 // one letter off for short words, two for long ones
			if len(t) >= 7 {
				allowed = 2
			}
			for _, w := range name {
				n := len(t)
				if n > len(w) {
					n = len(w)
				}
				if d := editDistance(t, w[:n]) + abs(len(t)-n); d <= allowed && d < best {
					best = d
				}
			}
		}
		return best
	}
	var out []Hit
	for _, s := range m.services {
		if d := near(words(s.Name, strings.Join(s.Aliases, " "))); d <= 2 {
			h := m.serviceHit(s)
			h.score = 10 - d
			out = append(out, h)
		}
	}
	for _, u := range m.units {
		if d := near(words(u.Name, strings.Join(u.Aliases, " "))); d <= 2 {
			h := m.unitHit(u)
			h.score = 9 - d
			out = append(out, h)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 5 {
		out = out[:5]
	}
	if out == nil {
		out = []Hit{}
	}
	return out
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (m *model) personHit(p *dirPerson) Hit {
	h := Hit{Kind: "person", Code: p.Code, Name: p.Name}
	if len(p.Roles) > 0 {
		r := p.Roles[0]
		s := r.JobTitle
		if r.Acting {
			s = "Plt " + s
		}
		h.Subtitle = ptr(s + " · " + r.Unit.Name)
	}
	rc := m.reach(p)
	h.How, h.HowLabel = rc.How, rc.Label
	if rc.Line != nil {
		h.Number, h.Shared, h.MainNumber, h.LineCode, h.OutsideNumber = &rc.Line.Number, rc.Line.Shared, rc.Line.MainNumber, &rc.Line.Code, rc.Line.OutsideNumber
		if rc.How == "own" {
			h.Place = placeOf(p.own[0].Building, p.own[0].Floor)
		}
	} else if rc.Number != nil {
		h.Number = rc.Number
	}
	return h
}

func (m *model) unitHit(u *dirUnit) Hit {
	h := Hit{Kind: "unit", Code: u.Code, Name: u.Name, How: "none"}
	if path := m.path(u); len(path) > 1 {
		h.Subtitle = ptr(strings.Join(path[:len(path)-1], " › "))
	}
	if len(u.lines) > 0 {
		x := u.lines[0]
		h.Number, h.How, h.Shared, h.LineCode = &x.Number, "line", x.Shared, &x.Code
		h.Place = placeOf(x.Building, x.Floor)
		if x.Building.System != nil {
			h.MainNumber = x.Building.System.Main
		}
	} else if up, lines := m.unitLines(u); up != nil {
		x := lines[0]
		h.Number, h.How, h.LineCode = &x.Number, "unit", &x.Code
		h.HowLabel = ptr("Lewat unit " + up.Name)
	}
	return h
}

func (m *model) serviceHit(s *dirService) Hit {
	h := Hit{Kind: "service", Code: s.Code, Name: s.Name, Emergency: s.Emergency, How: "none"}
	sub := categoryLabels[s.Category]
	if s.Building != nil {
		sub += " · " + s.Building.Name
	}
	h.Subtitle = &sub
	if len(s.lines) > 0 {
		x := s.lines[0]
		h.Number, h.How, h.LineCode, h.Shared = &x.Number, "line", &x.Code, x.Shared
		h.Place = placeOf(x.Building, x.Floor)
		if x.Building.System != nil {
			h.MainNumber = x.Building.System.Main
		}
	} else if s.External != nil {
		h.Number, h.How = s.External, "external"
	}
	return h
}

func (m *model) extensionHit(x *dirExt) Hit {
	h := Hit{Kind: "extension", Code: x.Code, Name: x.Name, Number: &x.Number, How: "line", Shared: x.Shared, LineCode: &x.Code,
		Place: placeOf(x.Building, x.Floor)}
	if s := x.Building.System; s != nil {
		h.MainNumber = s.Main
		if s.Did != nil {
			h.OutsideNumber = ptr(*s.Did + x.Number)
		}
	}
	if x.Place != nil {
		h.Kind = "place"
		h.Name = x.Place.Name
	}
	var parts []string
	hs := x.shownHolders()
	if !x.named() && x.Place == nil {
		// No label of its own: name the hit after what it reaches.
		switch {
		case x.Service != nil:
			h.Name = x.Service.Name
		case x.Unit != nil:
			h.Name = x.Unit.Name
		case len(hs) == 1:
			h.Name = hs[0].Person.Name
		}
	}
	switch {
	case x.Service != nil && h.Name != x.Service.Name:
		parts = append(parts, x.Service.Name)
	case x.Unit != nil && h.Name != x.Unit.Name:
		parts = append(parts, "Unit "+x.Unit.Name)
	}
	switch {
	case len(hs) == 1 && h.Name == hs[0].Person.Name && len(hs[0].Person.Roles) > 0:
		r := hs[0].Person.Roles[0]
		parts = append(parts, r.JobTitle+" · "+r.Unit.Name)
	case len(hs) == 1:
		parts = append(parts, hs[0].Person.Name)
	case len(hs) > 1:
		parts = append(parts, "dipakai "+strconv.Itoa(len(hs))+" orang")
	}
	if x.Place != nil {
		parts = append([]string{map[string]string{"room": "Ruang rapat", "post": "Pos penerimaan"}[x.Place.Kind]}, parts...)
	}
	if x.Shared {
		parts = append([]string{"Ekstensi bersama"}, parts...)
	}
	if len(parts) > 0 {
		h.Subtitle = ptr(strings.Join(parts, " · "))
	}
	return h
}
