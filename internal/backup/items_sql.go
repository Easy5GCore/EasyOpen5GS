package backup

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file reads mariadb-dump output (as the backup holds it, or as a
// fresh dump of the live database comes) and renders its rows as text. The
// dump is only parsed: it is never loaded anywhere.

// sqlCell is one value of a row.
type sqlCell struct {
	s    string
	null bool
	// quoted is a string literal, hex a 0x... literal; neither is a number.
	quoted, hex bool
}

type sqlTable struct {
	name string
	cols []string
	pk   []string
	rows [][]sqlCell
}

type sqlDump struct {
	tables map[string]*sqlTable
	order  []string
}

// parseSQLDump reads a mariadb-dump stream: CREATE TABLE statements (the
// column names and primary key) and INSERT ... VALUES rows.
func parseSQLDump(r io.Reader) (*sqlDump, error) {
	br := bufio.NewReaderSize(r, 1<<20)
	d := &sqlDump{tables: map[string]*sqlTable{}}
	var cur *sqlTable
	// mariadb-dump (11.x) writes an INSERT over many lines, one row per line: the statement is gathered up to the ';'
	// that ends it outside any quoted value, then parsed once.
	var stmt strings.Builder
	var end stmtEnd
	inInsert := false
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			ln := strings.TrimRight(line, "\r\n")
			switch {
			case inInsert:
				stmt.WriteByte(' ')
				stmt.WriteString(ln)
				if end.feed(ln) {
					inInsert = false
					if err := d.insert(stmt.String()); err != nil {
						return nil, err
					}
					stmt.Reset()
				}
			case strings.HasPrefix(ln, "CREATE TABLE `"):
				name := ln[len("CREATE TABLE `"):]
				name = name[:strings.IndexByte(name, '`')]
				cur = &sqlTable{name: name}
				if _, ok := d.tables[name]; !ok {
					d.order = append(d.order, name)
				}
				d.tables[name] = cur
			case cur != nil && strings.HasPrefix(ln, "  `"):
				rest := ln[3:]
				if i := strings.IndexByte(rest, '`'); i > 0 {
					cur.cols = append(cur.cols, rest[:i])
				}
			case cur != nil && strings.HasPrefix(ln, "  PRIMARY KEY ("):
				inner := ln[len("  PRIMARY KEY ("):]
				if i := strings.LastIndexByte(inner, ')'); i >= 0 {
					inner = inner[:i]
				}
				for _, p := range strings.Split(inner, ",") {
					p = strings.TrimSpace(p)
					if i := strings.IndexByte(p, '('); i > 0 { // `col`(prefix length)
						p = p[:i]
					}
					cur.pk = append(cur.pk, strings.Trim(p, "`"))
				}
			case strings.HasPrefix(ln, ") "):
				// end of CREATE TABLE
			case strings.HasPrefix(ln, "INSERT INTO `"):
				end = stmtEnd{}
				if end.feed(ln) {
					if err := d.insert(ln); err != nil {
						return nil, err
					}
				} else {
					inInsert = true
					stmt.Reset()
					stmt.WriteString(ln)
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				if inInsert {
					return nil, errors.New("the dump ends inside an INSERT statement")
				}
				return d, nil
			}
			return nil, err
		}
	}
}

// insert parses one whole INSERT statement into its table's rows.
func (d *sqlDump) insert(ln string) error {
	rest := ln[len("INSERT INTO `"):]
	i := strings.IndexByte(rest, '`')
	if i < 0 {
		return errors.New("bad INSERT in the dump")
	}
	t := d.tables[rest[:i]]
	if t == nil {
		return fmt.Errorf("INSERT into %s, which the dump never creates", rest[:i])
	}
	body := rest[i+1:]
	if strings.HasPrefix(body, " (") { // INSERT INTO t (cols) VALUES
		j := strings.Index(body, ") VALUES ")
		if j < 0 {
			return errors.New("bad INSERT in the dump")
		}
		t.cols = splitCols(body[2:j])
		body = body[j+len(") VALUES"):]
	} else {
		body = strings.TrimPrefix(body, " VALUES")
	}
	if err := parseTuples(body, t); err != nil {
		return fmt.Errorf("table %s: %w", t.name, err)
	}
	return nil
}

// stmtEnd follows quoting over the lines of a statement and reports the ';' that ends it.
type stmtEnd struct {
	q   byte // the open quote, or 0
	esc bool // the last byte was a backslash inside a quote
}

func (e *stmtEnd) feed(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case e.esc:
			e.esc = false
		case e.q != 0:
			if c == '\\' && e.q != '`' {
				e.esc = true
			} else if c == e.q {
				e.q = 0
			}
		case c == '\'' || c == '"' || c == '`':
			e.q = c
		case c == ';':
			return true
		}
	}
	return false
}

func splitCols(s string) []string {
	var out []string
	for _, c := range strings.Split(s, ",") {
		out = append(out, strings.Trim(strings.TrimSpace(c), "`"))
	}
	return out
}

// parseTuples reads " (v,v,...),(v,...);" into t's rows.
func parseTuples(s string, t *sqlTable) error {
	i := 0
	n := len(s)
	skipSpace := func() {
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	for {
		skipSpace()
		if i >= n || s[i] == ';' {
			return nil
		}
		if s[i] != '(' {
			return fmt.Errorf("expected ( at %d", i)
		}
		i++
		var row []sqlCell
		for {
			skipSpace()
			c, err := parseValue(s, &i)
			if err != nil {
				return err
			}
			row = append(row, c)
			skipSpace()
			if i >= n {
				return errors.New("a row is cut short")
			}
			if s[i] == ',' {
				i++
				continue
			}
			if s[i] == ')' {
				i++
				break
			}
			return fmt.Errorf("unexpected %q in a row", s[i])
		}
		t.rows = append(t.rows, row)
		skipSpace()
		if i < n && s[i] == ',' {
			i++
		}
	}
}

func parseValue(s string, ip *int) (sqlCell, error) {
	i := *ip
	n := len(s)
	if i >= n {
		return sqlCell{}, errors.New("a value is missing")
	}
	switch {
	case s[i] == '\'':
		i++
		var b strings.Builder
		for {
			if i >= n {
				return sqlCell{}, errors.New("an unterminated string")
			}
			c := s[i]
			switch {
			case c == '\\' && i+1 < n:
				i++
				switch s[i] {
				case '0':
					b.WriteByte(0)
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				case 'b':
					b.WriteByte('\b')
				case 'Z':
					b.WriteByte(0x1a)
				default:
					b.WriteByte(s[i])
				}
				i++
			case c == '\'' && i+1 < n && s[i+1] == '\'':
				b.WriteByte('\'')
				i += 2
			case c == '\'':
				i++
				*ip = i
				return sqlCell{s: b.String(), quoted: true}, nil
			default:
				b.WriteByte(c)
				i++
			}
		}
	case strings.HasPrefix(s[i:], "NULL"):
		*ip = i + 4
		return sqlCell{null: true}, nil
	case strings.HasPrefix(s[i:], "0x"):
		j := i + 2
		for j < n && isHex(s[j]) {
			j++
		}
		b, err := hex.DecodeString(s[i+2 : j])
		if err != nil {
			if len(s[i+2:j])%2 == 1 {
				b, err = hex.DecodeString("0" + s[i+2:j])
			}
			if err != nil {
				return sqlCell{}, err
			}
		}
		*ip = j
		return sqlCell{s: string(b), hex: true}, nil
	case strings.HasPrefix(s[i:], "_binary "), strings.HasPrefix(s[i:], "_utf8mb4"):
		j := strings.IndexByte(s[i:], '\'')
		if j < 0 {
			return sqlCell{}, errors.New("bad introducer")
		}
		*ip = i + j
		c, err := parseValue(s, ip)
		c.hex = strings.HasPrefix(s[i:], "_binary")
		return c, err
	}
	j := i
	for j < n && s[j] != ',' && s[j] != ')' {
		j++
	}
	*ip = j
	return sqlCell{s: s[i:j]}, nil
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// maxCellText is how much of one long value a rendered row shows.
const maxCellText = 64 << 10

// cellText renders a value, masking when its column is secret.
func cellText(m *masker, col string, c sqlCell, block bool) (inline string, blockText string) {
	if c.null {
		return "NULL", ""
	}
	secret := secretName(col)
	v := c.s
	if c.hex && !utf8.ValidString(v) || (c.hex && bytes.IndexByte([]byte(v), 0) >= 0) {
		if secret {
			return m.mask(v), ""
		}
		sum := sha256.Sum256([]byte(v))
		return fmt.Sprintf("<binary %d bytes sha256 %s>", len(v), hex.EncodeToString(sum[:])[:16]), ""
	}
	if secret && v != "" {
		return m.mask(v), ""
	}
	if !c.quoted && !c.hex {
		return v, ""
	}
	if js, ok := m.maskJSON(v); ok {
		return "", clip(js)
	}
	if strings.Contains(v, "\n") || len(v) > 200 {
		return "", clip(m.maskText(v))
	}
	if strings.Contains(v, "-----BEGIN ") {
		v = m.maskPEM(v)
	}
	return strconv.Quote(v), ""
}

func clip(s string) string {
	if len(s) > maxCellText {
		s = s[:maxCellText]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		return s + "\n… (cut)"
	}
	return s
}

// record is one rendered unit (a table row, a subscriber, a zone record):
// its sort key and its text. Text is dropped (kept empty) once a side
// holds more than maxKept bytes; the digest still counts.
type record struct {
	key  string
	text string
	sum  [32]byte
}

func newRecord(key, text string) record {
	return record{key: key, text: text, sum: sha256.Sum256([]byte(text))}
}

// renderTable renders the rows of t, sorted by primary key, one line per
// row as col=value pairs; a long or JSON value goes on indented lines below.
func renderTable(m *masker, t *sqlTable) []record {
	pkIdx := []int{}
	for _, p := range t.pk {
		for i, c := range t.cols {
			if c == p {
				pkIdx = append(pkIdx, i)
			}
		}
	}
	out := make([]record, 0, len(t.rows))
	for _, row := range t.rows {
		var line strings.Builder
		var blocks []string
		for i, c := range row {
			col := fmt.Sprintf("col%d", i+1)
			if i < len(t.cols) {
				col = t.cols[i]
			}
			in, bl := cellText(m, col, c, true)
			if bl != "" {
				blocks = append(blocks, col+":\n"+indent(bl, "    "))
				continue
			}
			if line.Len() > 0 {
				line.WriteByte(' ')
			}
			line.WriteString(col + "=" + in)
		}
		text := line.String()
		if len(blocks) > 0 {
			text += "\n  " + strings.Join(blocks, "\n  ")
		}
		var key strings.Builder
		for _, i := range pkIdx {
			if i < len(row) {
				key.WriteString(sortKey(row[i]))
				key.WriteByte(0)
			}
		}
		if key.Len() == 0 {
			key.WriteString(text)
		}
		out = append(out, newRecord(t.name+"\x00"+key.String(), text))
	}
	return out
}

// sortKey orders integers numerically (zero padded) and the rest as text.
func sortKey(c sqlCell) string {
	if !c.quoted && !c.hex && !c.null {
		if n, err := strconv.ParseInt(c.s, 10, 64); err == nil && n >= 0 {
			return fmt.Sprintf("%020d", n)
		}
	}
	return c.s
}

func indent(s, pre string) string {
	return pre + strings.ReplaceAll(s, "\n", "\n"+pre)
}

// sortRecords orders records by key.
func sortRecords(rs []record) {
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].key < rs[j].key })
}
