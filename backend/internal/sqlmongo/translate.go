// Package sqlmongo translates SQL (SELECT, INSERT, UPDATE, DELETE) into MongoDB operations.
package sqlmongo

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/xwb1989/sqlparser"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Doc is an unordered BSON document. Where order matters ($sort, inserted documents) bson.D is used.
type Doc = map[string]any

// Plan describes how to run the translated statement.
type Plan struct {
	Collection string
	// Database overrides the connection's database (FROM otherdb.coll).
	Database string
	// Kind is "find", "aggregate", "insert", "update" or "delete".
	Kind       string
	Filter     Doc
	Projection Doc
	Sort       bson.D
	Skip       int64
	Limit      int64
	Pipeline   []Doc
	// EmptyRow is the single row SQL returns for a global aggregate (no GROUP BY)
	// over zero documents: COUNT is 0, other aggregates are NULL.
	EmptyRow Doc
	// Documents are the rows of an INSERT.
	Documents []bson.D
	// Update is an update document ({$set: …}) or an update pipeline ([{$set: …}]).
	Update any
	// Multi is false for UPDATE/DELETE … LIMIT 1.
	Multi bool
	// Subqueries are uncorrelated subqueries, run first; SubRef values in this plan
	// stand for their results (see Bind).
	Subqueries []*Plan
	// Column is the output column a subquery's values are read from.
	Column string
}

// IsWrite reports whether the plan modifies data.
func (p *Plan) IsWrite() bool {
	return p.Kind == "insert" || p.Kind == "update" || p.Kind == "delete"
}

type tr struct {
	// quals are the base collection's name and alias: `u.name` in `FROM users u` is field name.
	quals map[string]bool
	// joins maps a JOINed table's alias to its collection; its fields live under the alias
	// (o.total is field o.total of the joined row).
	joins map[string]string
	// db is the database qualifier of the base collection, "" for the connection default.
	db string
	// ref, when set, resolves expressions that mean something else in the current
	// stage (aggregate calls and group keys after $group, joined fields in ON).
	ref func(sqlparser.Expr) (any, bool, error)
	// mid holds the stages between the early $match and the select list: joins,
	// subquery lookups and the rest of WHERE.
	mid []Doc
	// pre collects $lookup stages for correlated subqueries as they are translated.
	pre []Doc
	// temps are temporary fields that SELECT * output must drop.
	temps []string

	// Subquery state. outer is the enclosing query; lets are a correlated subquery's
	// references to it ($lookup let variables).
	outer    *tr
	lets     Doc
	letNames map[string]string
	subs     []*Plan
	subCache map[*sqlparser.Subquery]*subInfo
	seq      int
	outCols  []string
}

func newTr(outer *tr) *tr {
	return &tr{quals: map[string]bool{}, joins: map[string]string{}, outer: outer, lets: Doc{}, letNames: map[string]string{}}
}

func (t *tr) root() *tr {
	for t.outer != nil {
		t = t.outer
	}
	return t
}

// tmp returns a statement-wide unique temporary field name.
func (t *tr) tmp(prefix string) string {
	r := t.root()
	r.seq++
	return fmt.Sprintf("__%s%d", prefix, r.seq-1)
}

// Translate parses one SQL statement and returns a Mongo plan.
func Translate(sql string) (*Plan, error) {
	stmt, err := sqlparser.Parse(preprocess(sql))
	if err != nil {
		return nil, fmt.Errorf("SQL parse error: %w", err)
	}
	t := newTr(nil)
	var plan *Plan
	switch s := stmt.(type) {
	case *sqlparser.Select:
		plan, err = t.selectPlan(s)
	case *sqlparser.Insert:
		plan, err = t.insertPlan(s)
	case *sqlparser.Update:
		plan, err = t.updatePlan(s)
	case *sqlparser.Delete:
		plan, err = t.deletePlan(s)
	case *sqlparser.Union:
		return nil, fmt.Errorf("UNION is not supported")
	default:
		return nil, fmt.Errorf("only SELECT, INSERT, UPDATE and DELETE are supported")
	}
	if err != nil {
		return nil, err
	}
	plan.Subqueries = t.subs
	return plan, nil
}

// table reads the single collection of UPDATE and DELETE.
func (t *tr) table(exprs sqlparser.TableExprs) (string, error) {
	if len(exprs) != 1 {
		return "", fmt.Errorf("exactly one collection is required")
	}
	tbl, ok := exprs[0].(*sqlparser.AliasedTableExpr)
	if !ok {
		return "", fmt.Errorf("JOIN is not supported in UPDATE/DELETE; use WHERE … IN (SELECT …)")
	}
	return t.base(tbl)
}

func (t *tr) base(tbl *sqlparser.AliasedTableExpr) (string, error) {
	name, ok := tbl.Expr.(sqlparser.TableName)
	if !ok {
		return "", fmt.Errorf("subqueries in FROM are not supported")
	}
	if q := name.Qualifier.String(); q != "" && !strings.EqualFold(q, "dbo") {
		t.db = q
	}
	n := name.Name.String()
	t.quals[n] = true
	if !tbl.As.IsEmpty() {
		t.quals[tbl.As.String()] = true
	}
	return n, nil
}

// path turns a column reference into a dotted field path, dropping a leading
// collection name or alias (u.address.city → address.city).
func (t *tr) path(c *sqlparser.ColName) string {
	var parts []string
	if q := c.Qualifier.Qualifier.String(); q != "" {
		parts = append(parts, q)
	}
	if q := c.Qualifier.Name.String(); q != "" {
		parts = append(parts, q)
	}
	parts = append(parts, c.Name.String())
	if len(parts) > 1 && t.quals[parts[0]] && t.joins[parts[0]] == "" {
		parts = parts[1:]
	}
	return strings.Join(parts, ".")
}

func firstQualifier(c *sqlparser.ColName) string {
	if q := c.Qualifier.Qualifier.String(); q != "" {
		return q
	}
	return c.Qualifier.Name.String()
}

// joinAlias returns the JOIN alias a field path starts with, or "".
func (t *tr) joinAlias(path string) string {
	if i := strings.IndexByte(path, '.'); i > 0 && t.joins[path[:i]] != "" {
		return path[:i]
	}
	return ""
}

// fieldName makes a safe output field name: no dots, no leading $.
func fieldName(s string) string {
	s = strings.ReplaceAll(s, ".", "_")
	return strings.TrimLeft(s, "$")
}

type item struct {
	name    string // output column
	expr    sqlparser.Expr
	path    string // set when expr is a plain column
	aliased bool
}

func (t *tr) defaultName(e sqlparser.Expr) string {
	if f, ok := e.(*sqlparser.FuncExpr); ok && isAggCall(f) && len(f.Exprs) == 1 {
		op := strings.ToLower(f.Name.String())
		switch a := f.Exprs[0].(type) {
		case *sqlparser.StarExpr:
			return op
		case *sqlparser.AliasedExpr:
			if c, ok := a.Expr.(*sqlparser.ColName); ok {
				if f.Distinct {
					op += "_distinct"
				}
				return op + "_" + fieldName(t.path(c))
			}
		}
	}
	return fieldName(sqlparser.String(e))
}

// entry is one select-list element in order: an item, or a star (qual "" for *, or o.*).
type entry struct {
	star bool
	qual string
	idx  int
}

func (t *tr) selectPlan(sel *sqlparser.Select) (*Plan, error) {
	coll, joins, err := t.from(sel.From)
	if err != nil {
		return nil, err
	}
	plan := &Plan{Collection: coll, Database: t.db, Kind: "find"}
	for _, j := range joins {
		st, err := t.joinStages(j)
		if err != nil {
			return nil, err
		}
		t.mid = append(t.mid, st...)
	}
	// WHERE: terms on the base collection alone run first, before joins and lookups,
	// so they can use its indexes; the rest runs on the joined rows.
	if sel.Where != nil {
		var early, late []any
		for _, term := range splitAnd(sel.Where.Expr) {
			n := len(t.pre)
			f, err := t.filter(term)
			if err != nil {
				return nil, err
			}
			if len(t.pre) == n && !t.refsJoin(term) {
				early = append(early, f)
			} else {
				late = append(late, f)
			}
		}
		if len(early) > 0 {
			plan.Filter = andDocs(early)
		}
		t.mid = append(t.mid, t.pre...)
		t.pre = nil
		if len(late) > 0 {
			t.mid = append(t.mid, Doc{"$match": andDocs(late)})
		}
	}
	star := false
	var items []item
	var entries []entry
	used := map[string]bool{}
	for _, se := range sel.SelectExprs {
		switch v := se.(type) {
		case *sqlparser.StarExpr:
			star = true
			q := v.TableName.Name.String()
			if q != "" && !t.quals[q] && t.joins[q] == "" {
				return nil, fmt.Errorf("%s.*: unknown table alias %s", q, q)
			}
			entries = append(entries, entry{star: true, qual: q})
			t.outCols = append(t.outCols, "")
		case *sqlparser.AliasedExpr:
			it := item{expr: v.Expr, aliased: !v.As.IsEmpty()}
			if c, ok := v.Expr.(*sqlparser.ColName); ok {
				if _, outer, _ := t.outerVar(c, false); !outer {
					it.path = t.path(c)
				}
			}
			switch {
			case it.aliased:
				it.name = v.As.String()
			case it.path != "":
				// A joined column is named like SQL names it: o.total → total.
				it.name = it.path
				if a := t.joinAlias(it.path); a != "" {
					it.name = it.path[len(a)+1:]
				}
			default:
				it.name = t.defaultName(v.Expr)
			}
			if used[it.name] && !it.aliased {
				it.name = fieldName(sqlparser.String(v.Expr))
			}
			for base, n := it.name, 2; used[it.name]; n++ {
				it.name = fmt.Sprintf("%s_%d", base, n)
			}
			used[it.name] = true
			entries = append(entries, entry{idx: len(items)})
			items = append(items, it)
			t.outCols = append(t.outCols, it.name)
		default:
			return nil, fmt.Errorf("unsupported select expression %q", sqlparser.String(se))
		}
	}
	grouped := len(sel.GroupBy) > 0 || sel.Having != nil
	for _, it := range items {
		if hasAgg(it.expr) {
			grouped = true
		}
	}
	if grouped || sel.Distinct != "" {
		if star {
			return nil, fmt.Errorf("SELECT * cannot be combined with GROUP BY, DISTINCT or aggregates")
		}
		return t.groupPlan(plan, sel, items)
	}
	return t.rowPlan(plan, sel, items, entries, star)
}

// head starts a pipeline: the early $match, then joins, lookups and the late $match.
func (t *tr) head(plan *Plan) []Doc {
	var pipe []Doc
	if len(plan.Filter) > 0 {
		pipe = append(pipe, Doc{"$match": plan.Filter})
		plan.Filter = nil
	}
	return append(pipe, t.mid...)
}

func splitAnd(e sqlparser.Expr) []sqlparser.Expr {
	switch v := e.(type) {
	case *sqlparser.AndExpr:
		return append(splitAnd(v.Left), splitAnd(v.Right)...)
	case *sqlparser.ParenExpr:
		if _, ok := v.Expr.(*sqlparser.AndExpr); ok {
			return splitAnd(v.Expr)
		}
	}
	return []sqlparser.Expr{e}
}

func andOf(list []sqlparser.Expr) sqlparser.Expr {
	e := list[0]
	for _, x := range list[1:] {
		e = &sqlparser.AndExpr{Left: e, Right: x}
	}
	return e
}

// andDocs combines filters, flattening nested $and lists.
func andDocs(list []any) Doc {
	if len(list) == 1 {
		return list[0].(Doc)
	}
	var out []any
	for _, x := range list {
		if d := x.(Doc); len(d) == 1 {
			if inner, ok := d["$and"].([]any); ok {
				out = append(out, inner...)
				continue
			}
		}
		out = append(out, x)
	}
	return Doc{"$and": out}
}

// refsJoin reports whether e uses a column of a JOINed table.
func (t *tr) refsJoin(e sqlparser.Expr) bool {
	found := false
	_ = sqlparser.Walk(func(n sqlparser.SQLNode) (bool, error) {
		if c, ok := n.(*sqlparser.ColName); ok && t.joins[firstQualifier(c)] != "" {
			found = true
		}
		return !found, nil
	}, e)
	return found
}

func direction(o *sqlparser.Order) int {
	if o.Direction == sqlparser.DescScr {
		return -1
	}
	return 1
}

// orderSource resolves an ORDER BY term to a field: a position (ORDER BY 2), a select
// alias, or a column. It returns "" when the term is an expression.
func (t *tr) orderSource(e sqlparser.Expr, items []item, src []string) (string, error) {
	switch v := e.(type) {
	case *sqlparser.SQLVal:
		n, err := strconv.Atoi(string(v.Val))
		if v.Type != sqlparser.IntVal || err != nil || n < 1 || n > len(items) {
			return "", fmt.Errorf("ORDER BY %s: expected a column or a select-list position", sqlparser.String(e))
		}
		return src[n-1], nil
	case *sqlparser.ColName:
		p := t.path(v)
		for i, it := range items {
			if it.aliased && it.name == p {
				return src[i], nil
			}
		}
		return p, nil
	}
	return "", nil
}

// rowPlan plans a non-aggregate SELECT: a plain find, or a pipeline when the
// select list or ORDER BY has expressions.
func (t *tr) rowPlan(plan *Plan, sel *sqlparser.Select, items []item, entries []entry, star bool) (*Plan, error) {
	pipeline := len(t.mid) > 0
	for _, it := range items {
		if it.path == "" {
			pipeline = true
		}
	}
	for _, o := range sel.OrderBy {
		switch o.Expr.(type) {
		case *sqlparser.ColName, *sqlparser.SQLVal:
		default:
			pipeline = true
		}
	}
	skip, lim, err := limits(sel.Limit)
	if err != nil {
		return nil, err
	}
	// src[i] is the field holding item i: its path, or a temporary for a computed value.
	src := make([]string, len(items))
	set := Doc{}
	for i, it := range items {
		if it.path != "" {
			src[i] = it.path
			continue
		}
		x, err := t.agg(it.expr)
		if err != nil {
			return nil, err
		}
		src[i] = fmt.Sprintf("__c%d", i)
		set[src[i]] = x
	}
	var sorts bson.D
	for i, o := range sel.OrderBy {
		key, err := t.orderSource(o.Expr, items, src)
		if err != nil {
			return nil, err
		}
		if key == "" {
			x, err := t.agg(o.Expr)
			if err != nil {
				return nil, err
			}
			key = fmt.Sprintf("__o%d", i)
			set[key] = x
		}
		sorts = append(sorts, bson.E{Key: key, Value: direction(o)})
	}
	if len(t.pre) > 0 {
		pipeline = true
	}
	if !pipeline {
		plan.Sort, plan.Skip, plan.Limit = sorts, skip, lim
		if !star {
			proj := Doc{"_id": 0}
			for _, it := range items {
				if it.name == it.path {
					proj[it.path] = 1
				} else {
					proj[it.name] = "$" + it.path
				}
			}
			plan.Projection = proj
		}
		return plan, nil
	}
	plan.Kind = "aggregate"
	pipe := append(t.head(plan), t.pre...)
	if len(set) > 0 {
		pipe = append(pipe, Doc{"$set": set})
	}
	if len(sorts) > 0 {
		pipe = append(pipe, Doc{"$sort": sorts})
	}
	pipe = appendPage(pipe, skip, lim)
	qualified := false
	for _, en := range entries {
		qualified = qualified || en.star && en.qual != "" && !t.quals[en.qual]
	}
	if star && (len(t.joins) > 0 || qualified || len(t.temps) > 0) {
		pipe = append(pipe, t.mergeStars(items, entries, src, set)...)
	} else if star {
		named := Doc{}
		for i, it := range items {
			if src[i] != it.name {
				named[it.name] = "$" + src[i]
			}
		}
		if len(named) > 0 {
			pipe = append(pipe, Doc{"$set": named})
		}
		if len(set) > 0 {
			pipe = append(pipe, Doc{"$unset": sortedKeys(set)})
		}
	} else {
		proj := Doc{"_id": 0}
		for i, it := range items {
			if src[i] == it.name {
				proj[it.name] = 1
			} else {
				proj[it.name] = "$" + src[i]
			}
		}
		pipe = append(pipe, Doc{"$project": proj})
	}
	plan.Pipeline = pipe
	return plan, nil
}

// mergeStars builds the output of a select list with stars over joined rows:
// * keeps the row (joined tables stay nested under their alias), o.* spreads the
// joined document's fields, and items are added by name, all in select order.
func (t *tr) mergeStars(items []item, entries []entry, src []string, set Doc) []Doc {
	var parts []any
	cur := Doc{}
	all := false
	for _, en := range entries {
		if !en.star {
			it := items[en.idx]
			cur[it.name] = "$" + src[en.idx]
			continue
		}
		if len(cur) > 0 {
			parts, cur = append(parts, cur), Doc{}
		}
		if en.qual == "" || t.quals[en.qual] && t.joins[en.qual] == "" {
			all = all || en.qual == ""
			parts = append(parts, "$$ROOT")
		} else {
			parts = append(parts, "$"+en.qual)
		}
	}
	if len(cur) > 0 {
		parts = append(parts, cur)
	}
	var out []Doc
	if !(len(parts) == 1 && parts[0] == "$$ROOT") {
		out = append(out, Doc{"$replaceWith": Doc{"$mergeObjects": parts}})
	}
	drop := sortedKeys(set)
	for _, x := range t.temps {
		drop = append(drop, x)
	}
	if !all {
		// base.* alone: the joined documents are not part of the output.
		for a := range t.joins {
			drop = append(drop, a)
		}
	}
	if len(drop) > 0 {
		sort.Slice(drop, func(i, j int) bool { return drop[i].(string) < drop[j].(string) })
		out = append(out, Doc{"$unset": drop})
	}
	return out
}

func sortedKeys(d Doc) []any {
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]any, len(keys))
	for i, k := range keys {
		out[i] = k
	}
	return out
}

func appendPage(pipe []Doc, skip, lim int64) []Doc {
	if skip > 0 {
		pipe = append(pipe, Doc{"$skip": skip})
	}
	if lim > 0 {
		pipe = append(pipe, Doc{"$limit": lim})
	}
	return pipe
}

type groupKey struct {
	str   string // SQL text of the key expression
	path  string // set when the key is a plain column
	field string // field inside _id
}

// groupPlan plans GROUP BY / aggregates / DISTINCT / HAVING:
// $match → $group → $match(HAVING) → $sort → $skip/$limit → $project.
func (t *tr) groupPlan(plan *Plan, sel *sqlparser.Select, items []item) (*Plan, error) {
	plan.Kind = "aggregate"
	pipe := t.head(plan)
	exprs := []sqlparser.Expr(sel.GroupBy)
	if len(exprs) == 0 && sel.Distinct != "" {
		for _, it := range items {
			if hasAgg(it.expr) {
				return nil, fmt.Errorf("DISTINCT cannot be combined with aggregates; use GROUP BY")
			}
			exprs = append(exprs, it.expr)
		}
	}
	// GROUP BY may name a select alias or a position.
	aliasExpr := func(e sqlparser.Expr) sqlparser.Expr {
		switch v := e.(type) {
		case *sqlparser.SQLVal:
			if n, err := strconv.Atoi(string(v.Val)); v.Type == sqlparser.IntVal && err == nil && n >= 1 && n <= len(items) {
				return items[n-1].expr
			}
		case *sqlparser.ColName:
			p := t.path(v)
			for _, it := range items {
				if it.aliased && it.name == p && it.path != p {
					return it.expr
				}
			}
		}
		return e
	}
	var keys []groupKey
	id := Doc{}
	for i, g := range exprs {
		g = aliasExpr(g)
		if hasAgg(g) {
			return nil, fmt.Errorf("GROUP BY cannot contain aggregates")
		}
		k := groupKey{str: sqlparser.String(g), field: fmt.Sprintf("k%d", i)}
		if c, ok := g.(*sqlparser.ColName); ok {
			k.path = t.path(c)
			k.field = fieldName(k.path)
		}
		x, err := t.agg(g)
		if err != nil {
			return nil, err
		}
		id[k.field] = x
		keys = append(keys, k)
	}
	group := Doc{"_id": nil}
	if len(keys) > 0 {
		group["_id"] = id
	}

	// Accumulators: one per distinct aggregate call in SELECT, HAVING and ORDER BY,
	// named after the select alias when the item is exactly that call.
	accs := map[string]string{}
	distinct := map[string]bool{}
	addAcc := func(f *sqlparser.FuncExpr, name string) error {
		s := sqlparser.String(f)
		if _, ok := accs[s]; ok {
			return nil
		}
		if name == "" || name == "_id" || group[name] != nil {
			name = fmt.Sprintf("__a%d", len(accs))
		}
		acc, err := t.accumulator(f)
		if err != nil {
			return err
		}
		group[name], accs[s], distinct[s] = acc, name, f.Distinct
		return nil
	}
	collect := func(e sqlparser.Expr) error {
		var err error
		_ = sqlparser.Walk(func(n sqlparser.SQLNode) (bool, error) {
			if _, ok := n.(*sqlparser.Subquery); ok {
				return false, nil
			}
			if f, ok := n.(*sqlparser.FuncExpr); ok && isAggCall(f) {
				if err == nil {
					err = addAcc(f, "")
				}
				return false, nil
			}
			return true, nil
		}, e)
		return err
	}
	for _, it := range items {
		if f, ok := it.expr.(*sqlparser.FuncExpr); ok && isAggCall(f) {
			if err := addAcc(f, it.name); err != nil {
				return nil, err
			}
		}
	}
	var post []sqlparser.Expr
	for _, it := range items {
		post = append(post, it.expr)
	}
	if sel.Having != nil {
		post = append(post, sel.Having.Expr)
	}
	for _, o := range sel.OrderBy {
		post = append(post, o.Expr)
	}
	for _, e := range post {
		if err := collect(e); err != nil {
			return nil, err
		}
	}
	if len(t.pre) > 0 {
		return nil, fmt.Errorf("correlated subqueries are not supported in an aggregate query")
	}
	pipe = append(pipe, Doc{"$group": group})

	// After $group: aggregate calls read their accumulator, group keys read _id.
	afterGroup := func(e sqlparser.Expr) (any, bool, error) {
		if f, ok := e.(*sqlparser.FuncExpr); ok && isAggCall(f) {
			s := sqlparser.String(f)
			ref := "$" + accs[s]
			if distinct[s] {
				return Doc{"$size": Doc{"$filter": Doc{"input": ref, "cond": Doc{"$ne": []any{"$$this", nil}}}}}, true, nil
			}
			return ref, true, nil
		}
		s := sqlparser.String(e)
		for _, k := range keys {
			if k.str == s {
				return "$_id." + k.field, true, nil
			}
		}
		if c, ok := e.(*sqlparser.ColName); ok {
			p := t.path(c)
			for _, k := range keys {
				if k.path == p {
					return "$_id." + k.field, true, nil
				}
			}
			return nil, false, fmt.Errorf("column %s must appear in GROUP BY or inside an aggregate function", p)
		}
		return nil, false, nil
	}
	// HAVING and ORDER BY may also use select aliases (HAVING n > 1). An alias expands
	// to its select expression, resolved without aliases so `a + 1 AS a` cannot loop.
	withAliases := func(e sqlparser.Expr) (any, bool, error) {
		if c, ok := e.(*sqlparser.ColName); ok {
			p := t.path(c)
			isKey := false
			for _, k := range keys {
				isKey = isKey || k.path == p
			}
			for _, it := range items {
				if !isKey && it.aliased && it.name == p {
					saved := t.ref
					t.ref = afterGroup
					v, err := t.agg(it.expr)
					t.ref = saved
					return v, err == nil, err
				}
			}
		}
		return afterGroup(e)
	}
	defer func() { t.ref = nil }()

	t.ref = withAliases
	if sel.Having != nil {
		x, err := t.agg(sel.Having.Expr)
		if err != nil {
			return nil, err
		}
		pipe = append(pipe, Doc{"$match": Doc{"$expr": x}})
	}
	var sorts bson.D
	hidden := Doc{}
	for i, o := range sel.OrderBy {
		e := o.Expr
		if v, ok := e.(*sqlparser.SQLVal); ok {
			n, err := strconv.Atoi(string(v.Val))
			if v.Type != sqlparser.IntVal || err != nil || n < 1 || n > len(items) {
				return nil, fmt.Errorf("ORDER BY %s: expected a column or a select-list position", sqlparser.String(e))
			}
			e = items[n-1].expr
		}
		x, err := t.agg(e)
		if err != nil {
			return nil, err
		}
		key, ok := x.(string)
		if !ok || !strings.HasPrefix(key, "$") || strings.HasPrefix(key, "$$") {
			key = fmt.Sprintf("$__o%d", i)
			hidden[key[1:]] = x
		}
		sorts = append(sorts, bson.E{Key: key[1:], Value: direction(o)})
	}
	if len(hidden) > 0 {
		pipe = append(pipe, Doc{"$set": hidden})
	}
	if len(sorts) > 0 {
		pipe = append(pipe, Doc{"$sort": sorts})
	}
	skip, lim, err := limits(sel.Limit)
	if err != nil {
		return nil, err
	}
	pipe = appendPage(pipe, skip, lim)

	t.ref = afterGroup
	proj := Doc{"_id": 0}
	for _, it := range items {
		x, err := t.agg(it.expr)
		if err != nil {
			return nil, err
		}
		switch x.(type) {
		case string, Doc:
		default:
			x = Doc{"$literal": x}
		}
		if s, ok := x.(string); ok && !strings.HasPrefix(s, "$") {
			x = Doc{"$literal": s}
		}
		proj[it.name] = x
	}
	if len(t.pre) > 0 {
		return nil, fmt.Errorf("correlated subqueries are not supported in an aggregate query")
	}
	pipe = append(pipe, Doc{"$project": proj})
	plan.Pipeline = pipe

	if len(sel.GroupBy) == 0 && sel.Distinct == "" && sel.Having == nil {
		plan.EmptyRow = Doc{}
		for _, it := range items {
			if f, ok := it.expr.(*sqlparser.FuncExpr); ok && (strings.EqualFold(f.Name.String(), "count") || strings.EqualFold(f.Name.String(), "count_big")) {
				plan.EmptyRow[it.name] = 0
			} else {
				plan.EmptyRow[it.name] = nil
			}
		}
	}
	return plan, nil
}

func (t *tr) accumulator(f *sqlparser.FuncExpr) (any, error) {
	op := strings.ToLower(f.Name.String())
	if op == "count_big" {
		op = "count"
	}
	if len(f.Exprs) != 1 {
		return nil, fmt.Errorf("%s() expects one argument", strings.ToUpper(op))
	}
	var arg sqlparser.Expr
	switch a := f.Exprs[0].(type) {
	case *sqlparser.StarExpr:
		if op != "count" {
			return nil, fmt.Errorf("%s(*) is invalid", strings.ToUpper(op))
		}
		return Doc{"$sum": 1}, nil
	case *sqlparser.AliasedExpr:
		arg = a.Expr
	}
	if hasAgg(arg) {
		return nil, fmt.Errorf("aggregate functions cannot be nested")
	}
	x, err := t.agg(arg)
	if err != nil {
		return nil, err
	}
	if f.Distinct {
		if op != "count" {
			return nil, fmt.Errorf("%s(DISTINCT …) is not supported; only COUNT(DISTINCT …)", strings.ToUpper(op))
		}
		return Doc{"$addToSet": x}, nil
	}
	if op == "count" {
		// COUNT(x) skips NULL and missing values.
		return Doc{"$sum": Doc{"$cond": []any{Doc{"$in": []any{Doc{"$type": x}, []any{"null", "missing"}}}, 0, 1}}}, nil
	}
	return Doc{"$" + op: x}, nil
}

func limits(l *sqlparser.Limit) (skip, limit int64, err error) {
	if l == nil {
		return 0, 0, nil
	}
	if l.Offset != nil {
		if skip, err = intVal(l.Offset); err != nil {
			return 0, 0, err
		}
	}
	limit, err = intVal(l.Rowcount)
	return skip, limit, err
}

func intVal(e sqlparser.Expr) (int64, error) {
	v, ok := e.(*sqlparser.SQLVal)
	if !ok || v.Type != sqlparser.IntVal {
		return 0, fmt.Errorf("LIMIT/OFFSET must be integers")
	}
	return strconv.ParseInt(string(v.Val), 10, 64)
}
