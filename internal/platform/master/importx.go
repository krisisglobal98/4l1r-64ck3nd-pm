package master

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"

	"alir.local/pm-service/internal/platform/access"
	"alir.local/pm-service/internal/platform/apperr"
	"alir.local/pm-service/internal/platform/httpx"
	"alir.local/pm-service/internal/platform/record"
)

// Import is how a master is filled from an Excel workbook, as accounting applications do it (Accurate, Zahir): a
// template with a "Data" sheet (one row per record under a header row), a "Petunjuk" sheet explaining each column,
// and reference sheets listing the values a column takes. Every row goes through the same Create/Update as the form,
// so the rules are the form's own. A row with a code changes that record (only the filled cells); without one it is a
// new record (the code is generated).
type Import struct {
	Columns []ImportColumn
	// Lists are the reference sheets of the template (kelompok, mata uang, akun, …).
	Lists func(ctx context.Context) ([]ImportList, error)
	// Unique are the columns no two records share (a name, an ISO code, an account number). A row repeating a stored
	// record's value (any case) is never added: the problem names that record's code, and the user chooses to fill
	// Kode with it (the row then changes that record) or to fix the file. Two rows of one file may not share it either.
	Unique []ImportUnique
	// Assemble turns the row's flat values into the form's shape before the save (columns of a primary address into
	// the address list). stored is the record the row changes, as form values (nil for a new record).
	Assemble func(v, stored record.Values) record.Values
	// Alias names the column of a form field that is not a column itself, e.g. "addresses.*.postalCode" → "Kode Pos"
	// ("*" stands for a list row).
	Alias map[string]string
	// Describe names a row in the outcome from its cells' text (by key) when it has no name of its own (a rate's name
	// is made by the system).
	Describe func(cells map[string]string) string
}

// ImportUnique is a unique column: the form value Key, stored in the table column Column. With Scope (a form key
// holding a master's code, e.g. countryCode) the value is unique only among records of the same scope: the file's rows
// are checked here; stored records too when ScopeColumn (the reference column, e.g. country_id) and ScopeTable (the
// referenced master, e.g. country) are set, else by the master's own check.
type ImportUnique struct{ Key, Column, Scope, ScopeColumn, ScopeTable string }

type ImportColumn struct {
	Header   string // as in the template's header row ("*" is added when Required)
	Key      string // the form value; "code" is the record's code (update when filled)
	Required bool   // required for a new record
	Hint     string // the Petunjuk sheet's explanation
	Example  string
	Width    float64
	// Choices make the column a drop-down in the template.
	Choices []string
	// Convert turns the cell text into the form value; a non-empty problem rejects the cell. Nil keeps the text.
	Convert func(ctx context.Context, cell string) (value any, problem string, err error)
	// Date formats the template column as a date and reads it with Date (when Convert is nil).
	Date bool
	// Text formats the template column as text, so Excel keeps leading zeros (clearing codes, account numbers).
	Text bool
}

type importKey struct{}

// Importing reports whether ctx saves a row of an Excel upload (a master that keeps a history names it as the source).
func Importing(ctx context.Context) bool { b, _ := ctx.Value(importKey{}).(bool); return b }

type ImportList struct {
	Sheet  string
	Header []string
	Rows   [][]string
}

// ImportRow is the outcome of one row of the workbook.
type ImportRow struct {
	Row      int              `json:"row"` // the sheet's row number
	Action   string           `json:"action"`
	Code     string           `json:"code,omitempty"`
	Name     string           `json:"name,omitempty"`
	Problems []apperr.Problem `json:"problems"`
}

type ImportResult struct {
	Rows      []ImportRow `json:"rows"`
	Added     int         `json:"added"`
	Updated   int         `json:"updated"`
	Failed    int         `json:"failed"`
	Committed bool        `json:"committed"`
}

const (
	dataSheet   = "Data"
	helpSheet   = "Petunjuk"
	maxRows     = 2000
	maxFileSize = 5 << 20
)

// YesNo reads Ya/Tidak (also Y/N, 1/0, true/false) as a boolean.
func YesNo(_ context.Context, s string) (any, string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ya", "y", "yes", "1", "true", "benar":
		return true, "", nil
	case "tidak", "t", "n", "no", "0", "false", "salah":
		return false, "", nil
	}
	return nil, "Isi Ya atau Tidak.", nil
}

// ByLabel reads a choice by its code or its label (any case).
func ByLabel(labels map[string]string) func(context.Context, string) (any, string, error) {
	return func(_ context.Context, s string) (any, string, error) {
		t := strings.TrimSpace(s)
		for code, label := range labels {
			if strings.EqualFold(t, code) || strings.EqualFold(t, label) {
				return code, "", nil
			}
		}
		return nil, fmt.Sprintf("\"%s\" tidak dikenal; lihat daftar di sheet Petunjuk.", t), nil
	}
}

func header(c ImportColumn) string {
	if c.Required {
		return c.Header + " *"
	}
	return c.Header
}

func normalize(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "*")))
}

// template builds the workbook a user fills.
func (s *Service[T, I]) template(ctx context.Context) (*excelize.File, error) {
	cols := s.importColumns()
	f := excelize.NewFile()
	if err := f.SetSheetName("Sheet1", dataSheet); err != nil {
		return nil, err
	}
	head, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Color: []string{"0B7A3B"}, Pattern: 1},
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true}})
	for i, c := range cols {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetCellValue(dataSheet, cell, header(c))
		w := c.Width
		if w == 0 {
			w = 18
		}
		_ = f.SetColWidth(dataSheet, col, col, w)
		if c.Text {
			if st, err := f.NewStyle(&excelize.Style{NumFmt: 49}); err == nil {
				_ = f.SetColStyle(dataSheet, col, st)
			}
		}
		if c.Date {
			fmtCode := "yyyy-mm-dd"
			if st, err := f.NewStyle(&excelize.Style{CustomNumFmt: &fmtCode}); err == nil {
				_ = f.SetColStyle(dataSheet, col, st)
			}
		}
		if len(c.Choices) > 0 {
			dv := excelize.NewDataValidation(true)
			dv.Sqref = fmt.Sprintf("%s2:%s%d", col, col, maxRows+1)
			if err := dv.SetDropList(c.Choices); err == nil {
				_ = f.AddDataValidation(dataSheet, dv)
			}
		}
	}
	last, _ := excelize.CoordinatesToCellName(len(cols), 1)
	_ = f.SetCellStyle(dataSheet, "A1", last, head)
	_ = f.SetRowHeight(dataSheet, 1, 30)
	_ = f.SetPanes(dataSheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})

	// Petunjuk: one line per column.
	if _, err := f.NewSheet(helpSheet); err != nil {
		return nil, err
	}
	bold, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	_ = f.SetSheetRow(helpSheet, "A1", &[]any{fmt.Sprintf("Template impor %s", s.Spec.Noun)})
	_ = f.SetCellStyle(helpSheet, "A1", "A1", bold)
	_ = f.SetSheetRow(helpSheet, "A2", &[]any{"Isi sheet Data mulai baris 2, satu baris satu data. Kolom bertanda * wajib untuk data baru. Kosongkan kolom Kode untuk data baru; isi Kode untuk mengubah data yang sudah ada (hanya kolom yang diisi yang diubah)."})
	_ = f.SetSheetRow(helpSheet, "A4", &[]any{"Kolom", "Wajib", "Keterangan", "Contoh"})
	_ = f.SetCellStyle(helpSheet, "A4", "D4", head)
	for i, c := range cols {
		req := ""
		if c.Required {
			req = "Ya"
		}
		hint := c.Hint
		if len(c.Choices) > 0 {
			hint = strings.TrimSpace(hint + " Pilihan: " + strings.Join(c.Choices, ", ") + ".")
		}
		_ = f.SetSheetRow(helpSheet, fmt.Sprintf("A%d", i+5), &[]any{c.Header, req, hint, c.Example})
	}
	_ = f.SetColWidth(helpSheet, "A", "A", 28)
	_ = f.SetColWidth(helpSheet, "B", "B", 8)
	_ = f.SetColWidth(helpSheet, "C", "C", 90)
	_ = f.SetColWidth(helpSheet, "D", "D", 24)

	if im := s.Spec.Import; im.Lists != nil {
		lists, err := im.Lists(ctx)
		if err != nil {
			return nil, err
		}
		for _, l := range lists {
			if _, err := f.NewSheet(l.Sheet); err != nil {
				return nil, err
			}
			row := make([]any, len(l.Header))
			for i, h := range l.Header {
				row[i] = h
			}
			_ = f.SetSheetRow(l.Sheet, "A1", &row)
			end, _ := excelize.CoordinatesToCellName(len(l.Header), 1)
			_ = f.SetCellStyle(l.Sheet, "A1", end, head)
			for r, vals := range l.Rows {
				x := make([]any, len(vals))
				for i, v := range vals {
					x[i] = v
				}
				_ = f.SetSheetRow(l.Sheet, fmt.Sprintf("A%d", r+2), &x)
			}
			endCol, _ := excelize.ColumnNumberToName(len(l.Header))
			_ = f.SetColWidth(l.Sheet, "A", endCol, 26)
		}
	}
	f.SetActiveSheet(0)
	return f, nil
}

var (
	errPreview = errors.New("import preview: roll back")
	rowIndex   = regexp.MustCompile(`\.[0-9]+\.`)
)

// importFile reads the workbook and runs every row through Create/Update in one transaction: kept only when commit
// and no row failed, rolled back otherwise (a preview).
func (s *Service[T, I]) importFile(ctx context.Context, data []byte, commit bool) (ImportResult, error) {
	im := s.Spec.Import
	cols := s.importColumns()
	res := ImportResult{Rows: []ImportRow{}}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return res, apperr.Validation([]apperr.Problem{{Field: "file", Message: "File bukan workbook Excel (.xlsx) yang dapat dibaca."}})
	}
	defer f.Close()
	sheet := dataSheet
	if idx, _ := f.GetSheetIndex(dataSheet); idx < 0 {
		sheet = f.GetSheetName(0)
	}
	// Raw values: a date cell is its serial number (read by Date), a number has no display formatting.
	rows, err := f.GetRows(sheet, excelize.Options{RawCellValue: true})
	if err != nil || len(rows) == 0 {
		return res, apperr.Validation([]apperr.Problem{{Field: "file", Message: "Sheet Data kosong; isi di bawah baris judul kolom."}})
	}
	// Columns by their header text, in whatever order the sheet has them.
	at := map[int]ImportColumn{}
	found := map[string]bool{}
	for i, h := range rows[0] {
		for _, c := range cols {
			if normalize(h) == normalize(c.Header) {
				at[i] = c
				found[c.Key] = true
			}
		}
	}
	var missing []string
	for _, c := range cols {
		if c.Required && !found[c.Key] {
			missing = append(missing, c.Header)
		}
	}
	if len(missing) > 0 {
		return res, apperr.Validation([]apperr.Problem{{Field: "file", Message: "Kolom wajib tidak ada di baris judul: " + strings.Join(missing, ", ") + ". Gunakan template terbaru."}})
	}
	if len(rows)-1 > maxRows {
		return res, apperr.Validation([]apperr.Problem{{Field: "file", Message: fmt.Sprintf("Paling banyak %d baris per file.", maxRows)}})
	}
	headerOf := map[string]string{}
	for _, c := range cols {
		headerOf[c.Key] = c.Header
	}
	if _, ok := headerOf["code"]; !ok {
		headerOf["code"] = "Kode"
	}
	seen := map[string]int{} // unique key + value (lower) → the file row that has it
	err = s.DB.InTx(ctx, func(ctx context.Context) error {
		for n, cells := range rows[1:] {
			empty := true
			for _, c := range cells {
				empty = empty && strings.TrimSpace(c) == ""
			}
			if empty {
				continue
			}
			out := ImportRow{Row: n + 2, Problems: []apperr.Problem{}}
			v := record.Values{}
			raw := map[string]string{}
			code := ""
			for i, cell := range cells {
				c, ok := at[i]
				cell = strings.TrimSpace(cell)
				if !ok || cell == "" {
					continue
				}
				raw[c.Key] = cell
				if c.Key == "code" {
					code = cell
					continue
				}
				var val any = cell
				conv := c.Convert
				if conv == nil && c.Date {
					conv = Date
				}
				if conv != nil {
					x, problem, err := conv(ctx, cell)
					if err != nil {
						return err
					}
					if problem != "" {
						out.Problems = append(out.Problems, apperr.Problem{Field: c.Header, Message: problem})
						continue
					}
					val = x
				}
				v[c.Key] = val
				if d, ok := val.(string); ok && c.Date {
					raw[c.Key] = d // the date as read, not the cell's serial number
				}
			}
			legacy, lp, marked := takeLegacy(v)
			for _, p := range lp {
				out.Problems = append(out.Problems, apperr.Problem{Field: headerOf[p.Field], Message: p.Message})
			}
			out.Action = "create"
			if code != "" {
				out.Action, out.Code = "update", code
			}
			for _, un := range im.Unique {
				val, ok := v[un.Key].(string)
				if !ok {
					continue
				}
				scope := ""
				if un.Scope != "" {
					scope, _ = v[un.Scope].(string)
				}
				problem, err := s.duplicate(ctx, un, headerOf[un.Key], val, scope, code, out.Row, seen)
				if err != nil {
					return err
				}
				if problem != "" {
					out.Problems = append(out.Problems, apperr.Problem{Field: headerOf[un.Key], Message: problem})
				}
			}
			if len(out.Problems) == 0 && im.Assemble != nil {
				var stored record.Values
				if code != "" {
					if t, err := s.Repo.Get(ctx, code, false); err == nil {
						stored = s.Spec.Values(t)
					}
				}
				v = im.Assemble(v, stored)
			}
			if len(out.Problems) == 0 {
				err := s.DB.Savepoint(ctx, func(ctx context.Context) error {
					ctx = context.WithValue(ctx, importKey{}, true)
					var t T
					var err error
					if code != "" {
						t, err = s.Update(ctx, code, v)
					} else {
						t, err = s.Create(ctx, v)
					}
					if err == nil {
						b := s.Spec.Base(&t)
						out.Code, out.Name = b.Code, b.Name
						if marked {
							if _, err = s.SetLegacy(ctx, b.Code, legacy, 0); err != nil {
								var ae *apperr.Error
								if errors.As(err, &ae) {
									if details, _ := ae.Details.(map[string]any); details != nil {
										if ps, ok := details["problems"].([]apperr.Problem); ok {
											for i := range ps {
												ps[i].Field = legacyPrefix + ps[i].Field
											}
										}
									}
								}
							}
						}
					}
					return err
				})
				var ae *apperr.Error
				switch {
				case err == nil:
				case errors.As(err, &ae):
					details, _ := ae.Details.(map[string]any)
					if ps, ok := details["problems"].([]apperr.Problem); ok {
						for _, p := range ps {
							field := headerOf[p.Field] // a Data lama column, whole key
							if field == "" {
								field = im.Alias[rowIndex.ReplaceAllString(p.Field, ".*.")]
							}
							if field == "" {
								field = headerOf[strings.SplitN(p.Field, ".", 2)[0]]
							}
							if field == "" {
								field = im.Alias[strings.SplitN(p.Field, ".", 2)[0]]
							}
							if field == "" {
								field = p.Field
							}
							out.Problems = append(out.Problems, apperr.Problem{Field: field, Message: p.Message})
						}
					} else if ae.Status == http.StatusNotFound && code != "" {
						out.Problems = append(out.Problems, apperr.Problem{Field: headerOf["code"], Message: fmt.Sprintf("%s %s tidak ditemukan. Kosongkan kolom Kode untuk data baru, atau periksa kodenya.", s.Spec.Noun, code)})
					} else {
						out.Problems = append(out.Problems, apperr.Problem{Field: headerOf["code"], Message: ae.Message})
					}
				default:
					return err
				}
			}
			if out.Name == "" {
				if s, ok := v["name"].(string); ok {
					out.Name = s
				} else if im.Describe != nil {
					out.Name = im.Describe(raw)
				}
			}
			if len(out.Problems) > 0 {
				res.Failed++
			} else if out.Action == "create" {
				res.Added++
			} else {
				res.Updated++
			}
			res.Rows = append(res.Rows, out)
		}
		if !commit || res.Failed > 0 {
			return errPreview
		}
		return nil
	})
	if errors.Is(err, errPreview) {
		// Nothing was kept: a new record's code would be taken again on the real save, so it is not shown.
		for i := range res.Rows {
			if res.Rows[i].Action == "create" {
				res.Rows[i].Code = ""
			}
		}
		return res, nil
	}
	if err != nil {
		return res, err
	}
	res.Committed = true
	return res, nil
}

// duplicate is the problem of a row whose unique value is taken: by a stored record (other than the row's own, when
// it has a code), or by an earlier row of the file. A row joins seen only when its value passes, so a rejected row does
// not block the rows after it; rows saved earlier in the transaction are caught by seen, so a stored code it names
// always exists.
func (s *Service[T, I]) duplicate(ctx context.Context, un ImportUnique, header, value, scope, code string, row int, seen map[string]int) (string, error) {
	key := strings.ToLower(strings.TrimSpace(value))
	if key == "" {
		return "", nil
	}
	seenKey := un.Key + "\x00" + strings.ToLower(scope) + "\x00" + key
	if r, ok := seen[seenKey]; ok {
		return fmt.Sprintf("%s \"%s\" sama dengan baris %d di file ini. Satukan kedua baris atau ganti salah satu.", header, value, r), nil
	}
	if un.Scope != "" && un.ScopeColumn == "" {
		seen[seenKey] = row
		return "", nil
	}
	q, args := `SELECT code FROM pm.`+s.Spec.Table+` WHERE lower(btrim(`+un.Column+`)) = $1 AND NOT is_deleted AND lower(code) <> lower($2)`, []any{key, code}
	if un.Scope != "" {
		q += ` AND ` + un.ScopeColumn + ` = (SELECT id FROM pm.` + un.ScopeTable + ` WHERE lower(code) = lower($3) AND NOT is_deleted)`
		args = append(args, scope)
	}
	var other string
	err := s.DB.Q(ctx).QueryRow(ctx, q+` ORDER BY code LIMIT 1`, args...).Scan(&other)
	noun := strings.ToLower(s.Spec.Noun)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		seen[seenKey] = row
		return "", nil
	case err != nil:
		return "", err
	case code == "":
		return fmt.Sprintf("%s \"%s\" sudah ada pada %s %s; baris ini tidak ditambahkan. Untuk mengubah data itu dengan isi file, isi kolom Kode dengan %s. Bila ini data lain, ganti %s lalu upload ulang.",
			header, value, noun, other, other, strings.ToLower(header)), nil
	}
	return fmt.Sprintf("%s \"%s\" sudah dipakai %s %s. Ganti %s lalu upload ulang.", header, value, noun, other, strings.ToLower(header)), nil
}

// importRoutes registers GET {base}/template.xlsx and POST {base}/upload?commit=true (the workbook as the body).
func importRoutes[T, I any](mux *http.ServeMux, base string, s *Service[T, I]) {
	mux.Handle("GET "+base+"/template.xlsx", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := access.Require(r.Context(), s.Spec.Menu, "upload"); err != nil {
			return err
		}
		f, err := s.template(r.Context())
		if err != nil {
			return err
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="template-%s.xlsx"`, strings.ReplaceAll(strings.ToLower(s.Spec.Noun), " ", "-")))
		return f.Write(w)
	}))
	mux.Handle("POST "+base+"/upload", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		u, err := access.Require(r.Context(), s.Spec.Menu, "upload")
		if err != nil {
			return err
		}
		if err := s.writable(r.Context(), u); err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, maxFileSize+1))
		if err != nil {
			return err
		}
		if len(data) > maxFileSize {
			return apperr.Validation([]apperr.Problem{{Field: "file", Message: "File paling besar 5 MB."}})
		}
		res, err := s.importFile(r.Context(), data, r.URL.Query().Get("commit") == "true")
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, res)
	}))
}
