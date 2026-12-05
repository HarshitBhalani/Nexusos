package sheet

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func zipOf(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// excelLike mirrors what Excel writes: shared strings (with a rich-text run
// and a phonetic run), a non-default sheet path, styles, numbers stored as
// doubles, booleans, a skipped column, and a row without cell references.
func excelLike(t *testing.T) []byte {
	return zipOf(t, map[string]string{
		"[Content_Types].xml": `<Types/>`,
		"xl/workbook.xml": `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
			<sheets><sheet name="Products" sheetId="3" r:id="rId7"/><sheet name="Other" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
			<Relationship Id="rId1" Type="ws" Target="worksheets/sheet1.xml"/>
			<Relationship Id="rId7" Type="ws" Target="/xl/worksheets/sheet9.xml"/></Relationships>`,
		"xl/sharedStrings.xml": `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="6" uniqueCount="6">
			<si><t>SKU *</t></si>
			<si><t>Name</t></si>
			<si><t>Standard Price</t></si>
			<si><r><rPr><b/></rPr><t>Masala </t></r><r><t xml:space="preserve">Chai  250g</t></r><rPh sb="0" eb="1"><t>IGNORED</t></rPh></si>
			<si><t>Active</t></si>
			<si><t>'=HYPERLINK("x")</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>wrong sheet</t></is></c></row></sheetData></worksheet>`,
		"xl/worksheets/sheet9.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
			<row r="1"><c r="A1" t="s" s="2"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c><c r="D1" t="s"><v>4</v></c></row>
			<row r="2"><c r="A2" t="s"><v>3</v></c><c r="B2" t="s"><v>3</v></c><c r="C2"><v>12.300000000000001</v></c><c r="D2" t="b"><v>1</v></c></row>
			<row r="4"><c r="A4"><v>1E+06</v></c><c r="C4"><v>99.99</v></c></row>
			<row r="5"><c t="inlineStr"><is><t>INLINE-1</t></is></c><c t="str"><v>computed</v></c><c><v>0.1</v></c></row>
			<row r="6"><c r="B6" t="s"><v>5</v></c></row>
			<row r="7"/>
		</sheetData></worksheet>`,
	})
}

func TestReadExcelLikeWorkbook(t *testing.T) {
	data := excelLike(t)
	f, err := Detect(data[:512])
	if err != nil || f != XLSX {
		t.Fatalf("detect: %v %v", f, err)
	}
	tbl, err := Read(data, XLSX, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(tbl.Header) != "[SKU * Name Standard Price Active]" {
		t.Fatalf("header %q", tbl.Header)
	}
	want := []string{
		"2 [Masala Chai  250g Masala Chai  250g 12.3 TRUE]",
		"4 [1000000  99.99 ]",
		"5 [INLINE-1 computed 0.1 ]",
		`6 [ =HYPERLINK("x")  ]`,
	}
	if len(tbl.Rows) != len(want) {
		t.Fatalf("rows %+v", tbl.Rows)
	}
	for i, r := range tbl.Rows {
		if got := fmt.Sprint(r.Line, " ", r.Values); got != want[i] {
			t.Errorf("row %d: got %q want %q", i, got, want[i])
		}
	}
}

func TestXLSXRoundTrip(t *testing.T) {
	s := Sheet{
		Name:    "Prices & <more>",
		Header:  []string{"SKU", "Name", "Price"},
		Rows:    [][]string{{"A-1", "=cmd|' /C calc'!A0", "120.50"}, {"B-2", "Café \"Ünïcode\" ₹", "-5"}, {"C-3", "", "abc"}},
		Numeric: []bool{false, false, true},
	}
	var buf bytes.Buffer
	if err := WriteXLSX(&buf, s, Sheet{Name: "Instructions", Header: []string{"Notes"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readPart(t, buf.Bytes(), "xl/worksheets/sheet1.xml"), `<c r="C2"><v>120.50</v></c>`) {
		t.Fatal("numeric column not written as a number")
	}
	tbl, err := Read(buf.Bytes(), XLSX, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(tbl.Header) != fmt.Sprint(s.Header) {
		t.Fatalf("header %v", tbl.Header)
	}
	// Numeric cells come back as Excel shows them: 120.50 → 120.5.
	wantRows := [][]string{{"A-1", "=cmd|' /C calc'!A0", "120.5"}, s.Rows[1], s.Rows[2]}
	for i, r := range tbl.Rows {
		if fmt.Sprint(r.Values) != fmt.Sprint(wantRows[i]) {
			t.Errorf("row %d: %q want %q", i, r.Values, wantRows[i])
		}
	}
}

func readPart(t *testing.T, data []byte, name string) string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Name == name {
			rc, _ := f.Open()
			var b bytes.Buffer
			_, _ = b.ReadFrom(rc)
			return b.String()
		}
	}
	t.Fatalf("no part %s", name)
	return ""
}

func TestCSV(t *testing.T) {
	in := "\xEF\xBB\xBF\n SKU , Name ,Price\r\nA-1,\"Multi\nline, quoted\",10\r\n,,\r\nB-2,'=1+2,-5\r\nC-3,Short\r\n"
	f, err := Detect([]byte(in))
	if err != nil || f != CSV {
		t.Fatalf("detect: %v %v", f, err)
	}
	tbl, err := Read([]byte(in), CSV, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(tbl.Header)
	for _, r := range tbl.Rows {
		got += fmt.Sprint(" | ", r.Line, " ", r.Values)
	}
	want := "[SKU Name Price] | 3 [A-1 Multi\nline, quoted 10] | 6 [B-2 =1+2 -5] | 7 [C-3 Short ]"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}

	var buf bytes.Buffer
	if err := WriteCSV(&buf, Sheet{Header: []string{"a", "b"}, Rows: [][]string{{"=1+2", "-5"}, {"@x", "x,y"}}}); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "\xEF\xBB\xBFa,b\r\n'=1+2,-5\r\n'@x,\"x,y\"\r\n" {
		t.Fatalf("csv out %q", buf.String())
	}
	back, err := Read(buf.Bytes(), CSV, DefaultLimits)
	if err != nil || back.Rows[0].Values[0] != "=1+2" || back.Rows[1].Values[0] != "@x" {
		t.Fatalf("round trip %+v %v", back, err)
	}
}

func TestRejections(t *testing.T) {
	lim := Limits{MaxRows: 2, MaxCols: 3, MaxCellRunes: 5, MaxPartBytes: 4096}
	cases := map[string]struct {
		data []byte
		f    Format
		want string
	}{
		"too many rows":        {[]byte("a\n1\n2\n3\n"), CSV, "more than 2 rows"},
		"too many columns":     {[]byte("a,b,c,d\n"), CSV, "more than 3 columns"},
		"long cell":            {[]byte("a\n123456\n"), CSV, "longer than 5"},
		"value without header": {[]byte("a,b\n1,2,3\n"), CSV, "no header"},
		"empty":                {[]byte("\n,,\n"), CSV, "empty"},
		"not utf-8":            {[]byte("a\n\xff\xfe\n"), CSV, "UTF-8"},
		"broken quote":         {[]byte("a\n\"x\n"), CSV, "CSV error"},
		"not a zip":            {[]byte("PK\x03\x04garbage"), XLSX, "damaged"},
		"zip bomb part": {zipOf(t, map[string]string{
			"xl/workbook.xml":            strings.Repeat(" ", 5000),
			"xl/_rels/workbook.xml.rels": "<Relationships/>",
		}), XLSX, "too large"},
		"formula error": {zipOf(t, map[string]string{
			"xl/workbook.xml":            `<workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet r:id="rId1"/></sheets></workbook>`,
			"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
			"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row r="1"><c r="A1" t="e"><v>#REF!</v></c></row></sheetData></worksheet>`,
		}), XLSX, "formula error"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Read(c.data, c.f, lim)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if _, ok := err.(*Error); !ok {
				t.Fatalf("not a user-facing error: %T", err)
			}
		})
	}
	if _, err := Detect([]byte{0xD0, 0xCF, 0x11, 0xE0, 0, 0}); err == nil || !strings.Contains(err.Error(), ".xls") {
		t.Fatalf("xls: %v", err)
	}
	if _, err := Detect([]byte("\x00\x01binary")); err == nil {
		t.Fatal("binary accepted as CSV")
	}
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]string{"Standard Price *": "standard_price", " SKU ": "sku", "GSTIN/UIN": "gstin_uin", "Opening-Balance": "opening_balance"} {
		if got := NormalizeHeader(in); got != want {
			t.Errorf("NormalizeHeader(%q) = %q", in, got)
		}
	}
	for i, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 27: "AB", 701: "ZZ", 702: "AAA"} {
		if got := ColName(i); got != want {
			t.Errorf("ColName(%d) = %s", i, got)
		}
		if c, ok := colIndex(want + "12"); !ok || c != i {
			t.Errorf("colIndex(%s) = %d", want, c)
		}
	}
	for in, want := range map[string]string{"=SUM(A1)": "'=SUM(A1)", "-5": "-5", "-5.5": "-5.5", "-x": "'-x", "+91 98": "'+91 98", "@me": "'@me", "plain": "plain", "": ""} {
		if got := Escape(in); got != want || Unescape(got) != in {
			t.Errorf("Escape(%q) = %q (unescape %q)", in, got, Unescape(got))
		}
	}
}
