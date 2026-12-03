package tenant

import (
	"context"

	"alir.local/pm-service/internal/platform/codeprefix"
	"alir.local/pm-service/internal/platform/database"
)

// seedPhone gives a company its default Sistem Telepon when it has none: it serves every building, so a company
// with one PBX never has to set a system up.
func seedPhone(ctx context.Context, db *database.DB) error {
	var any bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.phone_system)`).Scan(&any); err != nil || any {
		return err
	}
	code, err := (codeprefix.Postgres{DB: db}).Next(ctx, "phone_system")
	if err != nil {
		return err
	}
	_, err = db.Q(ctx).Exec(ctx, `INSERT INTO pm.phone_system (code, name, description, is_default, created_by)
		VALUES ($1, 'Sistem Telepon Utama', 'Sistem bawaan: melayani semua gedung yang tidak dipilih di sistem lain.', true, $2)`, code, systemUser)
	return err
}
