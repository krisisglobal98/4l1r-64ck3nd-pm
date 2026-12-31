package attendance

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
	"alir.local/pm-service/internal/platform/refs"
)

// Radius of a Lokasi Absen in metres. A phone is often 10 to 50 m off, so less than MinRadius would turn people away who are
// there.
const (
	DefaultRadius = 100
	MinRadius     = 20
	MaxRadius     = 5000
)

// Point is where a Lokasi Absen is: Radius metres around a point in degrees (WGS 84).
type Point struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Radius    int     `json:"radius"`
}

// Location is a "Lokasi Absen": a place where who may do so records their attendance with a phone.
type Location struct {
	record.Base
	WorkLocationCode string `json:"workLocationCode"`
	Point
}

type LocationInput struct {
	record.Input
	WorkLocationCode string
	Point
}

// degrees reads a coordinate; a map gives more decimals than a phone can tell apart, so they are rounded to 6 (11 cm).
func degrees(v record.Values, key, label string, limit float64, p *record.Problems) float64 {
	x := v[key]
	if f, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(x)), 64); err == nil && math.Abs(f) <= limit {
		x = math.Round(f*1e6) / 1e6
	}
	if n := record.Decimal(record.Values{key: x}, key, label, -limit, limit, 6, true, p); n != nil {
		return *n
	}
	return 0
}

func ParseLocation(v record.Values) (LocationInput, record.Problems) {
	var p record.Problems
	in := LocationInput{Input: record.ParseInput(v, &p)}
	in.WorkLocationCode = record.RequiredText(v, "workLocationCode", "Lokasi kerja", record.MaxCode, &p)
	in.Latitude = degrees(v, "latitude", "Lintang", 90, &p)
	in.Longitude = degrees(v, "longitude", "Bujur", 180, &p)
	if in.Latitude == 0 && in.Longitude == 0 && !p.Has("latitude") && !p.Has("longitude") {
		p.Add("latitude", "Koordinat 0, 0 ada di tengah laut; isi titik lokasinya.")
	}
	in.Radius = intOr(v, "radius", "Radius (meter)", DefaultRadius, MinRadius, MaxRadius, &p)
	return in, p
}

func locationValues(x Location) record.Values {
	v := record.ValuesOf(x.Base)
	v["workLocationCode"], v["latitude"], v["longitude"], v["radius"] = x.WorkLocationCode, x.Latitude, x.Longitude, x.Radius
	return v
}

func scanLocation(row pgx.Row) (Location, error) {
	var x Location
	return x, x.Scan(row, &x.WorkLocationCode, &x.Latitude, &x.Longitude, &x.Radius)
}

func NewLocations(db *database.DB) *master.Service[Location, LocationInput] {
	return &master.Service[Location, LocationInput]{
		Spec: master.Spec[Location, LocationInput]{
			Menu: "pm.attendanceLocation", Table: "attendance_location", Noun: "Lokasi absen", Import: locationImport(db),
			Base: func(x *Location) *record.Base { return &x.Base }, Values: locationValues, Parse: ParseLocation,
			SetCode: func(in *LocationInput, c string) { in.Code = c },
			Check: func(ctx context.Context, in *LocationInput, stored *Location, p record.Problems) (record.Problems, error) {
				self := ""
				var was []string
				if stored != nil {
					self, was = stored.ID, []string{stored.WorkLocationCode}
				}
				if in.WorkLocationCode != "" && !p.Has("workLocationCode") {
					codes, err := refs.PickCodes(ctx, db, "work_location", "workLocationCode", "Lokasi kerja", []string{in.WorkLocationCode}, was, &p)
					if err != nil {
						return p, err
					}
					if len(codes) == 1 {
						in.WorkLocationCode = codes[0]
					}
				}
				return uniqueName(ctx, db, "attendance_location", "Lokasi absen", in.Name, self, p)
			},
		},
		Repo: master.TableRepo[Location, LocationInput]{DB: db, Table: "attendance_location",
			Cols: []string{"work_location_code", "latitude::float8", "longitude::float8", "radius_m"}, Scan: scanLocation,
			Input: func(in *LocationInput) *record.Input { return &in.Input },
			Args:  func(in LocationInput) []any { return []any{in.WorkLocationCode, in.Latitude, in.Longitude, in.Radius} },
			Order: "lower(name)",
		},
		DB: db, Codes: codeprefix.Postgres{DB: db}, Events: outbox.Writer{DB: db},
	}
}

func locationImport(db *database.DB) *master.Import {
	degree := func(header, key, example string) master.ImportColumn {
		return master.ImportColumn{Header: header, Key: key, Required: true, Convert: master.Number, Example: example, Width: 14,
			Hint: "Derajat desimal dengan titik; di Google Maps, klik kanan titiknya lalu salin. Angka pertama lintang, angka kedua bujur."}
	}
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MLN001"),
			master.NameColumn("Nama Lokasi Absen", "Kantor Pusat, pintu depan"),
			{Header: "Lokasi Kerja", Key: "workLocationCode", Required: true, Convert: master.Lookup(db, "work_location", "Lokasi kerja", "code", "name"), Hint: "Kode atau nama di master Lokasi Kerja (sheet Lokasi Kerja).", Example: "Kantor Pusat Jakarta", Width: 26},
			degree("Lintang", "latitude", "-6.175392"),
			degree("Bujur", "longitude", "106.827153"),
			{Header: "Radius (meter)", Key: "radius", Convert: master.Integer, Hint: fmt.Sprintf("%d sampai %d. Kosong berarti %d.", MinRadius, MaxRadius, DefaultRadius), Example: "100", Width: 12},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			rows, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.work_location WHERE is_active AND NOT is_deleted ORDER BY lower(name)`, 2)
			return []master.ImportList{{Sheet: "Lokasi Kerja", Header: []string{"Kode", "Nama"}, Rows: rows}}, err
		},
	}
}

// LocationView is a Lokasi Absen as the attendance service reads it.
type LocationView struct {
	head
	WorkLocationCode string `json:"workLocationCode"`
	WorkLocationName string `json:"workLocationName"`
	Point
}

func locationRead(mux *http.ServeMux, db *database.DB) {
	route(mux, db, "GET /pm/attendance-locations", `SELECT x.code, x.name, `+live+`, x.work_location_code, coalesce(w.name, x.work_location_code), x.latitude::float8, x.longitude::float8, x.radius_m
		FROM pm.attendance_location x LEFT JOIN pm.work_location w ON lower(w.code) = lower(x.work_location_code)`, `lower(x.name)`,
		func(rows pgx.Rows) (v LocationView, err error) {
			return v, rows.Scan(&v.Code, &v.Name, &v.InUse, &v.WorkLocationCode, &v.WorkLocationName, &v.Latitude, &v.Longitude, &v.Radius)
		})
}
