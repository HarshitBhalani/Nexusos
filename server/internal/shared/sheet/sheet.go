// Package sheet reads and writes the tabular files used by imports and exports:
// CSV (UTF-8) and XLSX (Office Open XML, first worksheet). It uses only the
// standard library and enforces limits on everything it parses (doc 14):
// rows, columns, cell length, and the uncompressed size of every XLSX part.
//
// Values are strings. Exported text cells that a spreadsheet would treat as a
// formula are escaped with a leading apostrophe; Read removes that escape so
// an exported file imports back unchanged.
package sheet

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

type Format string

const (
	CSV  Format = "csv"
	XLSX Format = "xlsx"
)

// Limits bound what Read accepts.
type Limits struct {
	MaxRows      int   // data rows, excluding the header
	MaxCols      int   // columns
	MaxCellRunes int   // characters per cell
	MaxPartBytes int64 // XLSX: uncompressed size of any part read
}

var DefaultLimits = Limits{MaxRows: 10_000, MaxCols: 60, MaxCellRunes: 4000, MaxPartBytes: 64 << 20}

// Error is a problem with the file as a whole; its message is safe to show.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func fail(format string, a ...any) error { return &Error{Msg: fmt.Sprintf(format, a...)} }

// Table is a parsed sheet: the header and the non-blank data rows. Row
// numbers are the 1-based line/row numbers in the file, for error messages.
type Table struct {
	Header []string
	Rows   []Row
}

type Row struct {
	Line   int
	Values []string // same length as Header
}

// Detect identifies the format from the content (never the file name).
func Detect(head []byte) (Format, error) {
	if bytes.HasPrefix(head, []byte("PK\x03\x04")) {
		return XLSX, nil
	}
	if bytes.HasPrefix(head, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
		return "", fail("Old Excel files (.xls) are not supported. Save the file as .xlsx or .csv.")
	}
	h := bytes.TrimPrefix(head, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(trimPartialRune(h)) || bytes.IndexByte(h, 0) >= 0 {
		return "", fail("The file is not a CSV (UTF-8) or .xlsx file.")
	}
	return CSV, nil
}

// trimPartialRune drops an incomplete UTF-8 sequence cut off at the end of a
// sniffed prefix.
func trimPartialRune(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		if utf8.Valid(b) {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}

// Read parses data in the given format.
func Read(data []byte, f Format, lim Limits) (Table, error) {
	var raw [][]string
	var lines []int
	var err error
	switch f {
	case CSV:
		raw, lines, err = readCSV(data, lim)
	case XLSX:
		raw, lines, err = readXLSX(data, lim)
	default:
		return Table{}, fail("Unsupported format %q.", f)
	}
	if err != nil {
		return Table{}, err
	}
	return toTable(raw, lines, lim)
}

func readCSV(data []byte, lim Limits) ([][]string, []int, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(data) {
		return nil, nil, fail("The CSV file is not UTF-8. In Excel use \"CSV UTF-8\" when saving.")
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.ReuseRecord = false
	var out [][]string
	var lines []int
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				return nil, nil, fail("CSV error on line %d: %v.", pe.Line, pe.Err)
			}
			return nil, nil, fail("The CSV file could not be read.")
		}
		line, _ := r.FieldPos(0)
		if len(out) > lim.MaxRows+1 {
			return nil, nil, fail("The file has more than %d rows.", lim.MaxRows)
		}
		out = append(out, rec)
		lines = append(lines, line)
	}
	return out, lines, nil
}

func blank(rec []string) bool {
	for _, v := range rec {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}

func toTable(raw [][]string, lines []int, lim Limits) (Table, error) {
	// The header is the first non-blank row.
	start := 0
	for start < len(raw) && blank(raw[start]) {
		start++
	}
	if start == len(raw) {
		return Table{}, fail("The file is empty.")
	}
	header := raw[start]
	for len(header) > 0 && strings.TrimSpace(header[len(header)-1]) == "" {
		header = header[:len(header)-1]
	}
	if len(header) > lim.MaxCols {
		return Table{}, fail("The file has more than %d columns.", lim.MaxCols)
	}
	t := Table{Header: make([]string, len(header))}
	for i, h := range header {
		t.Header[i] = strings.TrimSpace(h)
	}
	for i := start + 1; i < len(raw); i++ {
		rec := raw[i]
		if blank(rec) {
			continue
		}
		for j := len(header); j < len(rec); j++ {
			if strings.TrimSpace(rec[j]) != "" {
				return Table{}, fail("Row %d has a value in column %d, which has no header.", lines[i], j+1)
			}
		}
		vals := make([]string, len(header))
		for j := range vals {
			if j < len(rec) {
				v := Unescape(strings.TrimSpace(rec[j]))
				if utf8.RuneCountInString(v) > lim.MaxCellRunes {
					return Table{}, fail("Row %d, column %q: the value is longer than %d characters.", lines[i], t.Header[j], lim.MaxCellRunes)
				}
				vals[j] = v
			}
		}
		if len(t.Rows) == lim.MaxRows {
			return Table{}, fail("The file has more than %d rows.", lim.MaxRows)
		}
		t.Rows = append(t.Rows, Row{Line: lines[i], Values: vals})
	}
	return t, nil
}

// NormalizeHeader maps a header cell to a column key: "Standard Price *" →
// "standard_price".
func NormalizeHeader(h string) string {
	h = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(h), "*")))
	var b strings.Builder
	under := false
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			under = false
		default:
			if !under && b.Len() > 0 {
				b.WriteByte('_')
				under = true
			}
		}
	}
	return strings.TrimSuffix(b.String(), "_")
}

// ───────────────────────────── Escaping ─────────────────────────────

func formulaLead(s string) bool {
	return s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0]))
}

// Escape prefixes text that a spreadsheet would evaluate as a formula
// (OWASP CSV injection). Plain numbers such as "-5" are left alone.
func Escape(s string) string {
	if formulaLead(s) && !isNumber(s) {
		return "'" + s
	}
	return s
}

// Unescape reverses Escape.
func Unescape(s string) string {
	if strings.HasPrefix(s, "'") && formulaLead(s[1:]) && !isNumber(s[1:]) {
		return s[1:]
	}
	return s
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '-' || s[0] == '+' {
		i = 1
	}
	digits, dot := 0, false
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == '.' && !dot:
			dot = true
		default:
			return false
		}
	}
	return digits > 0
}

// ───────────────────────────── Writing ─────────────────────────────

// Sheet is one worksheet to write. Numeric marks columns whose values are
// written as numbers in XLSX when they parse as one.
type Sheet struct {
	Name    string
	Header  []string
	Rows    [][]string
	Numeric []bool
}

// WriteCSV writes UTF-8 with a BOM (so Excel shows non-ASCII text correctly)
// and escapes formula-like text.
func WriteCSV(w io.Writer, s Sheet) error {
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	esc := func(rec []string) []string {
		out := make([]string, len(rec))
		for i, v := range rec {
			out[i] = Escape(v)
		}
		return out
	}
	if err := cw.Write(esc(s.Header)); err != nil {
		return err
	}
	for _, r := range s.Rows {
		if err := cw.Write(esc(r)); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
