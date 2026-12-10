package master

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// Data lama: a record kept as an old system wrote it, so migrated transactions show it unchanged (pm.legacy_mark,
// one table for every master). New data is steered to the right record: pending still lets a form choose it with a
// warning naming the replacement, replaced refuses it, accepted makes it a normal record again (the mark stays for
// history). Every master registered with Routes has it: GET {base}/legacy-marks and PUT {base}/{code}/legacy.

// Legacy statuses.
const (
	LegacyPending  = "pending"
	LegacyAccepted = "accepted"
	LegacyReplaced = "replaced"
)

// LegacyLabels name the statuses as the form and the Excel template show them.
var LegacyLabels = map[string]string{LegacyPending: "Belum diputuskan", LegacyAccepted: "Diakui", LegacyReplaced: "Diganti"}

// LegacyMark is the mark of one record of a master.
type LegacyMark struct {
	Code            string     `json:"code"`
	Name            string     `json:"name"`
	Status          string     `json:"status"`
	ReplacementCode *string    `json:"replacementCode"`
	ReplacementName *string    `json:"replacementName"`
	Source          *string    `json:"source"`
	SourceRef       *string    `json:"sourceRef"`
	Note            *string    `json:"note"`
	Version         int        `json:"version"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       *time.Time `json:"updatedAt"`
	UpdatedBy       *string    `json:"updatedBy"`
}

// LegacyInput is a change of a record's mark.
type LegacyInput struct {
	Status          string
	ReplacementCode *string
	Source          *string
	SourceRef       *string
	Note            *string
}

func (s *Service[T, I]) legacySelect(where string) string {
	t := "pm." + s.Spec.Table
	return `SELECT r.code, r.name, m.status, x.code, x.name, m.source, m.source_ref, m.note, m.version, m.created_at, m.updated_at, m.updated_by::text
		FROM pm.legacy_mark m JOIN ` + t + ` r ON r.id = m.record_id AND NOT r.is_deleted
		LEFT JOIN ` + t + ` x ON x.id = m.replacement_id
		WHERE m.master_table = $1` + where
}

func scanLegacy(row pgx.Row) (LegacyMark, error) {
	var m LegacyMark
	err := row.Scan(&m.Code, &m.Name, &m.Status, &m.ReplacementCode, &m.ReplacementName, &m.Source, &m.SourceRef, &m.Note, &m.Version, &m.CreatedAt, &m.UpdatedAt, &m.UpdatedBy)
	m.CreatedAt = m.CreatedAt.UTC() // times leave the service in UTC
	if m.UpdatedAt != nil {
		u := m.UpdatedAt.UTC()
		m.UpdatedAt = &u
	}
	return m, err
}

// LegacyMarks lists the marked records of the master.
func (s *Service[T, I]) LegacyMarks(ctx context.Context) ([]LegacyMark, error) {
	if _, err := access.Require(ctx, s.Spec.Menu, "read"); err != nil {
		return nil, err
	}
	return Rows(ctx, s.DB, scanLegacy, s.legacySelect(` ORDER BY r.code`), s.Spec.Table)
}

// legacyOf is the mark of the record id (nil: not marked).
func (s *Service[T, I]) legacyOf(ctx context.Context, id string) (*LegacyMark, error) {
	m, err := One(ctx, s.DB, scanLegacy, s.legacySelect(` AND m.record_id = $2::uuid`), s.Spec.Table, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return &m, err
}

// withLegacy is the record as JSON with its mark under "legacy".
func withLegacy(t any, m *LegacyMark) any {
	b, err := json.Marshal(t)
	if err != nil {
		return t
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil {
		return t
	}
	out["legacy"] = m
	return out
}

// ParseLegacy reads a mark's form values.
func ParseLegacy(v record.Values) (LegacyInput, record.Problems) {
	var p record.Problems
	in := LegacyInput{Status: record.Choice(v, "status", "Status data lama", []string{LegacyPending, LegacyAccepted, LegacyReplaced}, &p)}
	in.ReplacementCode = record.OptionalText(v, "replacementCode", "Pengganti disarankan", 40, &p)
	in.Source = record.OptionalText(v, "source", "Sumber data lama", 60, &p)
	in.SourceRef = record.OptionalText(v, "sourceRef", "Referensi di data lama", 200, &p)
	in.Note = record.OptionalText(v, "note", "Catatan data lama", 500, &p)
	if in.Status == LegacyReplaced && in.ReplacementCode == nil && !p.Has("replacementCode") {
		p.Add("replacementCode", "Data lama yang diganti wajib menyebut penggantinya.")
	}
	return in, p
}

// SetLegacy marks the record code as data lama (or changes its mark); want is the mark's version the user saw (0:
// not checked). It runs in the caller's transaction when there is one.
func (s *Service[T, I]) SetLegacy(ctx context.Context, code string, in LegacyInput, want int) (LegacyMark, error) {
	var saved LegacyMark
	u, err := access.Require(ctx, s.Spec.Menu, "update")
	if err != nil {
		return saved, err
	}
	if s.Spec.Locked != nil {
		if err := s.Spec.Locked(ctx, u); err != nil {
			return saved, err
		}
	}
	if !record.LookupKey(code) {
		return saved, apperr.NotFound()
	}
	err = s.DB.InTx(ctx, func(ctx context.Context) error {
		t := "pm." + s.Spec.Table
		var id, name string
		if err := s.DB.Q(ctx).QueryRow(ctx, `SELECT id::text, name FROM `+t+` WHERE lower(code) = lower($1) AND NOT is_deleted FOR UPDATE`, code).Scan(&id, &name); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound()
			}
			return err
		}
		var p record.Problems
		var replacement *string
		if in.ReplacementCode != nil {
			var rid, rstatus string
			err := s.DB.Q(ctx).QueryRow(ctx, `SELECT r.id::text, coalesce(m.status, '') FROM `+t+` r
				LEFT JOIN pm.legacy_mark m ON m.master_table = $2 AND m.record_id = r.id
				WHERE lower(r.code) = lower($1) AND NOT r.is_deleted`, *in.ReplacementCode, s.Spec.Table).Scan(&rid, &rstatus)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				p.Add("replacementCode", fmt.Sprintf("%s %s tidak ditemukan.", s.Spec.Noun, *in.ReplacementCode))
			case err != nil:
				return err
			case rid == id:
				p.Add("replacementCode", "Pengganti tidak boleh data itu sendiri.")
			case rstatus == LegacyReplaced:
				p.Add("replacementCode", fmt.Sprintf("%s %s sendiri sudah diganti; tunjuk data yang dipakai sekarang.", s.Spec.Noun, *in.ReplacementCode))
			default:
				replacement = &rid
			}
		}
		if in.Status == LegacyReplaced {
			var users string
			if err := s.DB.Q(ctx).QueryRow(ctx, `SELECT coalesce(string_agg(r.code, ', ' ORDER BY r.code), '') FROM pm.legacy_mark m
				JOIN `+t+` r ON r.id = m.record_id WHERE m.master_table = $1 AND m.replacement_id = $2::uuid AND m.status <> 'accepted'`, s.Spec.Table, id).Scan(&users); err != nil {
				return err
			}
			if users != "" {
				p.Add("status", fmt.Sprintf("%s %s menjadi pengganti data lama %s; pindahkan pengganti mereka lebih dulu.", s.Spec.Noun, code, users))
			}
		}
		if len(p) > 0 {
			return apperr.Validation(p)
		}
		var version int
		err := s.DB.Q(ctx).QueryRow(ctx, `SELECT version FROM pm.legacy_mark WHERE master_table = $1 AND record_id = $2::uuid FOR UPDATE`, s.Spec.Table, id).Scan(&version)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			_, err = s.DB.Q(ctx).Exec(ctx, `INSERT INTO pm.legacy_mark (master_table, record_id, status, replacement_id, source, source_ref, note, created_by)
				VALUES ($1, $2::uuid, $3, $4::uuid, $5, $6, $7, $8::uuid)`, s.Spec.Table, id, in.Status, replacement, in.Source, in.SourceRef, in.Note, u.ID)
		case err != nil:
			return err
		case want > 0 && want != version:
			return apperr.Conflict("STALE", fmt.Sprintf("Tanda data lama %s %s sudah diubah pengguna lain. Muat ulang, lalu ulangi perubahan Anda.", s.Spec.Noun, name))
		default:
			_, err = s.DB.Q(ctx).Exec(ctx, `UPDATE pm.legacy_mark SET status = $3, replacement_id = $4::uuid, source = $5, source_ref = $6, note = $7,
				updated_at = now(), updated_by = $8::uuid, version = version + 1 WHERE master_table = $1 AND record_id = $2::uuid`,
				s.Spec.Table, id, in.Status, replacement, in.Source, in.SourceRef, in.Note, u.ID)
		}
		if err != nil {
			return err
		}
		if saved, err = One(ctx, s.DB, scanLegacy, s.legacySelect(` AND m.record_id = $2::uuid`), s.Spec.Table, id); err != nil {
			return err
		}
		return s.Events.Write(ctx, outbox.Event{AggregateType: s.Spec.Table, AggregateID: id, AggregateCode: saved.Code,
			Type: "pm." + s.Spec.Table + ".legacy", Payload: saved, ActorID: u.ID})
	})
	return saved, err
}

// legacyRoutes registers GET {base}/legacy-marks and PUT {base}/{code}/legacy.
func legacyRoutes[T, I any](mux *http.ServeMux, base string, s *Service[T, I]) {
	mux.Handle("GET "+base+"/legacy-marks", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.LegacyMarks(r.Context())
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, list)
	}))
	mux.Handle("PUT "+base+"/{code}/legacy", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		body, err := httpx.DecodeObject(r)
		if err != nil {
			return err
		}
		v := record.Values(body)
		in, p := ParseLegacy(v)
		want, _ := record.ExpectedVersion(v, &p)
		if len(p) > 0 {
			return apperr.Validation(p)
		}
		m, err := s.SetLegacy(r.Context(), r.PathValue("code"), in, want)
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, m)
	}))
}

// Data lama in the Excel import: every master's template ends with these columns. A row whose "Data Lama" is filled
// marks its record after the save, in the same transaction.
const legacyPrefix = "legacy."

func legacyColumns() []ImportColumn {
	return []ImportColumn{
		{Header: "Data Lama", Key: legacyPrefix + "status", Choices: Labels([]string{LegacyPending, LegacyAccepted, LegacyReplaced}, LegacyLabels), Convert: ByLabel(LegacyLabels),
			Hint: "Isi hanya untuk data dari sistem lama yang ditulis tidak baku: Belum diputuskan (masih bisa dipilih dengan peringatan), Diakui (dianggap data normal), Diganti (data baru tidak boleh memilihnya). Kosong: tanda data lama tidak diubah.", Example: "Belum diputuskan", Width: 16},
		{Header: "Pengganti Disarankan", Key: legacyPrefix + "replacementCode", Text: true, Hint: "Kode data yang benar untuk data baru (master yang sama). Wajib bila Data Lama = Diganti.", Width: 14},
		{Header: "Sumber Data Lama", Key: legacyPrefix + "source", Hint: "Sistem asalnya, mis. MRPOS.", Example: "MRPOS", Width: 12},
		{Header: "Referensi Data Lama", Key: legacyPrefix + "sourceRef", Hint: "Apa data itu di sistem lama, mis. UnitParty ID 7 atau kode CS-01527.", Width: 20},
		{Header: "Catatan Data Lama", Key: legacyPrefix + "note", Hint: "Penjelasan untuk pengguna, maks. 500 karakter.", Width: 40},
	}
}

// importColumns are the master's own import columns followed by the Data lama columns.
func (s *Service[T, I]) importColumns() []ImportColumn {
	return append(append([]ImportColumn{}, s.Spec.Import.Columns...), legacyColumns()...)
}

// takeLegacy moves the Data lama cells out of a row's values; ok when the row sets a mark (problems name the form keys).
func takeLegacy(v record.Values) (LegacyInput, record.Problems, bool) {
	lv := record.Values{}
	for k, x := range v {
		if strings.HasPrefix(k, legacyPrefix) {
			lv[strings.TrimPrefix(k, legacyPrefix)] = x
			delete(v, k)
		}
	}
	if len(lv) == 0 {
		return LegacyInput{}, nil, false
	}
	if _, ok := lv["status"]; !ok {
		lv["status"] = LegacyPending
	}
	in, p := ParseLegacy(lv)
	for i := range p {
		p[i].Field = legacyPrefix + p[i].Field
	}
	return in, p, true
}
