// Package sqlmongo translates a subset of SQL SELECT into MongoDB find/aggregate operations.
package sqlmongo

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/xwb1989/sqlparser"
)

// Doc is an ordered-agnostic BSON-like document (extended JSON friendly).
type Doc = map[string]any

// Plan describes how to run the translated query.
type Plan struct {
	Collection string `json:"collection"`
	// Kind is "find" or "aggregate".
	Kind       string `json:"kind"`
	Filter     Doc    `json:"filter,omitempty"`
	Projection Doc    `json:"projection,omitempty"`
	Sort       []Doc  `json:"sort,omitempty"` // ordered: [{field: 1}, ...]
	Skip       int64  `json:"skip,omitempty"`
	Limit      int64  `json:"limit,omitempty"`
	Pipeline   []Doc  `json:"pipeline,omitempty"`
	// EmptyRow is the single row SQL returns for a global aggregate (no GROUP BY)
	// over zero documents: COUNT is 0, other aggregates are NULL.
	EmptyRow Doc `json:"emptyRow,omitempty"`
}

// Translate parses a SQL SELECT statement and returns a Mongo plan.
func Translate(sql string) (*Plan, error) {
	stmt, err := sqlparser.Parse(sql)
	if err != nil {
		return nil, fmt.Errorf("SQL parse error: %w", err)
	}
	sel, ok := stmt.(*sqlparser.Select)
	if !ok {
		return nil, fmt.Errorf("only SELECT is supported")
	}
	if len(sel.From) != 1 {
		return nil, fmt.Errorf("exactly one collection is required in FROM")
	}
	tbl, ok := sel.From[0].(*sqlparser.AliasedTableExpr)
	if !ok {
		return nil, fmt.Errorf("JOIN is not supported yet")
	}
	name, ok := tbl.Expr.(sqlparser.TableName)
	if !ok {
		return nil, fmt.Errorf("subqueries are not supported")
	}
	plan := &Plan{Collection: name.Name.String(), Kind: "find"}

	if sel.Where != nil {
		f, err := expr(sel.Where.Expr)
		if err != nil {
			return nil, err
		}
		plan.Filter = f
	}

	groupBy := len(sel.GroupBy) > 0
	projection, aggs, err := selectList(sel.SelectExprs)
	if err != nil {
		return nil, err
	}
	if len(aggs) > 0 || groupBy {
		return aggregatePlan(plan, sel, aggs)
	}
	if sel.Distinct != "" {
		return nil, fmt.Errorf("DISTINCT is not supported yet")
	}
	plan.Projection = projection
	for _, o := range sel.OrderBy {
		col, ok := o.Expr.(*sqlparser.ColName)
		if !ok {
			return nil, fmt.Errorf("ORDER BY supports columns only")
		}
		dir := 1
		if o.Direction == sqlparser.DescScr {
			dir = -1
		}
		plan.Sort = append(plan.Sort, Doc{colName(col): dir})
	}
	if err := limit(sel.Limit, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

type agg struct {
	alias string
	op    string
	field string // empty for COUNT(*)
}

func selectList(list sqlparser.SelectExprs) (Doc, []agg, error) {
	proj := Doc{}
	var aggs []agg
	star := false
	for _, e := range list {
		switch v := e.(type) {
		case *sqlparser.StarExpr:
			star = true
		case *sqlparser.AliasedExpr:
			switch x := v.Expr.(type) {
			case *sqlparser.ColName:
				proj[colName(x)] = 1
			case *sqlparser.FuncExpr:
				a, err := aggregate(x, v.As.String())
				if err != nil {
					return nil, nil, err
				}
				aggs = append(aggs, a)
			default:
				return nil, nil, fmt.Errorf("unsupported select expression %q", sqlparser.String(v.Expr))
			}
		}
	}
	if star {
		return nil, aggs, nil
	}
	return proj, aggs, nil
}

func aggregate(f *sqlparser.FuncExpr, alias string) (agg, error) {
	op := strings.ToLower(f.Name.String())
	switch op {
	case "count", "sum", "avg", "min", "max":
	default:
		return agg{}, fmt.Errorf("unsupported function %s", op)
	}
	a := agg{op: op, alias: alias}
	if len(f.Exprs) != 1 {
		return agg{}, fmt.Errorf("%s expects one argument", op)
	}
	switch x := f.Exprs[0].(type) {
	case *sqlparser.StarExpr:
		if op != "count" {
			return agg{}, fmt.Errorf("%s(*) is invalid", op)
		}
	case *sqlparser.AliasedExpr:
		c, ok := x.Expr.(*sqlparser.ColName)
		if !ok {
			return agg{}, fmt.Errorf("%s supports columns only", op)
		}
		a.field = colName(c)
	}
	if a.alias == "" {
		if a.field == "" {
			a.alias = op
		} else {
			a.alias = op + "_" + strings.ReplaceAll(a.field, ".", "_")
		}
	}
	return a, nil
}

func aggregatePlan(plan *Plan, sel *sqlparser.Select, aggs []agg) (*Plan, error) {
	plan.Kind = "aggregate"
	var pipe []Doc
	if len(plan.Filter) > 0 {
		pipe = append(pipe, Doc{"$match": plan.Filter})
		plan.Filter = nil
	}
	var id any
	groupFields := []string{}
	if len(sel.GroupBy) > 0 {
		m := Doc{}
		for _, g := range sel.GroupBy {
			c, ok := g.(*sqlparser.ColName)
			if !ok {
				return nil, fmt.Errorf("GROUP BY supports columns only")
			}
			n := colName(c)
			groupFields = append(groupFields, n)
			m[strings.ReplaceAll(n, ".", "_")] = "$" + n
		}
		id = m
	}
	group := Doc{"_id": id}
	for _, a := range aggs {
		switch {
		case a.op == "count" && a.field == "":
			group[a.alias] = Doc{"$sum": 1}
		case a.op == "count":
			group[a.alias] = Doc{"$sum": Doc{"$cond": []any{Doc{"$ne": []any{Doc{"$type": "$" + a.field}, "missing"}}, 1, 0}}}
		default:
			group[a.alias] = Doc{"$" + a.op: "$" + a.field}
		}
	}
	pipe = append(pipe, Doc{"$group": group})
	if len(sel.GroupBy) == 0 {
		plan.EmptyRow = Doc{}
		for _, a := range aggs {
			if a.op == "count" {
				plan.EmptyRow[a.alias] = 0
			} else {
				plan.EmptyRow[a.alias] = nil
			}
		}
	}
	project := Doc{"_id": 0}
	for _, g := range groupFields {
		k := strings.ReplaceAll(g, ".", "_")
		project[g] = "$_id." + k
	}
	for _, a := range aggs {
		project[a.alias] = 1
	}
	pipe = append(pipe, Doc{"$project": project})
	if len(sel.OrderBy) > 0 {
		sort := Doc{}
		for _, o := range sel.OrderBy {
			var key string
			switch x := o.Expr.(type) {
			case *sqlparser.ColName:
				key = colName(x)
			case *sqlparser.FuncExpr:
				a, err := aggregate(x, "")
				if err != nil {
					return nil, err
				}
				key = a.alias
			default:
				return nil, fmt.Errorf("unsupported ORDER BY")
			}
			dir := 1
			if o.Direction == sqlparser.DescScr {
				dir = -1
			}
			sort[key] = dir
		}
		pipe = append(pipe, Doc{"$sort": sort})
	}
	tmp := &Plan{}
	if err := limit(sel.Limit, tmp); err != nil {
		return nil, err
	}
	if tmp.Skip > 0 {
		pipe = append(pipe, Doc{"$skip": tmp.Skip})
	}
	if tmp.Limit > 0 {
		pipe = append(pipe, Doc{"$limit": tmp.Limit})
	}
	plan.Pipeline = pipe
	return plan, nil
}

func limit(l *sqlparser.Limit, p *Plan) error {
	if l == nil {
		return nil
	}
	if l.Offset != nil {
		n, err := intVal(l.Offset)
		if err != nil {
			return err
		}
		p.Skip = n
	}
	n, err := intVal(l.Rowcount)
	if err != nil {
		return err
	}
	p.Limit = n
	return nil
}

func intVal(e sqlparser.Expr) (int64, error) {
	v, ok := e.(*sqlparser.SQLVal)
	if !ok || v.Type != sqlparser.IntVal {
		return 0, fmt.Errorf("LIMIT/OFFSET must be integers")
	}
	return strconv.ParseInt(string(v.Val), 10, 64)
}

func colName(c *sqlparser.ColName) string {
	n := c.Name.String()
	if !c.Qualifier.Name.IsEmpty() {
		// a.b.c style: qualifier is treated as a nested path prefix.
		n = c.Qualifier.Name.String() + "." + n
	}
	return n
}

func literal(e sqlparser.Expr) (any, error) {
	switch v := e.(type) {
	case *sqlparser.SQLVal:
		switch v.Type {
		case sqlparser.StrVal:
			return string(v.Val), nil
		case sqlparser.IntVal:
			return strconv.ParseInt(string(v.Val), 10, 64)
		case sqlparser.FloatVal:
			return strconv.ParseFloat(string(v.Val), 64)
		}
	case *sqlparser.NullVal:
		return nil, nil
	case sqlparser.BoolVal:
		return bool(v), nil
	case *sqlparser.UnaryExpr:
		if v.Operator == sqlparser.UMinusStr {
			x, err := literal(v.Expr)
			if err != nil {
				return nil, err
			}
			switch n := x.(type) {
			case int64:
				return -n, nil
			case float64:
				return -n, nil
			}
		}
	}
	return nil, fmt.Errorf("unsupported value %q", sqlparser.String(e))
}

func expr(e sqlparser.Expr) (Doc, error) {
	switch v := e.(type) {
	case *sqlparser.ParenExpr:
		return expr(v.Expr)
	case *sqlparser.AndExpr:
		return logical("$and", v.Left, v.Right)
	case *sqlparser.OrExpr:
		return logical("$or", v.Left, v.Right)
	case *sqlparser.NotExpr:
		inner, err := expr(v.Expr)
		if err != nil {
			return nil, err
		}
		return Doc{"$nor": []any{inner}}, nil
	case *sqlparser.ComparisonExpr:
		return comparison(v)
	case *sqlparser.IsExpr:
		c, ok := v.Expr.(*sqlparser.ColName)
		if !ok {
			return nil, fmt.Errorf("IS expects a column")
		}
		switch v.Operator {
		case sqlparser.IsNullStr:
			return Doc{colName(c): nil}, nil
		case sqlparser.IsNotNullStr:
			return Doc{colName(c): Doc{"$ne": nil}}, nil
		case sqlparser.IsTrueStr:
			return Doc{colName(c): true}, nil
		case sqlparser.IsFalseStr:
			return Doc{colName(c): false}, nil
		}
	case *sqlparser.RangeCond:
		c, ok := v.Left.(*sqlparser.ColName)
		if !ok {
			return nil, fmt.Errorf("BETWEEN expects a column")
		}
		from, err := literal(v.From)
		if err != nil {
			return nil, err
		}
		to, err := literal(v.To)
		if err != nil {
			return nil, err
		}
		if v.Operator == sqlparser.NotBetweenStr {
			return Doc{"$or": []any{Doc{colName(c): Doc{"$lt": from}}, Doc{colName(c): Doc{"$gt": to}}}}, nil
		}
		return Doc{colName(c): Doc{"$gte": from, "$lte": to}}, nil
	}
	return nil, fmt.Errorf("unsupported WHERE expression %q", sqlparser.String(e))
}

func logical(op string, l, r sqlparser.Expr) (Doc, error) {
	a, err := expr(l)
	if err != nil {
		return nil, err
	}
	b, err := expr(r)
	if err != nil {
		return nil, err
	}
	return Doc{op: []any{a, b}}, nil
}

func comparison(v *sqlparser.ComparisonExpr) (Doc, error) {
	c, ok := v.Left.(*sqlparser.ColName)
	if !ok {
		return nil, fmt.Errorf("left side of a comparison must be a column")
	}
	field := colName(c)
	switch v.Operator {
	case sqlparser.InStr, sqlparser.NotInStr:
		tuple, ok := v.Right.(sqlparser.ValTuple)
		if !ok {
			return nil, fmt.Errorf("IN expects a list of values")
		}
		vals := make([]any, 0, len(tuple))
		for _, t := range tuple {
			x, err := literal(t)
			if err != nil {
				return nil, err
			}
			vals = append(vals, x)
		}
		op := "$in"
		if v.Operator == sqlparser.NotInStr {
			op = "$nin"
		}
		return Doc{field: Doc{op: vals}}, nil
	case sqlparser.LikeStr, sqlparser.NotLikeStr:
		x, err := literal(v.Right)
		if err != nil {
			return nil, err
		}
		s, ok := x.(string)
		if !ok {
			return nil, fmt.Errorf("LIKE expects a string pattern")
		}
		re := Doc{"$regex": likeToRegex(s)}
		if v.Operator == sqlparser.NotLikeStr {
			return Doc{field: Doc{"$not": re}}, nil
		}
		return Doc{field: re}, nil
	}
	x, err := literal(v.Right)
	if err != nil {
		return nil, err
	}
	switch v.Operator {
	case sqlparser.EqualStr:
		return Doc{field: x}, nil
	case sqlparser.NotEqualStr:
		return Doc{field: Doc{"$ne": x}}, nil
	case sqlparser.LessThanStr:
		return Doc{field: Doc{"$lt": x}}, nil
	case sqlparser.LessEqualStr:
		return Doc{field: Doc{"$lte": x}}, nil
	case sqlparser.GreaterThanStr:
		return Doc{field: Doc{"$gt": x}}, nil
	case sqlparser.GreaterEqualStr:
		return Doc{field: Doc{"$gte": x}}, nil
	}
	return nil, fmt.Errorf("unsupported operator %s", v.Operator)
}

// likeToRegex converts a SQL LIKE pattern into an anchored regular expression.
func likeToRegex(p string) string {
	var b strings.Builder
	b.WriteByte('^')
	for _, r := range p {
		switch r {
		case '%':
			b.WriteString(".*")
		case '_':
			b.WriteByte('.')
		case '.', '+', '*', '?', '(', ')', '[', ']', '{', '}', '^', '$', '|', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('$')
	return b.String()
}
