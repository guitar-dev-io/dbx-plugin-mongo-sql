package sqlmongo

import (
	"fmt"
	"strconv"

	"github.com/xwb1989/sqlparser"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// SubRef stands for the result of uncorrelated subquery Index (Plan.Subqueries):
// Mode "list" is its column's values, "scalar" the first value, "exists" whether it has rows.
// The executor runs the subqueries first and replaces each SubRef (Plan.Bind).
type SubRef struct {
	Index int
	Mode  string
}

type subInfo struct {
	plan   *Plan
	t      *tr
	index  int    // position in Plan.Subqueries, -1 until used uncorrelated
	lookup string // field of the $lookup when correlated
}

func (s *subInfo) correlated() bool { return len(s.t.lets) > 0 }

// sub translates a subquery once per statement; it is correlated when it reads
// columns of an enclosing query.
func (t *tr) sub(sq *sqlparser.Subquery) (*subInfo, error) {
	r := t.root()
	if r.subCache == nil {
		r.subCache = map[*sqlparser.Subquery]*subInfo{}
	}
	if s, ok := r.subCache[sq]; ok {
		return s, nil
	}
	sel, ok := sq.Select.(*sqlparser.Select)
	if !ok {
		return nil, fmt.Errorf("UNION inside a subquery is not supported")
	}
	t2 := newTr(t)
	p, err := t2.selectPlan(sel)
	if err != nil {
		return nil, fmt.Errorf("subquery: %w", err)
	}
	if p.Database != "" && p.Database != t.root().db {
		return nil, fmt.Errorf("subqueries across databases are not supported")
	}
	if len(t2.outCols) > 0 {
		p.Column = t2.outCols[0]
	}
	s := &subInfo{plan: p, t: t2, index: -1}
	r.subCache[sq] = s
	return s, nil
}

func limitOne(p *Plan) {
	if p.Kind == "find" {
		if p.Limit == 0 || p.Limit > 1 {
			p.Limit = 1
		}
		return
	}
	p.Pipeline = append(p.Pipeline, Doc{"$limit": int64(1)})
}

// ref registers an uncorrelated subquery to run before the statement.
func (t *tr) subRef(s *subInfo, mode string) (SubRef, error) {
	if mode != "exists" && s.plan.Column == "" {
		return SubRef{}, fmt.Errorf("a subquery used as a value must select one column, not *")
	}
	if s.index < 0 {
		if mode == "exists" {
			limitOne(s.plan)
		}
		r := t.root()
		r.subs = append(r.subs, s.plan)
		s.index = len(r.subs) - 1
	}
	return SubRef{Index: s.index, Mode: mode}, nil
}

// lookupField adds a $lookup for a correlated subquery and returns the field holding its rows.
func (t *tr) lookupField(s *subInfo, one bool) (string, error) {
	if s.lookup != "" {
		return s.lookup, nil
	}
	if one {
		limitOne(s.plan)
	}
	s.lookup = t.tmp("sq")
	t.pre = append(t.pre, Doc{"$lookup": Doc{"from": s.plan.Collection, "let": s.t.lets, "pipeline": planStages(s.plan), "as": s.lookup}})
	t.temps = append(t.temps, s.lookup)
	return s.lookup, nil
}

// planStages turns a plan into aggregation stages, for a $lookup pipeline.
func planStages(p *Plan) []any {
	var out []any
	if p.Kind == "aggregate" {
		for _, st := range p.Pipeline {
			out = append(out, st)
		}
		return out
	}
	if len(p.Filter) > 0 {
		out = append(out, Doc{"$match": p.Filter})
	}
	if len(p.Sort) > 0 {
		out = append(out, Doc{"$sort": p.Sort})
	}
	if p.Skip > 0 {
		out = append(out, Doc{"$skip": p.Skip})
	}
	if p.Limit > 0 {
		out = append(out, Doc{"$limit": p.Limit})
	}
	if len(p.Projection) > 0 {
		out = append(out, Doc{"$project": p.Projection})
	}
	return out
}

// valueRef is a subquery used as a value: uncorrelated → constant, correlated → first row.
func (t *tr) scalarSub(sq *sqlparser.Subquery) (any, error) {
	s, err := t.sub(sq)
	if err != nil {
		return nil, err
	}
	if !s.correlated() {
		ref, err := t.subRef(s, "scalar")
		return Doc{"$literal": ref}, err
	}
	if s.plan.Column == "" {
		return nil, fmt.Errorf("a subquery used as a value must select one column, not *")
	}
	f, err := t.lookupField(s, true)
	v := any(Doc{"$arrayElemAt": []any{"$" + f + "." + s.plan.Column, 0}})
	if d := s.plan.EmptyRow[s.plan.Column]; d != nil {
		v = Doc{"$ifNull": []any{v, d}} // COUNT over no rows is 0
	}
	return v, err
}

func (t *tr) existsSub(sq *sqlparser.Subquery) (any, error) {
	s, err := t.sub(sq)
	if err != nil {
		return nil, err
	}
	if !s.correlated() {
		ref, err := t.subRef(s, "exists")
		return Doc{"$literal": ref}, err
	}
	f, err := t.lookupField(s, true)
	return Doc{"$gt": []any{Doc{"$size": "$" + f}, 0}}, err
}

// inSub is `x IN (SELECT …)` as an aggregation expression.
func (t *tr) inSub(x any, sq *sqlparser.Subquery) (any, error) {
	s, err := t.sub(sq)
	if err != nil {
		return nil, err
	}
	if !s.correlated() {
		ref, err := t.subRef(s, "list")
		return Doc{"$in": []any{x, Doc{"$literal": ref}}}, err
	}
	if s.plan.Column == "" {
		return nil, fmt.Errorf("IN (SELECT …) must select one column")
	}
	f, err := t.lookupField(s, false)
	return Doc{"$in": []any{x, "$" + f + "." + s.plan.Column}}, err
}

// outerVar resolves a column of an enclosing query inside a correlated subquery to a
// $lookup let variable. With register=false it only reports whether c is such a column.
func (t *tr) outerVar(c *sqlparser.ColName, register bool) (string, bool, error) {
	if t.outer == nil {
		return "", false, nil
	}
	q := firstQualifier(c)
	if q == "" || t.quals[q] || t.joins[q] != "" {
		return "", false, nil
	}
	found := false
	for o := t.outer; o != nil && !found; o = o.outer {
		found = o.quals[q] || o.joins[q] != ""
	}
	if !found {
		return "", false, nil
	}
	if !register {
		return "", true, nil
	}
	key := sqlparser.String(c)
	if name, ok := t.letNames[key]; ok {
		return "$$" + name, true, nil
	}
	v, err := t.outer.agg(c)
	if err != nil {
		return "", false, err
	}
	name := "o" + strconv.Itoa(len(t.lets))
	t.lets[name], t.letNames[key] = v, name
	return "$$" + name, true, nil
}

// isOuter reports whether a column belongs to an enclosing query.
func (t *tr) isOuter(c *sqlparser.ColName) bool {
	_, ok, _ := t.outerVar(c, false)
	return ok
}

// ExpandValues widens subquery results with the other forms each value may be stored
// as elsewhere: ObjectId ↔ hex string, number ↔ numeric string.
func ExpandValues(vals []any) []any {
	out := make([]any, 0, len(vals))
	for _, v := range vals {
		switch x := v.(type) {
		case nil:
			continue
		case bson.ObjectID:
			out = append(out, x, x.Hex())
		case int32:
			out = append(out, x, strconv.Itoa(int(x)))
		case int64:
			out = append(out, x, strconv.FormatInt(x, 10))
		case float64:
			out = append(out, x, strconv.FormatFloat(x, 'f', -1, 64))
		case string:
			out = append(out, candidates(x, false, true)...)
		default:
			out = append(out, v)
		}
	}
	return out
}

// Bind returns a copy of the plan with each SubRef replaced by its subquery's values.
func (p *Plan) Bind(vals [][]any) *Plan {
	cp := *p
	b := func(v any) any { return bind(v, vals) }
	if p.Filter != nil {
		cp.Filter = b(p.Filter).(Doc)
	}
	if p.Projection != nil {
		cp.Projection = b(p.Projection).(Doc)
	}
	if p.Pipeline != nil {
		cp.Pipeline = b(p.Pipeline).([]Doc)
	}
	if p.Documents != nil {
		cp.Documents = make([]bson.D, len(p.Documents))
		for i, d := range p.Documents {
			cp.Documents[i] = b(d).(bson.D)
		}
	}
	if p.Update != nil {
		cp.Update = b(p.Update)
	}
	return &cp
}

func bind(v any, vals [][]any) any {
	switch x := v.(type) {
	case SubRef:
		if x.Index >= len(vals) {
			return x
		}
		rows := vals[x.Index]
		switch x.Mode {
		case "exists":
			return len(rows) > 0
		case "scalar":
			if len(rows) == 0 {
				return nil
			}
			return rows[0]
		}
		return ExpandValues(rows)
	case map[string]any:
		m := make(Doc, len(x))
		for k, y := range x {
			m[k] = bind(y, vals)
		}
		return m
	case bson.D:
		d := make(bson.D, len(x))
		for i, e := range x {
			d[i] = bson.E{Key: e.Key, Value: bind(e.Value, vals)}
		}
		return d
	case []any:
		out := make([]any, len(x))
		for i, y := range x {
			out[i] = bind(y, vals)
		}
		return out
	case []Doc:
		out := make([]Doc, len(x))
		for i, y := range x {
			out[i] = bind(y, vals).(Doc)
		}
		return out
	}
	return v
}
