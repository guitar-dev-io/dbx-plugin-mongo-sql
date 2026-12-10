package sqlmongo

import (
	"fmt"
	"strings"

	"github.com/xwb1989/sqlparser"
)

// filter translates a WHERE/condition into a query filter. Comparisons of a field with
// constants become native operators (index friendly); anything else (functions, arithmetic,
// field-to-field comparisons) becomes {$expr: …}.
func (t *tr) filter(e sqlparser.Expr) (Doc, error) {
	switch v := e.(type) {
	case *sqlparser.ParenExpr:
		return t.filter(v.Expr)
	case *sqlparser.AndExpr:
		return t.logical("$and", v.Left, v.Right)
	case *sqlparser.OrExpr:
		return t.logical("$or", v.Left, v.Right)
	case *sqlparser.NotExpr:
		inner, err := t.filter(v.Expr)
		if err != nil {
			return nil, err
		}
		return Doc{"$nor": []any{inner}}, nil
	case *sqlparser.ColName:
		if !t.isOuter(v) {
			return Doc{t.path(v): true}, nil
		}
	case *sqlparser.ExistsExpr:
		x, err := t.existsSub(v.Subquery)
		if err != nil {
			return nil, err
		}
		return Doc{"$expr": x}, nil
	case sqlparser.BoolVal:
		return Doc{"$expr": bool(v)}, nil
	case *sqlparser.ComparisonExpr:
		if d, ok, err := t.comparison(v); ok || err != nil {
			return d, err
		}
	case *sqlparser.IsExpr:
		if c, ok := v.Expr.(*sqlparser.ColName); ok && !t.isOuter(c) {
			f := t.path(c)
			switch v.Operator {
			case sqlparser.IsNullStr:
				return Doc{f: nil}, nil
			case sqlparser.IsNotNullStr:
				return Doc{f: Doc{"$ne": nil}}, nil
			case sqlparser.IsTrueStr:
				return Doc{f: true}, nil
			case sqlparser.IsNotTrueStr:
				return Doc{f: Doc{"$ne": true}}, nil
			case sqlparser.IsFalseStr:
				return Doc{f: false}, nil
			case sqlparser.IsNotFalseStr:
				return Doc{f: Doc{"$ne": false}}, nil
			}
		}
	case *sqlparser.RangeCond:
		if d, ok, err := t.between(v); ok || err != nil {
			return d, err
		}
	}
	x, err := t.agg(e)
	if err != nil {
		return nil, err
	}
	return Doc{"$expr": x}, nil
}

// logical joins conditions, flattening a AND b AND c into one $and list.
func (t *tr) logical(op string, l, r sqlparser.Expr) (Doc, error) {
	var list []any
	for _, side := range []sqlparser.Expr{l, r} {
		d, err := t.filter(side)
		if err != nil {
			return nil, err
		}
		if inner, ok := d[op].([]any); ok && len(d) == 1 {
			list = append(list, inner...)
		} else {
			list = append(list, d)
		}
	}
	return Doc{op: list}, nil
}

var flipOp = map[string]string{
	sqlparser.LessThanStr:      sqlparser.GreaterThanStr,
	sqlparser.GreaterThanStr:   sqlparser.LessThanStr,
	sqlparser.LessEqualStr:     sqlparser.GreaterEqualStr,
	sqlparser.GreaterEqualStr:  sqlparser.LessEqualStr,
	sqlparser.EqualStr:         sqlparser.EqualStr,
	sqlparser.NotEqualStr:      sqlparser.NotEqualStr,
	sqlparser.NullSafeEqualStr: sqlparser.NullSafeEqualStr,
}

var rangeOp = map[string]string{
	sqlparser.LessThanStr:     "$lt",
	sqlparser.LessEqualStr:    "$lte",
	sqlparser.GreaterThanStr:  "$gt",
	sqlparser.GreaterEqualStr: "$gte",
}

// comparison handles `field op constant` (either way round). ok=false means the
// comparison needs an aggregation expression instead.
func (t *tr) comparison(v *sqlparser.ComparisonExpr) (Doc, bool, error) {
	op, left, right := v.Operator, v.Left, v.Right
	if _, isCol := left.(*sqlparser.ColName); !isCol {
		if _, rCol := right.(*sqlparser.ColName); rCol && flipOp[op] != "" {
			if _, _, err := t.constant(left); err == nil {
				op, left, right = flipOp[op], right, left
			}
		}
	}
	c, ok := left.(*sqlparser.ColName)
	if !ok || t.isOuter(c) {
		return nil, false, nil
	}
	field := t.path(c)
	switch op {
	case sqlparser.InStr, sqlparser.NotInStr:
		if sq, ok := right.(*sqlparser.Subquery); ok {
			s, err := t.sub(sq)
			if err != nil || s.correlated() {
				return nil, false, err
			}
			ref, err := t.subRef(s, "list")
			if err != nil {
				return nil, false, err
			}
			if op == sqlparser.NotInStr {
				return Doc{field: Doc{"$nin": ref}}, true, nil
			}
			return Doc{field: Doc{"$in": ref}}, true, nil
		}
		tuple, ok := right.(sqlparser.ValTuple)
		if !ok {
			return nil, false, fmt.Errorf("IN expects a list of values (subqueries are not supported)")
		}
		var vals []any
		for _, e := range tuple {
			x, explicit, err := t.constant(e)
			if err == errNotConst {
				return nil, false, nil
			}
			if err != nil {
				return nil, false, err
			}
			vals = append(vals, candidates(x, explicit, true)...)
		}
		if op == sqlparser.NotInStr {
			return Doc{field: Doc{"$nin": vals}}, true, nil
		}
		return Doc{field: Doc{"$in": vals}}, true, nil
	case sqlparser.LikeStr, sqlparser.NotLikeStr, sqlparser.RegexpStr, sqlparser.NotRegexpStr:
		x, _, err := t.constant(right)
		if err == errNotConst {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		s, ok := x.(string)
		if !ok {
			return nil, false, fmt.Errorf("%s expects a string pattern", strings.ToUpper(op))
		}
		var re Doc
		if op == sqlparser.LikeStr || op == sqlparser.NotLikeStr {
			re = Doc{"$regex": likeToRegex(s), "$options": "i"}
		} else {
			re = Doc{"$regex": s}
		}
		if op == sqlparser.NotLikeStr || op == sqlparser.NotRegexpStr {
			return Doc{field: Doc{"$not": re}}, true, nil
		}
		return Doc{field: re}, true, nil
	}
	x, explicit, err := t.constant(right)
	if err == errNotConst {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	switch op {
	case sqlparser.EqualStr, sqlparser.NullSafeEqualStr, sqlparser.NotEqualStr:
		// `x = NULL` is never true in SQL; people mean IS NULL.
		vals := candidates(x, explicit, true)
		if op == sqlparser.NotEqualStr {
			if len(vals) == 1 {
				return Doc{field: Doc{"$ne": vals[0]}}, true, nil
			}
			return Doc{field: Doc{"$nin": vals}}, true, nil
		}
		if len(vals) == 1 {
			return Doc{field: vals[0]}, true, nil
		}
		return Doc{field: Doc{"$in": vals}}, true, nil
	}
	mop, ok := rangeOp[op]
	if !ok {
		return nil, false, nil
	}
	vals := candidates(x, explicit, false)
	if len(vals) == 1 {
		return Doc{field: Doc{mop: vals[0]}}, true, nil
	}
	alts := make([]any, 0, len(vals))
	for _, val := range vals {
		alts = append(alts, Doc{field: Doc{mop: val}})
	}
	return Doc{"$or": alts}, true, nil
}

func (t *tr) between(v *sqlparser.RangeCond) (Doc, bool, error) {
	c, ok := v.Left.(*sqlparser.ColName)
	if !ok || t.isOuter(c) {
		return nil, false, nil
	}
	from, fe, err := t.constant(v.From)
	if err != nil {
		return nil, false, ignoreNotConst(err)
	}
	to, te, err := t.constant(v.To)
	if err != nil {
		return nil, false, ignoreNotConst(err)
	}
	field := t.path(c)
	fs, ts := candidates(from, fe, false), candidates(to, te, false)
	// Pair the bounds by storage type: dates with dates, strings with strings.
	type pair struct{ lo, hi any }
	var pairs []pair
	for _, a := range fs {
		for _, b := range ts {
			if sameKind(a, b) {
				pairs = append(pairs, pair{a, b})
				break
			}
		}
	}
	if len(pairs) == 0 {
		pairs = []pair{{from, to}}
	}
	out := make([]any, 0, len(pairs))
	for _, p := range pairs {
		if v.Operator == sqlparser.NotBetweenStr {
			out = append(out, Doc{"$or": []any{Doc{field: Doc{"$lt": p.lo}}, Doc{field: Doc{"$gt": p.hi}}}})
		} else {
			out = append(out, Doc{field: Doc{"$gte": p.lo, "$lte": p.hi}})
		}
	}
	if len(out) == 1 {
		return out[0].(Doc), true, nil
	}
	if v.Operator == sqlparser.NotBetweenStr {
		return Doc{"$and": out}, true, nil
	}
	return Doc{"$or": out}, true, nil
}

func ignoreNotConst(err error) error {
	if err == errNotConst {
		return nil
	}
	return err
}

func sameKind(a, b any) bool {
	num := func(x any) bool {
		switch x.(type) {
		case int64, float64:
			return true
		}
		return false
	}
	if num(a) && num(b) {
		return true
	}
	return fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b)
}

// likeToRegex converts a SQL LIKE pattern into a regular expression; `\` escapes % and _.
// A leading or trailing % needs no regex, so 'abc%' becomes ^abc (a prefix match).
func likeToRegex(p string) string {
	var b strings.Builder
	rs := []rune(p)
	start, end := 0, len(rs)
	lead := end > 0 && rs[0] == '%'
	for start < end && rs[start] == '%' {
		start++
	}
	trail := false
	for end > start && rs[end-1] == '%' && (end-2 < start || rs[end-2] != '\\') {
		end--
		trail = true
	}
	if !lead {
		b.WriteByte('^')
	}
	for i := start; i < end; i++ {
		r := rs[i]
		switch r {
		case '\\':
			if i+1 < end {
				i++
				b.WriteString(regexpQuote(rs[i]))
				continue
			}
			b.WriteString(`\\`)
		case '%':
			b.WriteString(".*")
		case '_':
			b.WriteByte('.')
		case '[':
			// SQL Server character class: [a-c], [^a-c]; [ without ] is literal.
			j := i + 1
			if j < end && rs[j] == '^' {
				j++
			}
			if j < end && rs[j] == ']' {
				j++
			}
			for j < end && rs[j] != ']' {
				j++
			}
			if j >= end {
				b.WriteString(`\[`)
				continue
			}
			b.WriteByte('[')
			for _, r := range rs[i+1 : j] {
				if r == '\\' || r == '[' {
					b.WriteByte('\\')
				}
				b.WriteRune(r)
			}
			b.WriteByte(']')
			i = j
		default:
			b.WriteString(regexpQuote(r))
		}
	}
	if !trail {
		b.WriteByte('$')
	}
	return b.String()
}

func regexpQuote(r rune) string {
	if strings.ContainsRune(`.+*?()[]{}^$|\`, r) {
		return `\` + string(r)
	}
	return string(r)
}
