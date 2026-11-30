// Package formsetting is "Pengaturan Form": per tenant, which fields of a module's form show, are required or hidden
// (Tampil / Wajib / Sembunyi). The forms and their fields are fixed here (Forms); the tenant's choices are kept in
// pm.form_setting only where they depart from a field's default. Core fields — those a module cannot work without,
// e.g. the Operation job's date, ports and customer — are locked: always shown and required.
//
// GET /pm/form-settings and GET /pm/form-settings/{form} are open to every signed-in user of the tenant (the modules
// shape their forms and check required fields with them); PUT /pm/form-settings/{form} needs the right to change
// System Parameters (menu pm.systemParameter, Ubah).
package formsetting

import (
	"context"
	"fmt"
	"net/http"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/database"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/outbox"
	"alir.local/pm-service/internal/platform/record"
)

// Modes of a field.
const (
	Show     = "show"
	Required = "required"
	Hidden   = "hidden"
)

var modes = map[string]bool{Show: true, Required: true, Hidden: true}

// Field is one field of a form.
type Field struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Group  string `json:"group"`
	Locked bool   `json:"locked"` // core: always shown and required
	Mode   string `json:"mode"`   // the tenant's (the default until changed)
}

// Form is a module's form whose fields a tenant may set.
type Form struct {
	Key    string  `json:"key"`
	Name   string  `json:"name"`
	Module string  `json:"module"`
	Fields []Field `json:"fields,omitempty"`
}

// Forms are the forms that can be set, with their fields and default modes. Keys are those the form sends.
var Forms = []Form{
	{Key: "ff.operation", Name: "Operation (Freight Forwarding)", Module: "freight-forwarding", Fields: []Field{
		{Key: "jobDate", Label: "Date", Group: "Informasi job", Locked: true, Mode: Required},
		{Key: "jobType", Label: "Jenis job", Group: "Informasi job", Mode: Show},
		{Key: "freightType", Label: "Freight Type", Group: "Informasi job", Mode: Show},
		{Key: "serviceTypeCode", Label: "Layanan", Group: "Informasi job", Mode: Show},
		{Key: "incotermCode", Label: "Incoterm", Group: "Informasi job", Mode: Show},
		{Key: "salesPersonCode", Label: "Marketing", Group: "Informasi job", Mode: Show},
		{Key: "customers", Label: "Customer", Group: "Customer", Locked: true, Mode: Required},
		{Key: "originPortCode", Label: "Port of Origin", Group: "Rute & jadwal", Locked: true, Mode: Required},
		{Key: "dischargePortCode", Label: "Port of Discharging", Group: "Rute & jadwal", Locked: true, Mode: Required},
		{Key: "vessel", Label: "Vessel", Group: "Rute & jadwal", Mode: Show},
		{Key: "voyage", Label: "Voyage", Group: "Rute & jadwal", Mode: Show},
		{Key: "etd", Label: "Estimate Time Departure", Group: "Rute & jadwal", Mode: Show},
		{Key: "eta", Label: "Estimate Time Arrival", Group: "Rute & jadwal", Mode: Show},
		{Key: "stuffingDate", Label: "Stuffing Date", Group: "Rute & jadwal", Mode: Show},
		{Key: "shipperCode", Label: "Shipper", Group: "Pihak pengiriman", Mode: Show},
		{Key: "consigneeCode", Label: "Consignee", Group: "Pihak pengiriman", Mode: Show},
		{Key: "notifyPartyCode", Label: "Notify party", Group: "Pihak pengiriman", Mode: Show},
		{Key: "agentCode", Label: "Agen", Group: "Pihak pengiriman", Mode: Show},
		{Key: "carrierCode", Label: "Pelayaran / maskapai", Group: "Pihak pengiriman", Mode: Show},
		{Key: "commodityCode", Label: "Komoditas", Group: "Muatan", Mode: Show},
		{Key: "grossWeightKg", Label: "Berat kotor (kg)", Group: "Muatan", Mode: Show},
		{Key: "volumeCbm", Label: "Volume (m³)", Group: "Muatan", Mode: Show},
		{Key: "descriptionOfGoods", Label: "Description of Goods", Group: "Muatan", Mode: Show},
		{Key: "stuffingNote", Label: "Stuffing Note", Group: "Muatan", Mode: Show},
		{Key: "documents", Label: "Items (dokumen)", Group: "Items", Mode: Show},
		{Key: "parties", Label: "Party / Meas", Group: "Party / Meas", Mode: Show},
		{Key: "charges", Label: "Detail of Charges", Group: "Detail of Charges", Mode: Show},
		{Key: "operationRemarks", Label: "Operation Remarks", Group: "Catatan", Mode: Show},
		{Key: "instruction", Label: "Instruction", Group: "Catatan", Mode: Show},
	}},
	// Pricing: a line keeps what a cost needs (checked when the pricing is submitted, as are the required fields).
	{Key: "ff.pricing", Name: "Pricing (Freight Forwarding)", Module: "freight-forwarding", Fields: []Field{
		{Key: "lines", Label: "Detail of Charges", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.chargeCode", Label: "Biaya", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.vendorCode", Label: "Vendor", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.qty", Label: "Qty", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.currencyCode", Label: "Mata uang", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.unitPrice", Label: "Harga satuan", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.exchangeRate", Label: "Kurs", Group: "Detail of Charges", Locked: true, Mode: Required},
		{Key: "lines.unitCode", Label: "Unit", Group: "Detail of Charges", Mode: Show},
		{Key: "lines.pphCode", Label: "PPh", Group: "Detail of Charges", Mode: Show},
		{Key: "remarks", Label: "Pricing Remarks", Group: "Catatan", Mode: Show},
		{Key: "instruction", Label: "Instruction", Group: "Catatan", Mode: Show},
	}},
}

func formOf(key string) (Form, bool) {
	for _, f := range Forms {
		if f.Key == key {
			return f, true
		}
	}
	return Form{}, false
}

// load is a form with the tenant's modes.
func load(ctx context.Context, db *database.DB, f Form) (Form, error) {
	rows, err := db.Q(ctx).Query(ctx, `SELECT field_key, mode FROM pm.form_setting WHERE form_key = $1`, f.Key)
	if err != nil {
		return f, err
	}
	defer rows.Close()
	set := map[string]string{}
	for rows.Next() {
		var k, m string
		if err := rows.Scan(&k, &m); err != nil {
			return f, err
		}
		set[k] = m
	}
	out := f
	out.Fields = make([]Field, len(f.Fields))
	for i, x := range f.Fields {
		if m, ok := set[x.Key]; ok && !x.Locked {
			x.Mode = m
		}
		out.Fields[i] = x
	}
	return out, rows.Err()
}

// Routes registers the form settings.
func Routes(mux *http.ServeMux, db *database.DB) {
	signedIn := func(r *http.Request) error {
		if _, ok := access.UserFrom(r.Context()); !ok {
			return &apperr.Error{Status: http.StatusUnauthorized, Code: "SIGNED_OUT", Message: "Sesi tidak ditemukan. Silakan masuk kembali."}
		}
		return nil
	}
	mux.Handle("GET /pm/form-settings", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := signedIn(r); err != nil {
			return err
		}
		out := make([]Form, len(Forms))
		for i, f := range Forms {
			out[i] = Form{Key: f.Key, Name: f.Name, Module: f.Module}
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
	mux.Handle("GET /pm/form-settings/{form}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := signedIn(r); err != nil {
			return err
		}
		f, ok := formOf(r.PathValue("form"))
		if !ok {
			return apperr.NotFound()
		}
		var out Form
		err := db.InTx(r.Context(), func(ctx context.Context) error {
			var err error
			out, err = load(ctx, db, f)
			return err
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
	mux.Handle("PUT /pm/form-settings/{form}", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		u, err := access.Require(r.Context(), "pm.systemParameter", "update")
		if err != nil {
			return err
		}
		f, ok := formOf(r.PathValue("form"))
		if !ok {
			return apperr.NotFound()
		}
		body, err := httpx.DecodeObject(r)
		if err != nil {
			return err
		}
		raw, _ := body["fields"].(map[string]any)
		if raw == nil {
			return apperr.Validation(record.Problems{{Field: "fields", Message: "Kirim fields berupa {kunci: show | required | hidden}."}})
		}
		known := map[string]Field{}
		for _, x := range f.Fields {
			known[x.Key] = x
		}
		var p record.Problems
		want := map[string]string{}
		for k, v := range raw {
			m, _ := v.(string)
			x, ok := known[k]
			switch {
			case !ok:
				p.Add("fields."+k, fmt.Sprintf("Field %s tidak ada di form %s.", k, f.Name))
			case !modes[m]:
				p.Add("fields."+k, fmt.Sprintf("%s: pilih Tampil, Wajib, atau Sembunyi.", x.Label))
			case x.Locked && m != Required:
				p.Add("fields."+k, fmt.Sprintf("%s adalah field inti: selalu tampil dan wajib.", x.Label))
			default:
				want[k] = m
			}
		}
		if len(p) > 0 {
			return apperr.Validation(p)
		}
		var out Form
		err = db.InTx(r.Context(), func(ctx context.Context) error {
			q := db.Q(ctx)
			for k, m := range want {
				x := known[k]
				if x.Locked {
					continue
				}
				if m == x.Mode { // the default: no row
					if _, err := q.Exec(ctx, `DELETE FROM pm.form_setting WHERE form_key = $1 AND field_key = $2`, f.Key, k); err != nil {
						return err
					}
					continue
				}
				if _, err := q.Exec(ctx, `INSERT INTO pm.form_setting (form_key, field_key, mode, updated_by) VALUES ($1, $2, $3, $4)
					ON CONFLICT (tenant_id, form_key, field_key) DO UPDATE SET mode = excluded.mode, updated_at = now(), updated_by = excluded.updated_by`,
					f.Key, k, m, u.ID); err != nil {
					return err
				}
			}
			var err error
			if out, err = load(ctx, db, f); err != nil {
				return err
			}
			return outbox.Writer{DB: db}.Write(ctx, outbox.Event{AggregateType: "form_setting", AggregateID: u.TenantID, AggregateCode: f.Key,
				Type: "pm.form_setting.updated", Payload: out, ActorID: u.ID})
		})
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, out)
	}))
}
