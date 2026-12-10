package sqlmongo

import (
	"fmt"
	"math"
	"strings"

	"github.com/xwb1989/sqlparser"
)

var aggFuncs = map[string]bool{"count": true, "count_big": true, "sum": true, "avg": true, "min": true, "max": true}

func isAggCall(e sqlparser.Expr) bool {
	f, ok := e.(*sqlparser.FuncExpr)
	return ok && aggFuncs[strings.ToLower(f.Name.String())]
}

// hasAgg reports whether an aggregate call (COUNT/SUM/…) appears anywhere in e.
func hasAgg(e sqlparser.Expr) bool {
	found := false
	_ = sqlparser.Walk(func(n sqlparser.SQLNode) (bool, error) {
		if _, ok := n.(*sqlparser.Subquery); ok {
			return false, nil // a subquery's aggregates are its own
		}
		if x, ok := n.(sqlparser.Expr); ok && isAggCall(x) {
			found = true
			return false, nil
		}
		return !found, nil
	}, e)
	return found
}

var cmpOps = map[string]string{
	sqlparser.EqualStr: "$eq", sqlparser.NullSafeEqualStr: "$eq", sqlparser.NotEqualStr: "$ne",
	sqlparser.LessThanStr: "$lt", sqlparser.LessEqualStr: "$lte", sqlparser.GreaterThanStr: "$gt", sqlparser.GreaterEqualStr: "$gte",
}

var mathOps = map[string]string{
	sqlparser.PlusStr: "$add", sqlparser.MinusStr: "$subtract", sqlparser.MultStr: "$multiply",
	sqlparser.DivStr: "$divide", sqlparser.ModStr: "$mod",
}

// unary functions that map 1:1 onto an aggregation operator.
var simpleFuncs = map[string]string{
	"lower": "$toLower", "lcase": "$toLower", "upper": "$toUpper", "ucase": "$toUpper",
	"length": "$strLenCP", "char_length": "$strLenCP", "character_length": "$strLenCP", "len": "$strLenCP",
	"abs": "$abs", "ceil": "$ceil", "ceiling": "$ceil", "floor": "$floor", "sqrt": "$sqrt", "exp": "$exp", "ln": "$ln", "log10": "$log10",
	"year": "$year", "month": "$month", "day": "$dayOfMonth", "dayofmonth": "$dayOfMonth", "dayofweek": "$dayOfWeek",
	"dayofyear": "$dayOfYear", "hour": "$hour", "minute": "$minute", "second": "$second", "week": "$week", "millisecond": "$millisecond",
	"tostring": "$toString", "tonumber": "$toDouble", "toint": "$toInt", "tolong": "$toLong", "todouble": "$toDouble",
	"todecimal": "$toDecimal", "tobool": "$toBool", "objectid": "$toObjectId", "isodate": "$toDate", "todate": "$toDate",
	"typeof": "$type", "type": "$type",
}

// agg translates a SQL expression into a MongoDB aggregation expression.
func (t *tr) agg(e sqlparser.Expr) (any, error) {
	if t.ref != nil {
		if v, ok, err := t.ref(e); ok || err != nil {
			return v, err
		}
	}
	if v, _, err := t.constant(e); err == nil {
		switch x := v.(type) {
		case string:
			if strings.HasPrefix(x, "$") {
				return Doc{"$literal": x}, nil
			}
		case SubRef:
			return Doc{"$literal": x}, nil
		}
		return v, nil
	} else if err != errNotConst {
		return nil, err
	}
	switch v := e.(type) {
	case *sqlparser.ColName:
		if ov, ok, err := t.outerVar(v, true); ok || err != nil {
			return ov, err
		}
		return "$" + t.path(v), nil
	case *sqlparser.Subquery:
		return t.scalarSub(v)
	case *sqlparser.ExistsExpr:
		return t.existsSub(v.Subquery)
	case *sqlparser.ParenExpr:
		return t.agg(v.Expr)
	case *sqlparser.AndExpr:
		return t.aggList("$and", v.Left, v.Right)
	case *sqlparser.OrExpr:
		return t.aggList("$or", v.Left, v.Right)
	case *sqlparser.NotExpr:
		x, err := t.agg(v.Expr)
		return Doc{"$not": []any{x}}, err
	case *sqlparser.UnaryExpr:
		x, err := t.agg(v.Expr)
		if err != nil {
			return nil, err
		}
		switch v.Operator {
		case sqlparser.UMinusStr:
			return Doc{"$multiply": []any{-1, x}}, nil
		case sqlparser.UPlusStr:
			return x, nil
		case sqlparser.BangStr:
			return Doc{"$not": []any{x}}, nil
		}
	case *sqlparser.BinaryExpr:
		l, err := t.agg(v.Left)
		if err != nil {
			return nil, err
		}
		r, err := t.agg(v.Right)
		if err != nil {
			return nil, err
		}
		// SQL Server concatenates strings with +.
		if v.Operator == sqlparser.PlusStr && (stringy(l) || stringy(r)) {
			var parts []any
			for _, x := range []any{l, r} {
				if d, ok := x.(Doc); ok && len(d) == 1 && d["$concat"] != nil {
					parts = append(parts, d["$concat"].([]any)...)
				} else {
					parts = append(parts, x)
				}
			}
			return Doc{"$concat": parts}, nil
		}
		if op, ok := mathOps[v.Operator]; ok {
			return Doc{op: []any{l, r}}, nil
		}
		if v.Operator == sqlparser.IntDivStr {
			return Doc{"$trunc": Doc{"$divide": []any{l, r}}}, nil
		}
	case *sqlparser.ComparisonExpr:
		return t.aggCompare(v)
	case *sqlparser.IsExpr:
		x, err := t.agg(v.Expr)
		if err != nil {
			return nil, err
		}
		isNull := Doc{"$in": []any{Doc{"$type": x}, []any{"null", "missing"}}}
		switch v.Operator {
		case sqlparser.IsNullStr:
			return isNull, nil
		case sqlparser.IsNotNullStr:
			return Doc{"$not": []any{isNull}}, nil
		case sqlparser.IsTrueStr:
			return Doc{"$eq": []any{x, true}}, nil
		case sqlparser.IsNotTrueStr:
			return Doc{"$ne": []any{x, true}}, nil
		case sqlparser.IsFalseStr:
			return Doc{"$eq": []any{x, false}}, nil
		case sqlparser.IsNotFalseStr:
			return Doc{"$ne": []any{x, false}}, nil
		}
	case *sqlparser.RangeCond:
		x, err := t.agg(v.Left)
		if err != nil {
			return nil, err
		}
		lo, err := t.agg(v.From)
		if err != nil {
			return nil, err
		}
		hi, err := t.agg(v.To)
		if err != nil {
			return nil, err
		}
		in := Doc{"$and": []any{Doc{"$gte": []any{x, lo}}, Doc{"$lte": []any{x, hi}}}}
		if v.Operator == sqlparser.NotBetweenStr {
			return Doc{"$not": []any{in}}, nil
		}
		return in, nil
	case *sqlparser.CaseExpr:
		return t.aggCase(v)
	case *sqlparser.FuncExpr:
		return t.aggFunc(v)
	case *sqlparser.SubstrExpr:
		x, err := t.agg(v.Name)
		if err != nil {
			return nil, err
		}
		return t.substr(x, v.From, v.To)
	case *sqlparser.ConvertExpr:
		x, err := t.agg(v.Expr)
		if err != nil {
			return nil, err
		}
		to := map[string]string{"signed": "$toLong", "unsigned": "$toLong", "integer": "$toLong", "int": "$toLong",
			"decimal": "$toDecimal", "char": "$toString", "nchar": "$toString", "binary": "$toString",
			"date": "$toDate", "datetime": "$toDate", "json": "$toString"}[strings.ToLower(v.Type.Type)]
		if to != "" {
			return Doc{to: x}, nil
		}
	}
	return nil, fmt.Errorf("unsupported expression %q", sqlparser.String(e))
}

func (t *tr) aggList(op string, l, r sqlparser.Expr) (any, error) {
	var list []any
	for _, side := range []sqlparser.Expr{l, r} {
		x, err := t.agg(side)
		if err != nil {
			return nil, err
		}
		if d, ok := x.(Doc); ok && len(d) == 1 {
			if inner, ok := d[op].([]any); ok {
				list = append(list, inner...)
				continue
			}
		}
		list = append(list, x)
	}
	return Doc{op: list}, nil
}

func (t *tr) aggCompare(v *sqlparser.ComparisonExpr) (any, error) {
	l, err := t.agg(v.Left)
	if err != nil {
		return nil, err
	}
	if op, ok := cmpOps[v.Operator]; ok {
		r, err := t.agg(v.Right)
		if err != nil {
			return nil, err
		}
		// A correlated key (inner.ref = outer.id) matches across storage types,
		// like a JOIN key: ObjectId ↔ hex string, number ↔ numeric string.
		if op == "$eq" || op == "$ne" {
			for _, p := range [][2]any{{l, r}, {r, l}} {
				if isLetVar(p[1]) && !isLetVar(p[0]) {
					in := Doc{"$in": []any{p[0], keyCandidates(p[1])}}
					if op == "$ne" {
						return Doc{"$not": []any{in}}, nil
					}
					return in, nil
				}
			}
		}
		return Doc{op: []any{l, r}}, nil
	}
	switch v.Operator {
	case sqlparser.InStr, sqlparser.NotInStr:
		if sq, ok := v.Right.(*sqlparser.Subquery); ok {
			in, err := t.inSub(l, sq)
			if err != nil {
				return nil, err
			}
			if v.Operator == sqlparser.NotInStr {
				return Doc{"$not": []any{in}}, nil
			}
			return in, nil
		}
		tuple, ok := v.Right.(sqlparser.ValTuple)
		if !ok {
			return nil, fmt.Errorf("IN expects a list of values")
		}
		list := make([]any, 0, len(tuple))
		for _, x := range tuple {
			y, err := t.agg(x)
			if err != nil {
				return nil, err
			}
			list = append(list, y)
		}
		in := Doc{"$in": []any{l, list}}
		if v.Operator == sqlparser.NotInStr {
			return Doc{"$not": []any{in}}, nil
		}
		return in, nil
	case sqlparser.LikeStr, sqlparser.NotLikeStr, sqlparser.RegexpStr, sqlparser.NotRegexpStr:
		p, _, err := t.constant(v.Right)
		s, ok := p.(string)
		if err != nil || !ok {
			return nil, fmt.Errorf("%s expects a constant string pattern", strings.ToUpper(v.Operator))
		}
		m := Doc{"input": Doc{"$toString": l}}
		if v.Operator == sqlparser.LikeStr || v.Operator == sqlparser.NotLikeStr {
			m["regex"], m["options"] = likeToRegex(s), "i"
		} else {
			m["regex"] = s
		}
		re := Doc{"$regexMatch": m}
		if v.Operator == sqlparser.NotLikeStr || v.Operator == sqlparser.NotRegexpStr {
			return Doc{"$not": []any{re}}, nil
		}
		return re, nil
	}
	return nil, fmt.Errorf("unsupported operator %s", v.Operator)
}

func (t *tr) aggCase(v *sqlparser.CaseExpr) (any, error) {
	var subject any
	if v.Expr != nil {
		s, err := t.agg(v.Expr)
		if err != nil {
			return nil, err
		}
		subject = s
	}
	branches := make([]any, 0, len(v.Whens))
	for _, w := range v.Whens {
		cond, err := t.agg(w.Cond)
		if err != nil {
			return nil, err
		}
		if v.Expr != nil {
			cond = Doc{"$eq": []any{subject, cond}}
		}
		then, err := t.agg(w.Val)
		if err != nil {
			return nil, err
		}
		branches = append(branches, Doc{"case": cond, "then": then})
	}
	var def any
	if v.Else != nil {
		d, err := t.agg(v.Else)
		if err != nil {
			return nil, err
		}
		def = d
	}
	return Doc{"$switch": Doc{"branches": branches, "default": def}}, nil
}

func (t *tr) args(f *sqlparser.FuncExpr) ([]any, error) {
	out := make([]any, 0, len(f.Exprs))
	for _, a := range f.Exprs {
		ae, ok := a.(*sqlparser.AliasedExpr)
		if !ok {
			return nil, fmt.Errorf("%s(*) is invalid", f.Name.String())
		}
		x, err := t.agg(ae.Expr)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func (t *tr) aggFunc(f *sqlparser.FuncExpr) (any, error) {
	name := strings.ToLower(f.Name.String())
	if aggFuncs[name] {
		return nil, fmt.Errorf("%s() is only allowed in SELECT, HAVING or ORDER BY of an aggregate query", strings.ToUpper(name))
	}
	if name == "substring" || name == "substr" || name == "mid" {
		if len(f.Exprs) < 2 || len(f.Exprs) > 3 {
			return nil, fmt.Errorf("%s(str, pos[, len])", name)
		}
		x, err := t.agg(f.Exprs[0].(*sqlparser.AliasedExpr).Expr)
		if err != nil {
			return nil, err
		}
		var to sqlparser.Expr
		if len(f.Exprs) == 3 {
			to = f.Exprs[2].(*sqlparser.AliasedExpr).Expr
		}
		return t.substr(x, f.Exprs[1].(*sqlparser.AliasedExpr).Expr, to)
	}
	switch name {
	case "dateadd", "datediff", "datepart", "datename":
		return t.dateFunc(name, f)
	}
	args, err := t.args(f)
	if err != nil {
		return nil, err
	}
	want := func(n int) error {
		if len(args) != n {
			return fmt.Errorf("%s() expects %d argument(s)", f.Name.String(), n)
		}
		return nil
	}
	if op, ok := simpleFuncs[name]; ok {
		if err := want(1); err != nil {
			return nil, err
		}
		return Doc{op: args[0]}, nil
	}
	switch name {
	case "now", "current_timestamp", "utc_timestamp", "sysdate", "localtimestamp", "getdate", "getutcdate", "sysdatetime", "sysutcdatetime":
		return "$$NOW", nil
	case "date":
		if err := want(1); err != nil {
			return nil, err
		}
		return truncDay(args[0]), nil
	case "datefromparts":
		if err := want(3); err != nil {
			return nil, err
		}
		return Doc{"$dateFromParts": Doc{"year": args[0], "month": args[1], "day": args[2]}}, nil
	case "isnull":
		// SQL Server ISNULL(x, default); MySQL ISNULL(x) tests for NULL.
		if len(args) == 1 {
			return Doc{"$in": []any{Doc{"$type": args[0]}, []any{"null", "missing"}}}, nil
		}
		if err := want(2); err != nil {
			return nil, err
		}
		return Doc{"$ifNull": args}, nil
	case "iif":
		if err := want(3); err != nil {
			return nil, err
		}
		return Doc{"$cond": args}, nil
	case "charindex":
		if len(args) < 2 || len(args) > 3 {
			return nil, fmt.Errorf("CHARINDEX(find, string[, start])")
		}
		idx := []any{Doc{"$toString": args[1]}, args[0]}
		if len(args) == 3 {
			idx = append(idx, Doc{"$max": []any{0, Doc{"$subtract": []any{args[2], 1}}}})
		}
		return Doc{"$add": []any{Doc{"$indexOfCP": idx}, 1}}, nil
	case "left":
		if err := want(2); err != nil {
			return nil, err
		}
		return Doc{"$substrCP": []any{Doc{"$toString": args[0]}, 0, args[1]}}, nil
	case "right":
		if err := want(2); err != nil {
			return nil, err
		}
		s := Doc{"$toString": args[0]}
		return Doc{"$substrCP": []any{s, Doc{"$max": []any{0, Doc{"$subtract": []any{Doc{"$strLenCP": s}, args[1]}}}}, args[1]}}, nil
	case "replace":
		if err := want(3); err != nil {
			return nil, err
		}
		return Doc{"$replaceAll": Doc{"input": args[0], "find": args[1], "replacement": args[2]}}, nil
	case "concat":
		return Doc{"$concat": args}, nil
	case "trim", "ltrim", "rtrim":
		if err := want(1); err != nil {
			return nil, err
		}
		return Doc{"$" + name: Doc{"input": args[0]}}, nil
	case "round":
		if len(args) == 1 {
			args = append(args, 0)
		}
		return Doc{"$round": args}, nil
	case "power", "pow":
		if err := want(2); err != nil {
			return nil, err
		}
		return Doc{"$pow": args}, nil
	case "mod":
		if err := want(2); err != nil {
			return nil, err
		}
		return Doc{"$mod": args}, nil
	case "coalesce", "ifnull":
		if len(args) < 2 {
			return nil, fmt.Errorf("%s() expects at least 2 arguments", f.Name.String())
		}
		out := args[len(args)-1]
		for i := len(args) - 2; i >= 0; i-- {
			out = Doc{"$ifNull": []any{args[i], out}}
		}
		return out, nil
	case "nullif":
		if err := want(2); err != nil {
			return nil, err
		}
		return Doc{"$cond": []any{Doc{"$eq": []any{args[0], args[1]}}, nil, args[0]}}, nil
	case "if":
		if err := want(3); err != nil {
			return nil, err
		}
		return Doc{"$cond": args}, nil
	case "size", "array_length", "cardinality":
		if err := want(1); err != nil {
			return nil, err
		}
		return Doc{"$size": Doc{"$ifNull": []any{args[0], []any{}}}}, nil
	case "greatest", "least":
		op := map[string]string{"greatest": "$max", "least": "$min"}[name]
		return Doc{op: args}, nil
	}
	return nil, fmt.Errorf("unsupported function %s()", f.Name.String())
}

// isLetVar reports a $lookup let variable reference ($$o0, $$l1).
func isLetVar(x any) bool {
	s, ok := x.(string)
	return ok && len(s) > 3 && strings.HasPrefix(s, "$$") && (s[2] == 'o' || s[2] == 'l') && s[3] >= '0' && s[3] <= '9'
}

// stringy reports whether an aggregation expression is known to produce a string.
func stringy(x any) bool {
	switch v := x.(type) {
	case string:
		return !strings.HasPrefix(v, "$")
	case Doc:
		for _, op := range []string{"$concat", "$toString", "$toUpper", "$toLower", "$substrCP", "$trim", "$ltrim", "$rtrim", "$replaceAll"} {
			if _, ok := v[op]; ok {
				return true
			}
		}
		if l, ok := v["$literal"].(string); ok {
			return l != ""
		}
	}
	return false
}

// truncDay drops the time of day (UTC). $dateTrunc needs MongoDB 5.0; this works on 4.x.
func truncDay(d any) Doc {
	return Doc{"$dateFromParts": Doc{"year": Doc{"$year": d}, "month": Doc{"$month": d}, "day": Doc{"$dayOfMonth": d}}}
}

// substr maps SQL's 1-based SUBSTRING(str, pos[, len]) onto $substrCP.
func (t *tr) substr(x any, from, length sqlparser.Expr) (any, error) {
	pos, err := t.agg(from)
	if err != nil {
		return nil, err
	}
	if n, ok := pos.(int64); ok {
		pos = n - 1
	} else {
		pos = Doc{"$subtract": []any{pos, 1}}
	}
	var count any = int64(math.MaxInt32)
	if length != nil {
		if count, err = t.agg(length); err != nil {
			return nil, err
		}
	}
	return Doc{"$substrCP": []any{Doc{"$toString": x}, pos, count}}, nil
}
