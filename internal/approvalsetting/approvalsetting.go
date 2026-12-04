// Package approvalsetting is Portal Master's Pengaturan Persetujuan: per tenant, how each document of a module is
// finalized. It only picks the mode; who approves under the tiered mode is Aturan Approval / Approval Custom /
// Delegasi (approvalrule, customflow, delegation), run by the approval engine (not built yet).
//
//	GET /pm/approval-settings         every document with its mode
//	GET /pm/approval-settings/{doc}   one document (modules read their mode here)
//	PUT /pm/approval-settings/{doc}   {mode} (right pm.systemParameter update)
package approvalsetting

import (
	"context"
	"net/http"
	"slices"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// Modes of a document.
const (
	Final    = "final"    // Langsung final: saved is final, no draft, no approval (may be incomplete)
	Draft    = "draft"    // Draft lalu final: finalized by its maker, no approval
	Approval = "approval" // Persetujuan sederhana: submitted, approved by a holder of the approve right
	Tiered   = "tiered"   // Berjenjang: the approval engine (not available yet)
)

// ModeInfo is a mode as the settings page shows it, with whether a tenant may choose it now.
type ModeInfo struct {
	Value     string `json:"value"`
	Label     string `json:"label"`
	Hint      string `json:"hint"`
	Available bool   `json:"available"`
}

// Modes in order.
var Modes = []ModeInfo{
	{Final, "Langsung final", "Disimpan langsung final: tanpa draft dan tanpa persetujuan; boleh belum lengkap.", true},
	{Draft, "Draft lalu final", "Disimpan sebagai draft, lalu diselesaikan pembuatnya; tanpa persetujuan.", true},
	{Approval, "Persetujuan sederhana", "Draft, diajukan, lalu disetujui pemegang hak approve di menunya.", true},
	{Tiered, "Berjenjang", "Disetujui bertingkat sesuai Aturan Approval / Approval Custom; menunggu modul approval berjenjang.", false},
}

// Doc is a document whose finalizing a tenant sets.
type Doc struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Module string `json:"module"`
	Desc   string `json:"desc"`
	Mode   string `json:"mode"`
}

// Docs are the documents, by module.
var Docs = []Doc{
	{Key: "ff.pricing", Name: "Pricing", Module: "Freight Forwarding", Desc: "Biaya beli per pricing."},
	{Key: "ff.marketing", Name: "Marketing", Module: "Freight Forwarding", Desc: "Harga jual, Bill To, dan term of payment."},
	{Key: "ff.invoice", Name: "Invoice", Module: "Freight Forwarding", Desc: "Tagihan biaya jual dengan PPN."},
	{Key: "ff.invoiceReimbursement", Name: "Invoice Reimbursement", Module: "Freight Forwarding", Desc: "Tagihan penggantian biaya."},
	{Key: "ff.vendorBill", Name: "Vendor Bill", Module: "Freight Forwarding", Desc: "Tagihan vendor atas biaya beli."},
	{Key: "ff.receivablePayment", Name: "Receivables Payment", Module: "Freight Forwarding", Desc: "Pembayaran dari customer."},
	{Key: "ff.payablePayment", Name: "Payables Payment", Module: "Freight Forwarding", Desc: "Pembayaran ke vendor."},
	{Key: "ff.depositRefund", Name: "Refund Deposit", Module: "Freight Forwarding", Desc: "Pengembalian deposit customer."},
	{Key: "em.registration", Name: "Pendaftaran Karyawan", Module: "Employee Management",
		Desc: "Calon karyawan baru. Dengan persetujuan: kode Karyawan terbit dan karyawan aktif pada tanggal mulai setelah disetujui."},
	{Key: "em.assignment", Name: "Perubahan Penugasan", Module: "Employee Management",
		Desc: "Mutasi, rotasi, promosi, demosi, penugasan sementara. Dengan persetujuan: berlaku pada tanggal efektif setelah disetujui."},
	{Key: "em.status", Name: "Perubahan Status Kepegawaian", Module: "Employee Management",
		Desc: "Pengangkatan tetap, perpanjangan kontrak, akhir masa percobaan. Dengan persetujuan: berlaku setelah disetujui."},
	{Key: "em.exit", Name: "Berakhirnya Hubungan Kerja", Module: "Employee Management",
		Desc: "Pengunduran diri, akhir kontrak, PHK, pensiun, meninggal dunia. Dengan persetujuan: offboarding dimulai setelah disetujui."},
	{Key: "phone.directoryException", Name: "Pengecualian Direktori", Module: "Phone Extension",
		Desc: "Menyembunyikan karyawan dari direktori atau menghubunginya lewat ekstensi lain. Dengan persetujuan: berlaku setelah disetujui pemegang hak approve; Langsung final atau Draft: langsung berlaku."},
	{Key: "phone.emergencyContact", Name: "Kontak Darurat", Module: "Phone Extension",
		Desc: "Kontak Layanan bertanda darurat (mis. 118, Damkar, Security). Dengan persetujuan: tampil di direktori setelah disetujui; Langsung final atau Draft: langsung tampil."},
}

func docOf(key string) (Doc, bool) {
	i := slices.IndexFunc(Docs, func(d Doc) bool { return d.Key == key })
	if i < 0 {
		return Doc{}, false
	}
	return Docs[i], true
}

func load(ctx context.Context, db *database.DB) (map[string]string, error) {
	rows, err := db.Q(ctx).Query(ctx, `SELECT doc_key, mode FROM pm.approval_setting`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, m string
		if err := rows.Scan(&k, &m); err != nil {
			return nil, err
		}
		out[k] = m
	}
	return out, rows.Err()
}

func withMode(d Doc, st map[string]string) Doc {
	d.Mode = Approval
	if m, ok := st[d.Key]; ok {
		d.Mode = m
	}
	return d
}

// Routes registers the settings.
func Routes(mux *http.ServeMux, db *database.DB) {
	signedIn := func(r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		return nil
	}
	mux.Handle("GET /pm/approval-settings", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := signedIn(r); err != nil {
			return err
		}
		var out []Doc
		err := db.InTx(r.Context(), func(ctx context.Context) error {
			st, err := load(ctx, db)
			for _, d := range Docs {
				out = append(out, withMode(d, st))
			}
			return err
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, map[string]any{"docs": out, "modes": Modes})
	}))
	mux.Handle("GET /pm/approval-settings/{doc}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := signedIn(r); err != nil {
			return err
		}
		d, ok := docOf(r.PathValue("doc"))
		if !ok {
			return apperr.NotFound()
		}
		err := db.InTx(r.Context(), func(ctx context.Context) error {
			st, err := load(ctx, db)
			d = withMode(d, st)
			return err
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, d)
	}))
	mux.Handle("PUT /pm/approval-settings/{doc}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		u, err := access.Require(r.Context(), "pm.systemParameter", "update")
		if err != nil {
			return err
		}
		d, ok := docOf(r.PathValue("doc"))
		if !ok {
			return apperr.NotFound()
		}
		body, err := httpx.DecodeObject(r)
		if err != nil {
			return err
		}
		m, _ := body["mode"].(string)
		i := slices.IndexFunc(Modes, func(x ModeInfo) bool { return x.Value == m })
		switch {
		case i < 0:
			return apperr.Validation(record.Problems{{Field: "mode", Message: "Mode: final, draft, approval, atau tiered."}})
		case !Modes[i].Available:
			return apperr.Validation(record.Problems{{Field: "mode", Message: "Persetujuan berjenjang belum tersedia: modul approval berjenjang belum dibuat."}})
		}
		err = db.InTx(r.Context(), func(ctx context.Context) error {
			q := db.Q(ctx)
			if m == Approval {
				if _, err := q.Exec(ctx, `DELETE FROM pm.approval_setting WHERE doc_key = $1`, d.Key); err != nil {
					return err
				}
			} else if _, err := q.Exec(ctx, `INSERT INTO pm.approval_setting (doc_key, mode, updated_by) VALUES ($1, $2, $3)
				ON CONFLICT (tenant_id, doc_key) DO UPDATE SET mode = EXCLUDED.mode, updated_by = EXCLUDED.updated_by, updated_at = now()`, d.Key, m, u.ID); err != nil {
				return err
			}
			d.Mode = m
			return outbox.Writer{DB: db}.Write(ctx, outbox.Event{AggregateType: "approval_setting", AggregateID: u.TenantID, AggregateCode: d.Key,
				Type: "pm.approval_setting.updated", Payload: d, ActorID: u.ID})
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, d)
	}))
}
