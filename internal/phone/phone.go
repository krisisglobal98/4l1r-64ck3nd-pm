// Package phone holds the masters of the Phone Extension module (direktori komunikasi): Sistem Telepon
// (pm.phoneSystem), Nomor Ekstensi (pm.phoneExtension, with its history), Kontak Layanan (pm.serviceContact),
// Pengecualian Direktori (pm.directoryException) and Alias Unit (pm.unitAlias). The people, units and buildings an
// extension reaches stay in their own masters (Karyawan, Unit Organisasi, Gedung & Kantor); this package only points
// to them. Favourites, correction reports and verification rounds live in ALIR_PHONE_SERVICE.
package phone

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/record"
)

// Parameters the module reads from System Parameter, with their defaults.
const (
	ParamCooldown       = "PHONE_REUSE_COOLDOWN_DAYS"
	DefaultCooldown     = 30
	ParamCallScheme     = "PHONE_CALL_SCHEME"
	DefaultCallScheme   = "tel"
	ParamVerifyMonths   = "PHONE_VERIFY_MONTHS"
	DefaultVerifyMonths = 6
)

// lockExtensions is the advisory lock every write that can make two extensions share a number takes first (the
// extensions themselves and the buildings of a telephone system).
const lockExtensions = "pm.phone_extension"

func serialize(ctx context.Context, db *database.DB) error {
	_, err := db.Q(ctx).Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, lockExtensions)
	return err
}

// intParam is a whole-number System Parameter of the tenant, def when absent or not a number.
func intParam(ctx context.Context, db *database.DB, key string, def int) (int, error) {
	var s string
	err := db.Q(ctx).QueryRow(ctx, `SELECT param_value FROM pm.system_parameter WHERE upper(param_key) = $1 AND is_active AND NOT is_deleted
		ORDER BY created_at DESC LIMIT 1`, key).Scan(&s)
	if errors.Is(err, pgx.ErrNoRows) {
		return def, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def, nil
	}
	return n, nil
}

// textParam is a System Parameter of the tenant as text, def when absent or blank.
func textParam(ctx context.Context, db *database.DB, key, def string) (string, error) {
	var s string
	err := db.Q(ctx).QueryRow(ctx, `SELECT param_value FROM pm.system_parameter WHERE upper(param_key) = $1 AND is_active AND NOT is_deleted
		ORDER BY created_at DESC LIMIT 1`, key).Scan(&s)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && strings.TrimSpace(s) == "" {
		return def, nil
	}
	return strings.TrimSpace(s), err
}

// system is the telephone system that serves a building: the one listing it, else the company's default.
type system struct {
	ID, Code, Name string
	Min, Max       int
	Prefixes       []string // allowed leading digits (none: any)
}

func systemOf(ctx context.Context, db *database.DB, buildingID string) (system, error) {
	var s system
	var prefixes *string
	err := db.Q(ctx).QueryRow(ctx, `SELECT s.id, s.code, s.name, s.ext_min_length, s.ext_max_length, s.ext_prefixes FROM pm.phone_system s
		WHERE NOT s.is_deleted AND (s.id IN (SELECT phone_system_id FROM pm.phone_system_building WHERE building_id = $1)
		  OR (s.is_default AND NOT EXISTS (SELECT 1 FROM pm.phone_system_building WHERE building_id = $1)))
		ORDER BY s.is_default LIMIT 1`, buildingID).Scan(&s.ID, &s.Code, &s.Name, &s.Min, &s.Max, &prefixes)
	s.Prefixes = prefixesOf(prefixes)
	if errors.Is(err, pgx.ErrNoRows) {
		return system{Min: 1, Max: 8}, nil // no system yet (the company is prepared on its first request)
	}
	return s, err
}

// effectiveSystem is the SQL of an extension's system id (alias e): the system listing its building, else the default.
const effectiveSystem = `coalesce((SELECT sb.phone_system_id FROM pm.phone_system_building sb WHERE sb.building_id = e.building_id),
	(SELECT d.id FROM pm.phone_system d WHERE d.is_default AND NOT d.is_deleted LIMIT 1))`

var months = []string{"Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli", "Agustus", "September", "Oktober", "November", "Desember"}

// longDate writes a YYYY-MM-DD date as "2 Januari 2027".
func longDate(iso string) string {
	if len(iso) < 10 {
		return iso
	}
	m, err := strconv.Atoi(iso[5:7])
	d, err2 := strconv.Atoi(iso[8:10])
	if err != nil || err2 != nil || m < 1 || m > 12 {
		return iso
	}
	return fmt.Sprintf("%d %s %s", d, months[m-1], iso[:4])
}

// MaxAliases is the most search words one unit or service contact has.
const MaxAliases = 20

// parseAliases reads comma-separated search words (each 1–40 characters), trimmed, duplicates (any case) dropped,
// joined again as "HRD, SDM"; nil when blank.
func parseAliases(v record.Values, key, label string, required bool, p *record.Problems) *string {
	s := record.OptionalText(v, key, label, 300, p)
	if s == nil || p.Has(key) {
		if s == nil && required && !p.Has(key) {
			p.Add(key, fmt.Sprintf("%s wajib diisi.", label))
		}
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.FieldsFunc(*s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		w := strings.Join(strings.Fields(part), " ")
		if w == "" || seen[strings.ToLower(w)] {
			continue
		}
		if len([]rune(w)) > 40 {
			p.Add(key, fmt.Sprintf("%s: \"%s\" lebih dari 40 karakter.", label, w))
			return nil
		}
		seen[strings.ToLower(w)] = true
		out = append(out, w)
	}
	switch {
	case len(out) == 0:
		if required {
			p.Add(key, fmt.Sprintf("%s wajib diisi.", label))
		}
		return nil
	case len(out) > MaxAliases:
		p.Add(key, fmt.Sprintf("%s paling banyak %d kata.", label, MaxAliases))
		return nil
	}
	joined := strings.Join(out, ", ")
	return &joined
}

var outsideNumber = regexp.MustCompile(`^\+?[0-9][0-9 ()-]{1,28}$`)

// optionalNumber is a telephone number that may be short (118, 113): digits with spaces, ( ) and -, optionally
// starting with +; nil when blank.
func optionalNumber(v record.Values, key, label string, p *record.Problems) *string {
	s := record.OptionalText(v, key, label, 30, p)
	if s != nil && !p.Has(key) && !outsideNumber.MatchString(*s) {
		p.Add(key, fmt.Sprintf("%s berisi angka, spasi, ( ) atau -, boleh diawali +, mis. 118 atau +62 761 123456.", label))
		return nil
	}
	return s
}

// autoName fills an empty name (keeps the problems of Parse off the name field): the master names the record itself.
func autoName(v record.Values) (record.Values, bool) {
	if s, ok := v["name"].(string); v["name"] == nil || ok && strings.TrimSpace(s) == "" {
		c := make(record.Values, len(v)+1)
		for k, x := range v {
			c[k] = x
		}
		c["name"] = "x"
		return c, true
	}
	return v, false
}

func clip(s string) string {
	if r := []rune(s); len(r) > record.MaxName {
		return string(r[:record.MaxName])
	}
	return s
}

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
