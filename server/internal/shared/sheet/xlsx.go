package sheet

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

const maxZipEntries = 2000

type xlsxFile struct {
	files map[string]*zip.File
	lim   Limits
}

func (x xlsxFile) open(name string) (io.ReadCloser, bool, error) {
	f, ok := x.files[name]
	if !ok {
		return nil, false, nil
	}
	if f.UncompressedSize64 > uint64(x.lim.MaxPartBytes) {
		return nil, true, fail("The .xlsx file is too large to read.")
	}
	rc, err := f.Open()
	if err != nil {
		return nil, true, fail("The .xlsx file is damaged.")
	}
	// The header size can lie; bound the actual stream as well.
	return struct {
		io.Reader
		io.Closer
	}{&limitedErr{r: rc, n: x.lim.MaxPartBytes}, rc}, true, nil
}

// limitedErr fails (instead of silently truncating) past n bytes.
type limitedErr struct {
	r io.Reader
	n int64
}

func (l *limitedErr) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, fail("The .xlsx file is too large to read.")
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

func readXLSX(data []byte, lim Limits) ([][]string, []int, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, fail("The .xlsx file is damaged or not an Excel workbook.")
	}
	if len(zr.File) > maxZipEntries {
		return nil, nil, fail("The .xlsx file has too many parts.")
	}
	x := xlsxFile{files: map[string]*zip.File{}, lim: lim}
	for _, f := range zr.File {
		x.files[strings.TrimPrefix(f.Name, "/")] = f
	}
	sheetPath, err := x.firstSheet()
	if err != nil {
		return nil, nil, err
	}
	shared, err := x.sharedStrings()
	if err != nil {
		return nil, nil, err
	}
	return x.readSheet(sheetPath, shared)
}

// firstSheet resolves the first worksheet through workbook.xml and its rels.
func (x xlsxFile) firstSheet() (string, error) {
	var wb struct {
		Sheets []struct {
			RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := x.decode("xl/workbook.xml", &wb); err != nil {
		return "", err
	}
	if err := x.decode("xl/_rels/workbook.xml.rels", &rels); err != nil {
		return "", err
	}
	if len(wb.Sheets) == 0 {
		return "", fail("The workbook has no worksheets.")
	}
	for _, r := range rels.Rels {
		if r.ID == wb.Sheets[0].RID {
			t := r.Target
			if strings.HasPrefix(t, "/") {
				return strings.TrimPrefix(t, "/"), nil
			}
			return path.Clean(path.Join("xl", t)), nil
		}
	}
	return "", fail("The .xlsx file is damaged (worksheet not found).")
}

func (x xlsxFile) decode(name string, v any) error {
	rc, ok, err := x.open(name)
	if err != nil {
		return err
	}
	if !ok {
		return fail("The .xlsx file is damaged (%s missing).", name)
	}
	defer rc.Close()
	if err := xml.NewDecoder(rc).Decode(v); err != nil {
		var se *Error
		if errors.As(err, &se) {
			return se
		}
		return fail("The .xlsx file is damaged (%s).", name)
	}
	return nil
}

// sharedStrings reads xl/sharedStrings.xml. Rich-text runs are concatenated;
// phonetic runs (rPh) are ignored, as Excel does when displaying.
func (x xlsxFile) sharedStrings() ([]string, error) {
	rc, ok, err := x.open("xl/sharedStrings.xml")
	if err != nil || !ok {
		return nil, err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var out []string
	var cur strings.Builder
	inSI, inT, inRPh := false, false, false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			var se *Error
			if errors.As(err, &se) {
				return nil, se
			}
			return nil, fail("The .xlsx file is damaged (shared strings).")
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "rPh":
				inRPh = true
			case "t":
				inT = inSI && !inRPh
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				inSI = false
				out = append(out, cur.String())
			case "rPh":
				inRPh = false
			case "t":
				inT = false
			}
		case xml.CharData:
			if inT {
				if cur.Len()+len(t) > x.lim.MaxCellRunes*4 {
					return nil, fail("A text cell is longer than %d characters.", x.lim.MaxCellRunes)
				}
				cur.Write(t)
			}
		}
	}
}

// colIndex converts "B12" to 1 (zero-based column).
func colIndex(ref string) (int, bool) {
	n := 0
	i := 0
	for ; i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z'; i++ {
		n = n*26 + int(ref[i]-'A'+1)
		if n > 16384 {
			return 0, false
		}
	}
	if i == 0 {
		return 0, false
	}
	return n - 1, true
}

func (x xlsxFile) readSheet(name string, shared []string) ([][]string, []int, error) {
	rc, ok, err := x.open(name)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, fail("The .xlsx file is damaged (worksheet missing).")
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)

	var rows [][]string
	var lines []int
	var row []string
	rowNum, col := 0, 0
	var cellType string
	var val strings.Builder
	inV, inIS, inT := false, false, false

	setCell := func() error {
		if col >= x.lim.MaxCols {
			if strings.TrimSpace(val.String()) != "" {
				return fail("Row %d has more than %d columns.", rowNum, x.lim.MaxCols)
			}
			return nil
		}
		v := val.String()
		switch cellType {
		case "s":
			i, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || i < 0 || i >= len(shared) {
				return fail("The .xlsx file is damaged (row %d).", rowNum)
			}
			v = shared[i]
		case "b":
			if strings.TrimSpace(v) == "1" {
				v = "TRUE"
			} else {
				v = "FALSE"
			}
		case "e":
			return fail("Row %d has a formula error (%s). Fix it in Excel and save again.", rowNum, v)
		case "", "n":
			v = normalizeNumber(v)
		}
		for len(row) <= col {
			row = append(row, "")
		}
		row[col] = v
		return nil
	}

	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return rows, lines, nil
		}
		if err != nil {
			var se *Error
			if errors.As(err, &se) {
				return nil, nil, se
			}
			return nil, nil, fail("The .xlsx file is damaged (worksheet).")
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				next := rowNum + 1
				for _, a := range t.Attr {
					if a.Name.Local == "r" {
						if n, err := strconv.Atoi(a.Value); err == nil && n > rowNum {
							next = n
						}
					}
				}
				rowNum = next
				row = nil
				col = -1
			case "c":
				col++
				cellType = ""
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "r":
						if c, ok := colIndex(a.Value); ok {
							col = c
						}
					case "t":
						cellType = a.Value
					}
				}
				val.Reset()
			case "v":
				inV = true
			case "is":
				inIS = true
			case "t":
				inT = inIS
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "is":
				inIS = false
			case "t":
				inT = false
			case "c":
				if err := setCell(); err != nil {
					return nil, nil, err
				}
			case "row":
				if len(rows) > x.lim.MaxRows+1 {
					return nil, nil, fail("The file has more than %d rows.", x.lim.MaxRows)
				}
				rows = append(rows, row)
				lines = append(lines, rowNum)
			}
		case xml.CharData:
			if inV || inT {
				if val.Len()+len(t) > x.lim.MaxCellRunes*4 {
					return nil, nil, fail("Row %d: a value is longer than %d characters.", rowNum, x.lim.MaxCellRunes)
				}
				val.Write(t)
			}
		}
	}
}

// normalizeNumber renders a stored double the way Excel displays it at full
// precision (15 significant digits), without exponent: "12.300000000000001"
// → "12.3", "1E+06" → "1000000".
func normalizeNumber(v string) string {
	v = strings.TrimSpace(v)
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return v
	}
	d, err := decimal.NewFromString(strconv.FormatFloat(f, 'g', 15, 64))
	if err != nil {
		return v
	}
	return d.String()
}

// ───────────────────────────── Writing ─────────────────────────────

// ColName converts a zero-based column index to letters: 0 → A, 27 → AB.
func ColName(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// WriteXLSX writes a workbook with one worksheet per Sheet. Text is written
// as inline strings (never formulas) and still escaped for safety if the
// file is later saved as CSV; the header row is bold and frozen.
func WriteXLSX(w io.Writer, sheets ...Sheet) error {
	zw := zip.NewWriter(w)
	put := func(name, body string) error {
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\n"+body)
		return err
	}
	var ct, wbSheets, rels strings.Builder
	for i := range sheets {
		n := i + 1
		fmt.Fprintf(&ct, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, n)
		fmt.Fprintf(&wbSheets, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, xmlAttr(sheets[i].Name), n, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, n, n)
	}
	fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`, len(sheets)+1)
	parts := []struct{ name, body string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
			ct.String() + `</Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
			`</Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
			`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>` +
			wbSheets.String() + `</sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			rels.String() + `</Relationships>`},
		{"xl/styles.xml", `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
			`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
			`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
			`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
			`<cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
			`<xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/></cellXfs>` +
			`</styleSheet>`},
	}
	for _, p := range parts {
		if err := put(p.name, p.body); err != nil {
			return err
		}
	}
	for i, s := range sheets {
		if err := writeSheet(zw, i+1, s); err != nil {
			return err
		}
	}
	return zw.Close()
}

func xmlAttr(s string) string {
	s = xmlText(s)
	return strings.ReplaceAll(s, `"`, "&quot;")
}

func writeSheet(zw *zip.Writer, n int, s Sheet) error {
	f, err := zw.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml", n))
	if err != nil {
		return err
	}
	var b strings.Builder
	var werr error
	flush := func() {
		if werr == nil {
			_, werr = io.WriteString(f, b.String())
		}
		b.Reset()
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	b.WriteString(`<sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>`)
	b.WriteString(`<sheetData>`)
	writeRow := func(r int, vals []string, header bool) {
		fmt.Fprintf(&b, `<row r="%d">`, r)
		for c, v := range vals {
			if v == "" {
				continue
			}
			ref := ColName(c) + strconv.Itoa(r)
			style := ""
			if header {
				style = ` s="1"`
			}
			if !header && c < len(s.Numeric) && s.Numeric[c] && isNumber(v) {
				fmt.Fprintf(&b, `<c r="%s"%s><v>%s</v></c>`, ref, style, v)
				continue
			}
			fmt.Fprintf(&b, `<c r="%s" t="inlineStr"%s><is><t xml:space="preserve">%s</t></is></c>`, ref, style, xmlText(Escape(v)))
		}
		b.WriteString(`</row>`)
		if b.Len() > 1<<20 {
			flush()
		}
	}
	writeRow(1, s.Header, true)
	for i, r := range s.Rows {
		writeRow(i+2, r, false)
	}
	b.WriteString(`</sheetData></worksheet>`)
	flush()
	return werr
}
