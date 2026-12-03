package phone

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/outbox"
)

// Sensitive changes go through approval (decision P11): Pengecualian Direktori (hide a person, reach them via another
// extension) and Kontak Darurat (a Kontak Layanan marked emergency). Whether they do is the company's choice in
// Pengaturan Persetujuan (documents phone.directoryException and phone.emergencyContact; no setting = approval):
//
//   - approval (or tiered, until that engine exists): a record saved by someone without the menu's approve right waits
//     (state pending) and the directory ignores it; a holder of approve saves it in force (state approved).
//   - final or draft: every save is in force at once.
//
// A record in force is changed or deleted only by a holder of approve while approval is on (a hidden person must not
// reappear because someone without the right edited the reason). Rejected records stay out of the directory until
// they are saved again (and wait again).
//
//	GET  /pm/phone-approvals                          what waits, for the approvers of each menu
//	POST /pm/phone-approvals/{kind}/{code}/approve    kind exception | service
//	POST /pm/phone-approvals/{kind}/{code}/reject     {note} (required)

const (
	DocException = "phone.directoryException"
	DocEmergency = "phone.emergencyContact"

	StatePending  = "pending"
	StateApproved = "approved"
	StateRejected = "rejected"
)

// inForce is the SQL condition (alias a) of a record the directory uses: approved, or saved before approvals existed.
func inForce(a string) string {
	return `coalesce(` + a + `.state, 'approved') = 'approved'`
}

// needsApproval reads the company's mode for doc (no setting: approval).
func needsApproval(ctx context.Context, db *database.DB, doc string) (bool, error) {
	var mode string
	err := db.Q(ctx).QueryRow(ctx, `SELECT mode FROM pm.approval_setting WHERE doc_key = $1`, doc).Scan(&mode)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return mode == "approval" || mode == "tiered", nil
}

// saveState is the state a save of a sensitive record takes: approved when no approval is needed or the caller
// approves on menu, else pending.
func saveState(ctx context.Context, db *database.DB, doc, menu string) (string, error) {
	need, err := needsApproval(ctx, db, doc)
	if err != nil || !need {
		return StateApproved, err
	}
	if u, ok := access.UserFrom(ctx); ok && access.Can(u, menu, "approve") {
		return StateApproved, nil
	}
	return StatePending, nil
}

var errNeedsApprover = &apperr.Error{Status: http.StatusForbidden, Code: "APPROVAL_REQUIRED",
	Message: "Data ini sudah berlaku dan termasuk perubahan yang perlu disetujui; hanya pemegang hak Approve yang dapat mengubah atau menghapusnya."}

// guardInForce refuses a change or delete of a record in force by someone who cannot approve it (approval on).
func guardInForce(ctx context.Context, db *database.DB, doc, menu string, state *string) error {
	if state != nil && *state != StateApproved {
		return nil // pending or rejected: its maker may still change it
	}
	need, err := needsApproval(ctx, db, doc)
	if err != nil || !need {
		return err
	}
	if u, ok := access.UserFrom(ctx); ok && access.Can(u, menu, "approve") {
		return nil
	}
	return errNeedsApprover
}

// setState writes the state of a saved record (table exception or service contact) with who approved it.
func setState(ctx context.Context, db *database.DB, table, id, state string) error {
	var by any
	if u, ok := access.UserFrom(ctx); ok && state == StateApproved {
		by = u.ID
	}
	_, err := db.Q(ctx).Exec(ctx, `UPDATE pm.`+table+` SET state = $2::varchar, remark = CASE WHEN $2::varchar = 'rejected' THEN remark END,
		approved_by = $3::uuid, approved_at = CASE WHEN $2::varchar = 'approved' AND $3::uuid IS NOT NULL THEN now() END WHERE id = $1`, id, state, by)
	return err
}

// Pending is a record waiting for approval.
type Pending struct {
	Kind        string    `json:"kind"` // exception | service
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Detail      string    `json:"detail"`
	RequestedBy *string   `json:"requestedBy"` // Auth user id
	RequestedAt time.Time `json:"requestedAt"`
}

var approvalKinds = map[string]struct{ table, menu, doc string }{
	"exception": {"directory_exception", "pm.directoryException", DocException},
	"service":   {"service_contact", "pm.serviceContact", DocEmergency},
}

func ApprovalRoutes(mux *http.ServeMux, db *database.DB) {
	mux.Handle("GET /pm/phone-approvals", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		u, ok := access.UserFrom(r.Context())
		if !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		out := []Pending{}
		scan := func(kind, sql string) error {
			return queryEach(r.Context(), db, sql, func(rows pgx.Rows) error {
				p := Pending{Kind: kind}
				if err := rows.Scan(&p.Code, &p.Name, &p.Detail, &p.RequestedBy, &p.RequestedAt); err != nil {
					return err
				}
				p.RequestedAt = p.RequestedAt.UTC()
				out = append(out, p)
				return nil
			})
		}
		if access.Can(u, "pm.directoryException", "approve") {
			if err := scan("exception", `SELECT x.code, e.name, CASE x.mode WHEN 'hidden' THEN 'Disembunyikan' ELSE 'Lewat ' || coalesce(v.name || ' ' || v.number, '-') END
				|| ' · ' || x.reason, coalesce(x.updated_by, x.created_by)::text, coalesce(x.updated_at, x.created_at)
				FROM pm.directory_exception x JOIN pm.employee e ON e.id = x.employee_id LEFT JOIN pm.phone_extension v ON v.id = x.via_extension_id
				WHERE x.state = 'pending' AND NOT x.is_deleted ORDER BY 5`); err != nil {
				return err
			}
		}
		if access.Can(u, "pm.serviceContact", "approve") {
			if err := scan("service", `SELECT x.code, x.name, 'Kontak darurat' || coalesce(' · ' || x.external_number, '') || coalesce(' · ' || b.name, ' · semua gedung'),
				coalesce(x.updated_by, x.created_by)::text, coalesce(x.updated_at, x.created_at)
				FROM pm.service_contact x LEFT JOIN pm.building b ON b.id = x.building_id
				WHERE x.state = 'pending' AND NOT x.is_deleted ORDER BY 5`); err != nil {
				return err
			}
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
	decide := func(approve bool) http.Handler {
		return httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
			k, ok := approvalKinds[r.PathValue("kind")]
			if !ok {
				return apperr.NotFound()
			}
			u, err := access.Require(r.Context(), k.menu, "approve")
			if err != nil {
				return err
			}
			note := ""
			if !approve {
				body, err := httpx.DecodeObject(r)
				if err != nil {
					return err
				}
				note, _ = body["note"].(string)
				note = strings.TrimSpace(note)
				if note == "" || len([]rune(note)) > 500 {
					return apperr.Validation([]apperr.Problem{{Field: "note", Message: "Alasan penolakan wajib diisi (paling banyak 500 karakter)."}})
				}
			}
			var p Pending
			err = db.InTx(r.Context(), func(ctx context.Context) error {
				var id, state string
				err := db.Q(ctx).QueryRow(ctx, `SELECT id, coalesce(state, 'approved'), name FROM pm.`+k.table+` WHERE lower(code) = lower($1) AND NOT is_deleted FOR UPDATE`,
					r.PathValue("code")).Scan(&id, &state, &p.Name)
				if errors.Is(err, pgx.ErrNoRows) {
					return apperr.NotFound()
				}
				if err != nil {
					return err
				}
				if state != StatePending {
					return apperr.Conflict("NOT_PENDING", "Data ini tidak sedang menunggu persetujuan.")
				}
				next := StateApproved
				if !approve {
					next = StateRejected
				}
				if err := setState(ctx, db, k.table, id, next); err != nil {
					return err
				}
				if !approve {
					if _, err := db.Q(ctx).Exec(ctx, `UPDATE pm.`+k.table+` SET remark = $2 WHERE id = $1`, id, "Ditolak: "+note); err != nil {
						return err
					}
				}
				p.Kind, p.Code, p.Detail = r.PathValue("kind"), strings.ToUpper(r.PathValue("code")), next
				return outbox.Writer{DB: db}.Write(ctx, outbox.Event{AggregateType: k.table, AggregateID: id, AggregateCode: p.Code,
					Type: "pm." + k.table + "." + next, Payload: map[string]any{"state": next, "note": note}, ActorID: u.ID})
			})
			if err != nil {
				return err
			}
			return httpx.JSON(w, http.StatusOK, map[string]any{"kind": p.Kind, "code": p.Code, "name": p.Name, "state": p.Detail})
		})
	}
	mux.Handle("POST /pm/phone-approvals/{kind}/{code}/approve", decide(true))
	mux.Handle("POST /pm/phone-approvals/{kind}/{code}/reject", decide(false))
}
