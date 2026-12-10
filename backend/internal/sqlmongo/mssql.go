package sqlmongo

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xwb1989/sqlparser"
)

// SQL Server compatibility: T-SQL syntax is rewritten into the MySQL grammar the parser
// reads, and T-SQL date functions are translated to MongoDB 4.x operators.

var dateUnits = map[string]string{
	"year": "year", "yy": "year", "yyyy": "year",
	"quarter": "quarter", "qq": "quarter", "q": "quarter",
	"month": "month", "mm": "month", "m": "month",
	"dayofyear": "dayofyear", "dy": "dayofyear", "y": "dayofyear",
	"day": "day", "dd": "day", "d": "day",
	"week": "week", "wk": "week", "ww": "week",
	"weekday": "weekday", "dw": "weekday", "w": "weekday",
	"hour": "hour", "hh": "hour",
	"minute": "minute", "mi": "minute", "n": "minute",
	"second": "second", "ss": "second", "s": "second",
	"millisecond": "millisecond", "ms": "millisecond",
}

var unitMillis = map[string]int64{
	"day": 86400000, "dayofyear": 86400000, "weekday": 86400000, "week": 7 * 86400000,
	"hour": 3600000, "minute": 60000, "second": 1000, "millisecond": 1,
}

func (t *tr) unitArg(f *sqlparser.FuncExpr) (string, []sqlparser.Expr, error) {
	var exprs []sqlparser.Expr
	for _, a := range f.Exprs {
		ae, ok := a.(*sqlparser.AliasedExpr)
		if !ok {
			return "", nil, fmt.Errorf("%s(*) is invalid", f.Name.String())
		}
		exprs = append(exprs, ae.Expr)
	}
	if len(exprs) == 0 {
		return "", nil, fmt.Errorf("%s needs a date part", strings.ToUpper(f.Name.String()))
	}
	var raw string
	switch u := exprs[0].(type) {
	case *sqlparser.ColName:
		raw = u.Name.String()
	case *sqlparser.SQLVal:
		raw = string(u.Val)
	}
	unit, ok := dateUnits[strings.ToLower(raw)]
	if !ok {
		return "", nil, fmt.Errorf("%s: unknown date part %q", strings.ToUpper(f.Name.String()), sqlparser.String(exprs[0]))
	}
	return unit, exprs[1:], nil
}

// dateAddConst folds DATEADD(unit, n, date) with constant arguments, so
// `created > DATEADD(day, -7, GETDATE())` stays an index-friendly filter.
func (t *tr) dateAddConst(f *sqlparser.FuncExpr) (any, bool, error) {
	unit, rest, err := t.unitArg(f)
	if err != nil || len(rest) != 2 {
		return nil, false, errNotConst
	}
	nv, _, err := t.constant(rest[0])
	if err != nil {
		return nil, false, errNotConst
	}
	dv, _, err := t.constant(rest[1])
	if err != nil {
		return nil, false, errNotConst
	}
	n, ok := nv.(int64)
	if !ok {
		return nil, false, errNotConst
	}
	d, ok := dv.(time.Time)
	if !ok {
		s, isStr := dv.(string)
		if d, ok = parseTime(s); !isStr || !ok {
			return nil, false, errNotConst
		}
	}
	switch unit {
	case "year":
		return d.AddDate(int(n), 0, 0), true, nil
	case "quarter":
		return d.AddDate(0, int(n)*3, 0), true, nil
	case "month":
		return d.AddDate(0, int(n), 0), true, nil
	}
	return d.Add(time.Duration(n*unitMillis[unit]) * time.Millisecond), true, nil
}

// dateFunc translates DATEADD, DATEDIFF and DATEPART with operators available in MongoDB 4.x.
func (t *tr) dateFunc(name string, f *sqlparser.FuncExpr) (any, error) {
	unit, rest, err := t.unitArg(f)
	if err != nil {
		return nil, err
	}
	args := make([]any, len(rest))
	for i, e := range rest {
		if args[i], err = t.agg(e); err != nil {
			return nil, err
		}
	}
	part := func(d any) any {
		switch unit {
		case "year":
			return Doc{"$year": d}
		case "quarter":
			return Doc{"$ceil": Doc{"$divide": []any{Doc{"$month": d}, 3}}}
		case "month":
			return Doc{"$month": d}
		case "dayofyear":
			return Doc{"$dayOfYear": d}
		case "day":
			return Doc{"$dayOfMonth": d}
		case "week":
			return Doc{"$add": []any{Doc{"$week": d}, 1}}
		case "weekday":
			return Doc{"$dayOfWeek": d}
		case "hour":
			return Doc{"$hour": d}
		case "minute":
			return Doc{"$minute": d}
		case "second":
			return Doc{"$second": d}
		}
		return Doc{"$millisecond": d}
	}
	switch name {
	case "datepart", "datename":
		if len(args) != 1 {
			return nil, fmt.Errorf("DATEPART(part, date)")
		}
		return part(args[0]), nil
	case "dateadd":
		if len(args) != 2 {
			return nil, fmt.Errorf("DATEADD(part, number, date)")
		}
		n, d := args[0], args[1]
		months := map[string]int64{"year": 12, "quarter": 3, "month": 1}[unit]
		if months == 0 {
			return Doc{"$add": []any{d, Doc{"$multiply": []any{n, unitMillis[unit]}}}}, nil
		}
		return Doc{"$dateFromParts": Doc{
			"year": Doc{"$year": d}, "month": Doc{"$add": []any{Doc{"$month": d}, Doc{"$multiply": []any{n, months}}}},
			"day": Doc{"$dayOfMonth": d}, "hour": Doc{"$hour": d}, "minute": Doc{"$minute": d},
			"second": Doc{"$second": d}, "millisecond": Doc{"$millisecond": d},
		}}, nil
	}
	// DATEDIFF counts unit boundaries crossed between the two dates, like SQL Server (UTC).
	if len(args) != 2 {
		return nil, fmt.Errorf("DATEDIFF(part, start, end)")
	}
	a, b := args[0], args[1]
	diff := func(x, y any) any { return Doc{"$subtract": []any{y, x}} }
	switch unit {
	case "year":
		return diff(Doc{"$year": a}, Doc{"$year": b}), nil
	case "quarter", "month":
		idx := func(d any) any {
			return Doc{"$add": []any{Doc{"$multiply": []any{Doc{"$year": d}, 12}}, Doc{"$subtract": []any{Doc{"$month": d}, 1}}}}
		}
		if unit == "month" {
			return diff(idx(a), idx(b)), nil
		}
		q := func(d any) any { return Doc{"$floor": Doc{"$divide": []any{idx(d), 3}}} }
		return diff(q(a), q(b)), nil
	}
	ms := unitMillis[unit]
	at := func(d any) any { return Doc{"$floor": Doc{"$divide": []any{Doc{"$toLong": d}, ms}}} }
	return diff(at(a), at(b)), nil
}

var (
	reTop      = regexp.MustCompile(`(?i)\bselect(\s+(?:distinct|all))?\s+top\s*(?:\(\s*(\d+)\s*\)|(\d+))(\s+percent)?(\s+with\s+ties)?`)
	reWriteTop = regexp.MustCompile(`(?i)\b(update|delete)\s+top\s*\(\s*(\d+)\s*\)`)
	reOffset   = regexp.MustCompile(`(?i)\boffset\s+(\d+)\s+rows?(?:\s+fetch\s+(?:next|first)\s+(\d+)\s+rows?\s+only)?`)
	reHints    = regexp.MustCompile(`(?i)\bwith\s*\(\s*(?:nolock|readuncommitted|readcommitted|readpast|rowlock|updlock|holdlock|paglock|tablock|tablockx|xlock|nowait|serializable)(?:\s*,\s*\w+)*\s*\)`)
	reCastType = regexp.MustCompile(`(?i)\bas\s+(n?varchar|n?char|ntext|text|sysname|uniqueidentifier|bigint|int|integer|smallint|tinyint|bit|float|real|money|smallmoney|numeric|decimal|datetime2|datetimeoffset|smalldatetime|datetime|date)(\s*\(\s*(?:\d+|max)\s*(?:,\s*\d+\s*)?\))?`)
)

// sqlType maps a T-SQL type name onto a type the MySQL grammar accepts in CAST.
func sqlType(t string) string {
	switch strings.ToLower(t) {
	case "varchar", "nvarchar", "char", "nchar", "ntext", "text", "sysname", "uniqueidentifier":
		return "char"
	case "bigint", "int", "integer", "smallint", "tinyint", "bit":
		return "signed"
	case "float", "real", "money", "smallmoney", "numeric", "decimal":
		return "decimal"
	case "date":
		return "date"
	}
	return "datetime"
}

// mask hides quoted strings and identifiers behind placeholders so T-SQL rewrites can use
// regular expressions safely; unmask puts them back.
func mask(sql string) (string, []string) {
	var b strings.Builder
	var saved []string
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		if c != '\'' && c != '"' && c != '`' {
			b.WriteByte(c)
			i++
			continue
		}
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
		saved = append(saved, sql[i:j+1])
		fmt.Fprintf(&b, "\x00%d\x00", len(saved)-1)
		i = j + 1
	}
	return b.String(), saved
}

var reMasked = regexp.MustCompile("\x00(\\d+)\x00")

func unmask(s string, saved []string) string {
	return reMasked.ReplaceAllStringFunc(s, func(m string) string {
		i, _ := strconv.Atoi(m[1 : len(m)-1])
		return saved[i]
	})
}

// brackets turns T-SQL [identifiers] into `identifiers` and N'text' into 'text'.
func brackets(sql string) string {
	var b strings.Builder
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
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
		case c == '[':
			j := i + 1
			var id strings.Builder
			for j < n {
				if sql[j] == ']' {
					if j+1 < n && sql[j+1] == ']' {
						id.WriteByte(']')
						j += 2
						continue
					}
					break
				}
				id.WriteByte(sql[j])
				j++
			}
			if j >= n {
				b.WriteString(sql[i:])
				return b.String()
			}
			b.WriteString("`" + strings.ReplaceAll(id.String(), "`", "``") + "`")
			i = j + 1
		case (c == 'N' || c == 'n') && i+1 < n && sql[i+1] == '\'' && (i == 0 || !isWord(sql[i-1])):
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// scopeEnd finds where the query at position i ends: the ')' closing its subquery, or the end.
func scopeEnd(s string, i int) int {
	depth := 0
	for ; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return len(s)
}

// matchParen returns the index of the ')' matching the '(' at i, or -1.
func matchParen(s string, i int) int {
	depth := 0
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// splitArgs splits a call's argument text on top-level commas.
func splitArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

var reConvert = regexp.MustCompile(`(?i)\bconvert\s*\(`)
var reCast = regexp.MustCompile(`(?i)\bcast\s*\(`)

// tsql rewrites T-SQL syntax: TOP, OFFSET … FETCH, table hints, CONVERT(type, x) and
// T-SQL type names in CAST.
func tsql(sql string) string {
	s, saved := mask(sql)
	// CONVERT(type[(n)], expr[, style]) → CAST(expr AS type)
	for {
		loc := reConvert.FindStringIndex(s)
		if loc == nil {
			break
		}
		open := loc[1] - 1
		close := matchParen(s, open)
		if close < 0 {
			break
		}
		args := splitArgs(s[open+1 : close])
		typ := strings.TrimSpace(args[0])
		if m := regexp.MustCompile(`(?i)^([a-z0-9]+)\s*(\(.*\))?$`).FindStringSubmatch(typ); m != nil && len(args) >= 2 && isTypeName(m[1]) {
			s = s[:loc[0]] + "cast(" + strings.TrimSpace(args[1]) + " as " + sqlType(m[1]) + ")" + s[close+1:]
			continue
		}
		// MySQL CONVERT(expr, type): leave it, but stop matching this occurrence.
		s = s[:loc[0]] + "\x01onvert(" + s[open+1:]
	}
	s = strings.ReplaceAll(s, "\x01onvert(", "convert(")
	// CAST(x AS VARCHAR(50)) → CAST(x AS char); only inside CAST(…), not select aliases.
	for _, loc := range reCast.FindAllStringIndex(s, -1) {
		open := loc[1] - 1
		if close := matchParen(s, open); close > 0 {
			inner := reCastType.ReplaceAllStringFunc(s[open:close], func(m string) string {
				return "as " + sqlType(reCastType.FindStringSubmatch(m)[1])
			})
			s = s[:open] + inner + s[close:]
		}
	}
	s = reHints.ReplaceAllString(s, "")
	// OFFSET n ROWS FETCH NEXT m ROWS ONLY → LIMIT n, m
	s = reOffset.ReplaceAllStringFunc(s, func(m string) string {
		g := reOffset.FindStringSubmatch(m)
		if g[2] == "" {
			return "limit " + g[1] + ", 1000000000"
		}
		return "limit " + g[1] + ", " + g[2]
	})
	// SELECT TOP n … → SELECT … LIMIT n, at the end of that query (or subquery).
	for {
		loc := reTop.FindStringSubmatchIndex(s)
		if loc == nil {
			break
		}
		n := ""
		for _, g := range []int{4, 6} {
			if loc[g] >= 0 {
				n = s[loc[g]:loc[g+1]]
			}
		}
		head := s[loc[0] : loc[0]+6]
		if loc[2] >= 0 {
			head += s[loc[2]:loc[3]]
		}
		end := scopeEnd(s, loc[1])
		body := s[loc[1]:end]
		limit := " limit " + n
		if regexp.MustCompile(`(?i)\blimit\b`).MatchString(body) {
			limit = ""
		}
		trail := strings.TrimRight(body, " \t\r\n;")
		s = s[:loc[0]] + head + trail + limit + body[len(trail):] + s[end:]
	}
	// UPDATE TOP (n) / DELETE TOP (n) → … LIMIT n
	if m := reWriteTop.FindStringSubmatchIndex(s); m != nil {
		n := s[m[4]:m[5]]
		s = s[:m[0]] + s[m[2]:m[3]] + s[m[1]:]
		s = strings.TrimRight(s, " \t\r\n;") + " limit " + n
	}
	return unmask(s, saved)
}

func isTypeName(w string) bool {
	return reCastType.MatchString("as " + w)
}
