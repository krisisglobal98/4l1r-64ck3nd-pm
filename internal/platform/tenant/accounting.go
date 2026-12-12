package tenant

import (
	"context"

	"alir.local/pm-service/internal/dimension"
	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// seedAccounting adds the core dimensions (Cost Center, Profit Center, Proyek) to a company that lacks them; a
// company's own dimensions (a plantation's Estate > Afdeling > Blok, ...) are made in Portal Master.
func seedAccounting(ctx context.Context, db *database.DB) error {
	codes := codeprefix.Postgres{DB: db}
	for i, d := range dimension.Core {
		var exists bool
		if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.dimension WHERE alias = $1 AND NOT is_deleted)`, d.Alias).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		code, err := codes.Next(ctx, "dimension")
		if err != nil {
			return err
		}
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO pm.dimension (code, name, description, alias, kind, value_source, sort_order, created_by)
			VALUES ($1, $2, $3, $4, 'core', $5, $6, $7)`, code, d.Name, d.Description, d.Alias, d.Source, (i+1)*10, systemUser); err != nil {
			return err
		}
	}
	return nil
}
