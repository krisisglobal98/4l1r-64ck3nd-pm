package employeeservice

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Field is one input of a service's form, as Employee Self Service draws it and checks it.
type Field struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // text | textarea | choice | date | number | file
	Required bool     `json:"required"`
	Choices  []string `json:"choices,omitempty"`
}

// FieldTypes by the word HR writes in the form spec (and the Excel column).
var FieldTypes = map[string]string{"teks": "text", "paragraf": "textarea", "pilihan": "choice", "tanggal": "date", "angka": "number", "berkas": "file"}

var typeWords = map[string]string{"text": "teks", "textarea": "paragraf", "choice": "pilihan", "date": "tanggal", "number": "angka", "file": "berkas"}

// Limits of a form.
const (
	MaxFields   = 15
	MaxLabel    = 80
	MaxChoices  = 20
	MaxTemplate = 4000
)

// ParseForm reads the form spec: one field per line, "Label | jenis | wajib | pilihan 1; pilihan 2", e.g.
//
//	Tujuan surat | pilihan | wajib | Pengajuan KPR; Pengajuan visa; Lainnya
//	Lembaga tujuan | teks
//
// jenis is teks, paragraf, pilihan, tanggal, angka or berkas (default teks); the third part is "wajib" or empty. The
// answer is the fields, or the problem of the first wrong line.
func ParseForm(spec string) ([]Field, string) {
	out := []Field{}
	keys := map[string]int{}
	for i, line := range strings.Split(strings.ReplaceAll(spec, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "|")
		for j := range parts {
			parts[j] = strings.TrimSpace(parts[j])
		}
		f := Field{Label: parts[0], Type: "text"}
		at := fmt.Sprintf("Baris %d", i+1)
		if f.Label == "" || len([]rune(f.Label)) > MaxLabel {
			return nil, fmt.Sprintf("%s: nama isian wajib diisi, paling banyak %d karakter.", at, MaxLabel)
		}
		if len(parts) > 1 && parts[1] != "" {
			t, ok := FieldTypes[strings.ToLower(parts[1])]
			if !ok {
				return nil, fmt.Sprintf("%s: jenis isian \"%s\" tidak dikenal (teks, paragraf, pilihan, tanggal, angka, berkas).", at, parts[1])
			}
			f.Type = t
		}
		if len(parts) > 2 && parts[2] != "" {
			switch strings.ToLower(parts[2]) {
			case "wajib", "ya":
				f.Required = true
			case "tidak", "opsional":
			default:
				return nil, fmt.Sprintf("%s: bagian ketiga diisi \"wajib\" atau dikosongkan.", at)
			}
		}
		if len(parts) > 4 {
			return nil, fmt.Sprintf("%s: terlalu banyak tanda |; pisahkan pilihan dengan titik koma.", at)
		}
		if len(parts) > 3 {
			for _, c := range strings.Split(parts[3], ";") {
				if c = strings.TrimSpace(c); c != "" {
					if len([]rune(c)) > MaxLabel {
						return nil, fmt.Sprintf("%s: pilihan paling banyak %d karakter.", at, MaxLabel)
					}
					f.Choices = append(f.Choices, c)
				}
			}
		}
		switch {
		case f.Type == "choice" && len(f.Choices) < 2:
			return nil, fmt.Sprintf("%s: isian pilihan butuh sedikitnya dua pilihan.", at)
		case f.Type != "choice" && len(f.Choices) > 0:
			return nil, fmt.Sprintf("%s: daftar pilihan hanya untuk jenis pilihan.", at)
		case len(f.Choices) > MaxChoices:
			return nil, fmt.Sprintf("%s: paling banyak %d pilihan.", at, MaxChoices)
		}
		key := slug(f.Label)
		keys[key]++
		if keys[key] > 1 {
			key = fmt.Sprintf("%s_%d", key, keys[key])
		}
		f.Key = key
		out = append(out, f)
		if len(out) > MaxFields {
			return nil, fmt.Sprintf("Paling banyak %d isian.", MaxFields)
		}
	}
	return out, ""
}

// FormatForm writes fields back as the form spec.
func FormatForm(fields []Field) string {
	lines := make([]string, 0, len(fields))
	for _, f := range fields {
		parts := []string{f.Label, typeWords[f.Type]}
		if f.Required || len(f.Choices) > 0 {
			req := ""
			if f.Required {
				req = "wajib"
			}
			parts = append(parts, req)
		}
		if len(f.Choices) > 0 {
			parts = append(parts, strings.Join(f.Choices, "; "))
		}
		lines = append(lines, strings.Join(parts, " | "))
	}
	return strings.Join(lines, "\n")
}

func slug(s string) string {
	var b strings.Builder
	sep := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			if sep && b.Len() > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
			sep = false
		default:
			sep = true
		}
	}
	k := b.String()
	if k == "" {
		k = "isian"
	}
	if len(k) > 40 {
		k = strings.TrimRight(k[:40], "_")
	}
	return k
}

// Placeholders a letter template may use; {isian:<key>} reads a field of the request.
var Placeholders = []string{"nama", "noInduk", "jabatan", "unit", "lokasi", "tanggalMasuk", "jenisHubungan", "perusahaan", "nomorSurat", "tanggalSurat"}

var placeholder = regexp.MustCompile(`\{([A-Za-z]+)(?::([a-z0-9_]+))?\}`)

// CheckTemplate names the first placeholder of tpl that is unknown or reads a field the form does not have.
func CheckTemplate(tpl string, fields []Field) string {
	for _, m := range placeholder.FindAllStringSubmatch(tpl, -1) {
		if m[1] == "isian" {
			found := false
			for _, f := range fields {
				found = found || f.Key == m[2]
			}
			if !found {
				return fmt.Sprintf("Templat memakai {isian:%s}, padahal isian itu tidak ada di formulir.", m[2])
			}
			continue
		}
		known := false
		for _, p := range Placeholders {
			known = known || p == m[1]
		}
		if !known || m[2] != "" {
			return fmt.Sprintf("Templat memakai {%s} yang tidak dikenal. Yang tersedia: {%s}, dan {isian:<kunci>}.", strings.TrimSuffix(m[1]+":"+m[2], ":"), strings.Join(Placeholders, "}, {"))
		}
	}
	return ""
}
