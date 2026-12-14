package tenant

import (
	"context"

	"alir.local/pm-service/internal/bankstatementprofile"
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
	return seedStatementProfiles(ctx, db)
}

// seedStatementProfiles gives a company the draft BRI statement profile (an assumption until a real file is checked)
// when it has no profile of that name.
func seedStatementProfiles(ctx context.Context, db *database.DB) error {
	d := bankstatementprofile.BRIDraft
	var exists bool
	if err := db.Q(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pm.bank_statement_profile WHERE lower(name) = lower($1))`, d.Name).Scan(&exists); err != nil || exists {
		return err
	}
	code, err := codeprefix.Postgres{DB: db}.Next(ctx, "bank_statement_profile")
	if err != nil {
		return err
	}
	var bank *string
	_ = db.Q(ctx).QueryRow(ctx, `SELECT id::text FROM pm.bank WHERE NOT is_deleted AND (upper(name) LIKE '%RAKYAT INDONESIA%' OR upper(swift_code) LIKE 'BRIN%') ORDER BY code LIMIT 1`).Scan(&bank)
	_, err = db.Q(ctx).Exec(ctx, `INSERT INTO pm.bank_statement_profile (code, name, description, created_by, bank_id, file_format, header_marker, col_date,
		col_description, col_reference, col_debit, col_credit, col_balance, date_formats, thousand_separator, decimal_separator, ignore_prefixes, is_assumption)
		VALUES ($1, $2, $3, $4, $5::uuid, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, true)`,
		code, d.Name, d.Description, systemUser, bank, d.Format, d.HeaderMarker, d.ColDate, d.ColDescription, d.ColReference, d.ColDebit, d.ColCredit,
		d.ColBalance, d.DateFormats, d.ThousandSeparator, d.DecimalSeparator, d.IgnorePrefixes)
	return err
}
