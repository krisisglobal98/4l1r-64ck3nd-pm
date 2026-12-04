package worklocation

import (
	"context"
	"strings"

	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/master"
)

// buildingsCell reads several Gedung in one cell (codes or names, separated by a comma, semicolon or line).
func buildingsCell(db *database.DB) func(context.Context, string) (any, string, error) {
	one := master.Lookup(db, "building", "Gedung", "code", "name")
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

// importSpec is the Excel import of Lokasi Kerja.
func importSpec(db *database.DB) *master.Import {
	return &master.Import{
		Unique: []master.ImportUnique{{Key: "name", Column: "name"}},
		Columns: master.Columns([]master.ImportColumn{
			master.CodeColumn("MLP001"),
			master.NameColumn("Nama Lokasi Kerja", "Kantor Pusat Jakarta"),
			{Header: "Jenis Lokasi", Key: "kind", Choices: master.Labels(Kinds, KindLabels), Convert: master.ByLabel(KindLabels), Hint: "Kosong berarti Kantor cabang / perwakilan.", Example: "Kantor pusat", Width: 26},
			{Header: "Kota", Key: "cityCode", Convert: master.Lookup(db, "city", "Kota", "code", "name"), Hint: "Kode atau nama di master Kota (sheet Kota). Wajib, kecuali Kerja jarak jauh.", Example: "Jakarta Selatan", Width: 18},
			{Header: "Unit Organisasi", Key: "unitCode", Convert: master.Lookup(db, "org_unit", "Unit organisasi", "code", "name"), Hint: "Unit pemilik lokasi (opsional).", Width: 18},
			{Header: "Gedung", Key: "buildingCodes", Convert: buildingsCell(db), Hint: "Kode atau nama gedung di lokasi ini, pisahkan dengan koma (sheet Gedung). Satu gedung hanya di satu lokasi. Mengganti seluruh daftar.", Example: "MGD001", Width: 26},
			{Header: "Alamat", Key: "address", Hint: "Maks. 500 karakter.", Width: 36},
		}, master.TailColumns()),
		Lists: func(ctx context.Context) ([]master.ImportList, error) {
			k, err := master.ListRows(ctx, db, `SELECT c.code, c.name, coalesce(c.province, '') FROM pm.city c WHERE c.is_active AND NOT c.is_deleted ORDER BY c.name`, 3)
			if err != nil {
				return nil, err
			}
			b, err := master.ListRows(ctx, db, `SELECT code, name FROM pm.building WHERE is_active AND NOT is_deleted ORDER BY name`, 2)
			if err != nil {
				return nil, err
			}
			return []master.ImportList{{Sheet: "Kota", Header: []string{"Kode", "Nama", "Provinsi"}, Rows: k},
				{Sheet: "Gedung", Header: []string{"Kode", "Nama"}, Rows: b}}, nil
		},
	}
}
