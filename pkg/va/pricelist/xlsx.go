package pricelist

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// A minimal reader for the first worksheet of an .xlsx file, using only the
// standard library. Price lists are downloaded third-party files, so every
// size is capped: a crafted archive (a "zip bomb", huge sheets) fails with an
// error instead of exhausting memory. Only cell text is read; nothing in the
// file is executed or followed (no macros, external links or formulas).

// Variables (not constants) so tests can lower them.
var (
	maxFileBytes          int64 = 50 << 20  // the Q4 2026 list is ~0.4 MiB
	maxSheetBytes         int64 = 128 << 20 // uncompressed worksheet XML (~2.5 MiB today)
	maxSharedStringsBytes int64 = 32 << 20
	maxPartBytes          int64 = 1 << 20 // workbook.xml, relationships
	maxRows                     = 200000
	maxColumns                  = 64
	maxSharedStrings            = 500000
)

// readFirstSheet returns the first worksheet's rows; each row holds cell
// text by column (A = index 0).
func readFirstSheet(file string) ([][]string, error) {
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxFileBytes {
		return nil, fmt.Errorf("%s is %d bytes; refusing files over %d", file, info.Size(), maxFileBytes)
	}
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid .xlsx file: %w", file, err)
	}
	defer zr.Close()
	entries := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		entries[f.Name] = f
	}

	sheetPath, err := firstSheetPath(entries)
	if err != nil {
		return nil, err
	}
	var shared []string
	if f, ok := entries["xl/sharedStrings.xml"]; ok {
		if shared, err = readSharedStrings(f); err != nil {
			return nil, err
		}
	}
	f, ok := entries[sheetPath]
	if !ok {
		return nil, fmt.Errorf("worksheet %s missing from archive", sheetPath)
	}
	return readSheetRows(f, shared)
}

// openLimited opens an archive member, refusing it if it is, or claims to
// be, larger than limit once decompressed.
func openLimited(f *zip.File, limit int64) (io.ReadCloser, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%s is %d bytes uncompressed; limit is %d", f.Name, f.UncompressedSize64, limit)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	// The header could lie; enforce the limit on the actual bytes too.
	return struct {
		io.Reader
		io.Closer
	}{&strictLimitReader{r: rc, n: limit, name: f.Name}, rc}, nil
}

type strictLimitReader struct {
	r    io.Reader
	n    int64
	name string
}

func (l *strictLimitReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, fmt.Errorf("%s exceeds its size limit", l.name)
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

func firstSheetPath(entries map[string]*zip.File) (string, error) {
	var wb struct {
		Sheets []struct {
			RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := decodePart(entries, "xl/workbook.xml", &wb); err != nil {
		return "", err
	}
	if len(wb.Sheets) == 0 {
		return "", errors.New("workbook has no sheets")
	}
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := decodePart(entries, "xl/_rels/workbook.xml.rels", &rels); err != nil {
		return "", err
	}
	for _, r := range rels.Rels {
		if r.ID != wb.Sheets[0].RID {
			continue
		}
		target := r.Target
		if strings.HasPrefix(target, "/") {
			target = strings.TrimPrefix(target, "/")
		} else {
			target = path.Join("xl", target)
		}
		// Only accept a worksheet inside the archive's xl/worksheets/.
		if clean := path.Clean(target); !strings.HasPrefix(clean, "xl/worksheets/") || clean != target {
			return "", fmt.Errorf("unexpected worksheet location %q", r.Target)
		}
		return target, nil
	}
	return "", errors.New("first sheet's relationship not found")
}

func decodePart(entries map[string]*zip.File, name string, v any) error {
	f, ok := entries[name]
	if !ok {
		return fmt.Errorf("%s missing from archive", name)
	}
	rc, err := openLimited(f, maxPartBytes)
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := xml.NewDecoder(rc).Decode(v); err != nil {
		return fmt.Errorf("parsing %s: %w", name, err)
	}
	return nil
}

func readSharedStrings(f *zip.File) ([]string, error) {
	rc, err := openLimited(f, maxSharedStringsBytes)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var out []string
	var cur strings.Builder
	inSI, inT, inPhonetic := false, false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("parsing shared strings: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "rPh": // phonetic hints are not part of the text
				inPhonetic = true
			case "t":
				inT = inSI && !inPhonetic
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				if len(out) >= maxSharedStrings {
					return nil, fmt.Errorf("more than %d shared strings", maxSharedStrings)
				}
				out = append(out, cur.String())
				inSI = false
			case "rPh":
				inPhonetic = false
			case "t":
				inT = false
			}
		case xml.CharData:
			if inT {
				cur.Write(t)
			}
		}
	}
}

// readSheetRows streams the worksheet XML into rows of cell text.
func readSheetRows(f *zip.File, shared []string) ([][]string, error) {
	rc, err := openLimited(f, maxSheetBytes)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var rows [][]string
	var row []string
	var col int
	var cellType string
	var text strings.Builder
	inCell, inValue := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, fmt.Errorf("parsing worksheet: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				if len(rows) >= maxRows {
					return nil, fmt.Errorf("worksheet has more than %d rows", maxRows)
				}
				row = nil
				col = 0
			case "c":
				inCell, cellType = true, ""
				text.Reset()
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "t":
						cellType = a.Value
					case "r":
						if c, ok := columnIndex(a.Value); ok {
							col = c
						}
					}
				}
			case "v", "t": // <v> value, or <is><t> inline string
				inValue = inCell
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				inValue = false
			case "c":
				inCell = false
				if col < maxColumns {
					val := text.String()
					if cellType == "s" {
						i, err := strconv.Atoi(strings.TrimSpace(val))
						if err != nil || i < 0 || i >= len(shared) {
							return nil, fmt.Errorf("cell refers to missing shared string %q", val)
						}
						val = shared[i]
					}
					for len(row) <= col {
						row = append(row, "")
					}
					row[col] = unescapeOOXML(val)
				}
				col++
			case "row":
				rows = append(rows, row)
			}
		case xml.CharData:
			if inValue {
				text.Write(t)
			}
		}
	}
}

// columnIndex converts a cell reference such as "B12" to a column index (B = 1).
func columnIndex(ref string) (int, bool) {
	n := 0
	i := 0
	for ; i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z'; i++ {
		n = n*26 + int(ref[i]-'A'+1)
		if n > maxColumns*26 {
			return 0, false
		}
	}
	if i == 0 {
		return 0, false
	}
	return n - 1, true
}

// Excel stores characters that XML cannot carry, such as control
// characters, as _xHHHH_. Decode them so the caller's sanitizer sees (and
// strips) the real character rather than the escape text.
var ooxmlEscape = regexp.MustCompile(`_x([0-9A-Fa-f]{4})_`)

func unescapeOOXML(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	return ooxmlEscape.ReplaceAllStringFunc(s, func(m string) string {
		v, err := strconv.ParseUint(m[2:6], 16, 32)
		if err != nil {
			return m
		}
		return string(rune(v))
	})
}
