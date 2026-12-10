package sqlmongo

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xwb1989/sqlparser"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// errNotConst marks an expression that is not a constant; callers fall back to an
// aggregation expression ($expr) instead of failing.
var errNotConst = errors.New("not a constant")

var (
	hexID   = regexp.MustCompile(`^[0-9a-fA-F]{24}$`)
	isoDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d{1,9})?)?)?(?:Z|[+-]\d{2}(?::?\d{2})?)?$`)
	numeric = regexp.MustCompile(`^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$`)
)

var timeLayouts = []string{
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999Z0700",
	"2006-01-02T15:04:05.999999999Z07",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04Z07:00",
	"2006-01-02T15:04",
	"2006-01-02Z07:00",
	"2006-01-02",
}

// ParseTime reads an ISO-8601 date or date-time (UTC when no zone is given).
func ParseTime(s string) (time.Time, bool) { return parseTime(s) }

// parseTime reads an ISO-8601 date or date-time; without a zone it is UTC, like ISODate().
func parseTime(s string) (time.Time, bool) {
	if !isoDate.MatchString(s) {
		return time.Time{}, false
	}
	s = strings.Replace(s, " ", "T", 1)
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// constant evaluates a constant SQL expression to a BSON value. explicit reports that the SQL
// fixed the type (ObjectId('…'), DATE('…'), TRUE, NULL), so no other storage type is guessed.
func (t *tr) constant(e sqlparser.Expr) (v any, explicit bool, err error) {
	switch x := e.(type) {
	case *sqlparser.ParenExpr:
		return t.constant(x.Expr)
	case *sqlparser.SQLVal:
		s := string(x.Val)
		switch x.Type {
		case sqlparser.StrVal:
			return s, false, nil
		case sqlparser.IntVal:
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return n, false, nil
			}
			f, err := strconv.ParseFloat(s, 64)
			return f, false, err
		case sqlparser.FloatVal:
			f, err := strconv.ParseFloat(s, 64)
			return f, false, err
		case sqlparser.HexNum:
			n, err := strconv.ParseInt(s[2:], 16, 64)
			return n, true, err
		}
	case *sqlparser.NullVal:
		return nil, true, nil
	case sqlparser.BoolVal:
		return bool(x), true, nil
	case *sqlparser.UnaryExpr:
		if x.Operator != sqlparser.UMinusStr && x.Operator != sqlparser.UPlusStr {
			break
		}
		v, explicit, err := t.constant(x.Expr)
		if err != nil {
			return nil, false, err
		}
		neg := x.Operator == sqlparser.UMinusStr
		switch n := v.(type) {
		case int64:
			if neg {
				n = -n
			}
			return n, explicit, nil
		case float64:
			if neg {
				n = -n
			}
			return n, explicit, nil
		}
	case *sqlparser.FuncExpr:
		return t.typedLiteral(x)
	case *sqlparser.Subquery:
		// An uncorrelated subquery is a constant: it runs before the statement.
		sq, err := t.sub(x)
		if err != nil {
			return nil, false, err
		}
		if sq.correlated() {
			return nil, false, errNotConst
		}
		ref, err := t.subRef(sq, "scalar")
		return ref, true, err
	}
	return nil, false, errNotConst
}

// typedLiteral evaluates the constructor functions Mongo users expect: ObjectId('…'),
// ISODate('…'), DATE('…'), NOW(), UUID('…') and JSON('…') for documents and arrays.
func (t *tr) typedLiteral(f *sqlparser.FuncExpr) (any, bool, error) {
	if strings.EqualFold(f.Name.String(), "dateadd") {
		return t.dateAddConst(f)
	}
	args := make([]any, 0, len(f.Exprs))
	for _, a := range f.Exprs {
		ae, ok := a.(*sqlparser.AliasedExpr)
		if !ok {
			return nil, false, errNotConst
		}
		v, _, err := t.constant(ae.Expr)
		if err != nil {
			return nil, false, err
		}
		args = append(args, v)
	}
	name := strings.ToLower(f.Name.String())
	str := func() (string, error) {
		if len(args) != 1 {
			return "", fmt.Errorf("%s() expects one argument", f.Name.String())
		}
		s, ok := args[0].(string)
		if !ok {
			return "", fmt.Errorf("%s() expects a string", f.Name.String())
		}
		return s, nil
	}
	switch name {
	case "now", "current_timestamp", "utc_timestamp", "sysdate", "localtimestamp",
		"getdate", "getutcdate", "sysdatetime", "sysutcdatetime", "sysdatetimeoffset":
		if len(args) == 0 {
			return time.Now().UTC().Truncate(time.Millisecond), true, nil
		}
	case "objectid", "oid":
		s, err := str()
		if err != nil {
			return nil, false, err
		}
		id, err := bson.ObjectIDFromHex(s)
		if err != nil {
			return nil, false, fmt.Errorf("ObjectId(%q): must be 24 hex characters", s)
		}
		return id, true, nil
	case "isodate", "date", "datetime", "timestamp", "todate":
		if len(args) == 1 {
			if ms, ok := args[0].(int64); ok {
				return time.UnixMilli(ms).UTC(), true, nil
			}
		}
		s, err := str()
		if err != nil {
			return nil, false, err
		}
		tm, ok := parseTime(s)
		if !ok {
			return nil, false, fmt.Errorf("%s(%q): use YYYY-MM-DD, optionally with THH:MM[:SS] and Z or ±HH:MM", f.Name.String(), s)
		}
		if name == "date" {
			tm = tm.Truncate(24 * time.Hour)
		}
		return tm, true, nil
	case "uuid":
		s, err := str()
		if err != nil {
			return nil, false, err
		}
		b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
		if err != nil || len(b) != 16 {
			return nil, false, fmt.Errorf("UUID(%q) is not a valid UUID", s)
		}
		return bson.Binary{Subtype: bson.TypeBinaryUUID, Data: b}, true, nil
	case "json", "ejson":
		s, err := str()
		if err != nil {
			return nil, false, err
		}
		var d bson.D
		if err := bson.UnmarshalExtJSON([]byte(`{"v":`+s+`}`), false, &d); err != nil {
			return nil, false, fmt.Errorf("JSON(...): %v", err)
		}
		return d[0].Value, true, nil
	}
	return nil, false, errNotConst
}

// candidates lists the BSON values a SQL literal may be stored as. Mongo compares only
// values of the same type, so '2024-01-01' must also be tried as a Date, a 24-hex string
// as an ObjectId, and (for equality) 42 as "42" and the other way round.
func candidates(v any, explicit, equality bool) []any {
	if explicit {
		return []any{v}
	}
	switch x := v.(type) {
	case string:
		var out []any
		if hexID.MatchString(x) {
			if id, err := bson.ObjectIDFromHex(x); err == nil {
				out = append(out, id)
			}
		}
		if tm, ok := parseTime(x); ok {
			out = append(out, tm)
		}
		out = append(out, x)
		if equality && numeric.MatchString(x) {
			if n, err := strconv.ParseInt(x, 10, 64); err == nil {
				out = append(out, n)
			} else if f, err := strconv.ParseFloat(x, 64); err == nil {
				out = append(out, f)
			}
		}
		return out
	case int64:
		if equality {
			return []any{x, strconv.FormatInt(x, 10)}
		}
	case float64:
		if equality {
			return []any{x, strconv.FormatFloat(x, 'f', -1, 64)}
		}
	}
	return []any{v}
}

// preprocess rewrites spellings the MySQL grammar rejects, outside quotes:
// ILIKE → LIKE (LIKE is already case-insensitive here) and DATE '…' / TIMESTAMP '…' → DATE('…').
func preprocess(sql string) string {
	sql = tsql(brackets(sql))
	var b strings.Builder
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		if c == '\'' || c == '"' || c == '`' {
			j := i + 1
			for j < n {
				if sql[j] == '\\' && c != '`' {
					j += 2
					continue
				}
				if sql[j] == c {
					if j+1 < n && sql[j+1] == c {
						j += 2
						continue
					}
					break
				}
				j++
			}
			if j >= n {
				j = n - 1
			}
			b.WriteString(sql[i : j+1])
			i = j + 1
			continue
		}
		if isWord(c) && (i == 0 || !isWord(sql[i-1])) {
			j := i
			for j < n && isWord(sql[j]) {
				j++
			}
			w := strings.ToLower(sql[i:j])
			switch w {
			case "ilike":
				b.WriteString("like")
				i = j
				continue
			case "date", "timestamp":
				k := j
				for k < n && (sql[k] == ' ' || sql[k] == '\t') {
					k++
				}
				if k > j && k < n && sql[k] == '\'' {
					end := strings.IndexByte(sql[k+1:], '\'')
					if end >= 0 {
						b.WriteString(sql[i:j] + "(" + sql[k:k+end+2] + ")")
						i = k + end + 2
						continue
					}
				}
			}
			b.WriteString(sql[i:j])
			i = j
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func isWord(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
