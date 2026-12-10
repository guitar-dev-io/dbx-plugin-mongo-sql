package sqlmongo

import (
	"fmt"
	"strings"

	"github.com/xwb1989/sqlparser"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type joinSpec struct {
	alias, coll string
	left        bool
	on          sqlparser.Expr
	using       sqlparser.Columns
}

// from reads FROM: the base collection and the JOINed tables, left to right.
func (t *tr) from(exprs sqlparser.TableExprs) (string, []joinSpec, error) {
	if len(exprs) != 1 {
		return "", nil, fmt.Errorf("list tables with JOIN … ON instead of commas")
	}
	var specs []joinSpec
	var walk func(te sqlparser.TableExpr) (string, error)
	walk = func(te sqlparser.TableExpr) (string, error) {
		switch v := te.(type) {
		case *sqlparser.AliasedTableExpr:
			return t.base(v)
		case *sqlparser.ParenTableExpr:
			if len(v.Exprs) == 1 {
				return walk(v.Exprs[0])
			}
		case *sqlparser.JoinTableExpr:
			base, err := walk(v.LeftExpr)
			if err != nil {
				return "", err
			}
			right, ok := v.RightExpr.(*sqlparser.AliasedTableExpr)
			if !ok {
				return "", fmt.Errorf("nested joins on the right side are not supported")
			}
			name, ok := right.Expr.(sqlparser.TableName)
			if !ok {
				return "", fmt.Errorf("subqueries in FROM are not supported")
			}
			if q := name.Qualifier.String(); q != "" && !strings.EqualFold(q, "dbo") && q != t.db {
				return "", fmt.Errorf("cannot JOIN across databases (%s): MongoDB $lookup reads the same database only", q)
			}
			spec := joinSpec{coll: name.Name.String(), alias: right.As.String(), on: v.Condition.On, using: v.Condition.Using}
			if spec.alias == "" {
				spec.alias = spec.coll
			}
			if t.quals[spec.alias] || t.joins[spec.alias] != "" {
				return "", fmt.Errorf("table alias %s is used twice; give each table its own alias", spec.alias)
			}
			switch v.Join {
			case sqlparser.JoinStr, sqlparser.StraightJoinStr:
			case sqlparser.LeftJoinStr:
				spec.left = true
			case sqlparser.RightJoinStr:
				return "", fmt.Errorf("RIGHT JOIN is not supported; swap the tables and use LEFT JOIN")
			default:
				return "", fmt.Errorf("%s is not supported; use JOIN … ON", strings.ToUpper(v.Join))
			}
			t.joins[spec.alias] = spec.coll
			specs = append(specs, spec)
			return base, nil
		}
		return "", fmt.Errorf("unsupported FROM clause %q", sqlparser.String(te))
	}
	base, err := walk(exprs[0])
	return base, specs, err
}

// joinStages joins one table: $lookup into a field named after its alias, then $unwind
// (keeping unmatched rows for LEFT JOIN). An equality in ON becomes localField/foreignField,
// which uses the joined collection's index; the other ON conditions filter the matches.
func (t *tr) joinStages(j joinSpec) ([]Doc, error) {
	var terms []sqlparser.Expr
	if j.on != nil {
		terms = splitAnd(j.on)
	}
	for _, c := range j.using {
		terms = append(terms, &sqlparser.ComparisonExpr{
			Operator: sqlparser.EqualStr,
			Left:     &sqlparser.ColName{Name: c},
			Right:    &sqlparser.ColName{Name: c, Qualifier: sqlparser.TableName{Name: sqlparser.NewTableIdent(j.alias)}},
		})
	}
	isForeign := func(c *sqlparser.ColName) bool { return firstQualifier(c) == j.alias }
	refsForeign := func(e sqlparser.Expr) bool {
		found := false
		_ = sqlparser.Walk(func(n sqlparser.SQLNode) (bool, error) {
			switch x := n.(type) {
			case *sqlparser.ColName:
				found = found || isForeign(x)
			case *sqlparser.Subquery:
				found = true
			}
			return !found, nil
		}, e)
		return found
	}
	eq := -1
	var local sqlparser.Expr
	var foreign *sqlparser.ColName
	for i, term := range terms {
		cmp, ok := term.(*sqlparser.ComparisonExpr)
		if !ok || cmp.Operator != sqlparser.EqualStr {
			continue
		}
		if fc, ok := cmp.Right.(*sqlparser.ColName); ok && isForeign(fc) && !refsForeign(cmp.Left) {
			eq, local, foreign = i, cmp.Left, fc
			break
		}
		if fc, ok := cmp.Left.(*sqlparser.ColName); ok && isForeign(fc) && !refsForeign(cmp.Right) {
			eq, local, foreign = i, cmp.Right, fc
			break
		}
	}
	var stages []Doc
	if eq >= 0 {
		lx, err := t.agg(local)
		if err != nil {
			return nil, err
		}
		key := t.tmp("jk")
		stages = append(stages,
			Doc{"$set": Doc{key: keyCandidates(lx)}},
			Doc{"$lookup": Doc{"from": j.coll, "localField": key, "foreignField": t.path(foreign)[len(j.alias)+1:], "as": j.alias}},
			Doc{"$unset": key})
		rest := append(append([]sqlparser.Expr{}, terms[:eq]...), terms[eq+1:]...)
		if len(rest) > 0 {
			cond, err := t.onForeign(j.alias, "$$jrow.", nil, andOf(rest))
			if err != nil {
				return nil, err
			}
			stages = append(stages, Doc{"$set": Doc{j.alias: Doc{"$filter": Doc{"input": "$" + j.alias, "as": "jrow", "cond": cond}}}})
		}
	} else {
		// No equality to index on: correlate with let variables and $expr.
		lets := Doc{}
		pipeline := []any{}
		if len(terms) > 0 {
			cond, err := t.onForeign(j.alias, "$", lets, andOf(terms))
			if err != nil {
				return nil, err
			}
			pipeline = append(pipeline, Doc{"$match": Doc{"$expr": cond}})
		}
		lk := Doc{"from": j.coll, "pipeline": pipeline, "as": j.alias}
		if len(lets) > 0 {
			lk["let"] = lets
		}
		stages = append(stages, Doc{"$lookup": lk})
	}
	return append(stages, Doc{"$unwind": Doc{"path": "$" + j.alias, "preserveNullAndEmptyArrays": j.left}}), nil
}

// onForeign translates an ON condition where the joined table's columns are read through
// prefix ("$$jrow." inside $filter, "$" inside a $lookup pipeline). With lets, the other
// tables' columns become let variables, as a $lookup pipeline requires.
func (t *tr) onForeign(alias, prefix string, lets Doc, e sqlparser.Expr) (any, error) {
	prev := t.ref
	defer func() { t.ref = prev }()
	names := map[string]string{}
	t.ref = func(x sqlparser.Expr) (any, bool, error) {
		if c, ok := x.(*sqlparser.ColName); ok {
			p := t.path(c)
			if firstQualifier(c) == alias {
				return prefix + p[len(alias)+1:], true, nil
			}
			if lets != nil {
				if names[p] == "" {
					names[p] = fmt.Sprintf("l%d", len(lets))
					lets[names[p]] = "$" + p
				}
				return "$$" + names[p], true, nil
			}
		}
		if prev != nil {
			return prev(x)
		}
		return nil, false, nil
	}
	return t.agg(e)
}

// keyCandidates is the localField value for a join key: the key in every form it may be
// stored as on the other side (ObjectId ↔ hex string, number ↔ numeric string), arrays
// flattened, NULLs dropped. With no usable key it is [MinKey], which matches nothing
// (an empty or null localField would match documents missing the field).
func keyCandidates(x any) any {
	conv := func(to string) Doc {
		return Doc{"$convert": Doc{"input": "$$this", "to": to, "onError": nil, "onNull": nil}}
	}
	forms := []any{
		"$$this",
		conv("objectId"),
		Doc{"$cond": []any{Doc{"$eq": []any{Doc{"$type": "$$this"}, "date"}}, nil, conv("string")}},
		Doc{"$cond": []any{Doc{"$eq": []any{Doc{"$type": "$$this"}, "string"}}, conv("double"), nil}},
	}
	all := Doc{"$reduce": Doc{
		"input":        Doc{"$cond": []any{Doc{"$isArray": x}, x, []any{x}}},
		"initialValue": []any{},
		"in":           Doc{"$concatArrays": []any{"$$value", forms}},
	}}
	keys := Doc{"$filter": Doc{"input": all, "cond": Doc{"$ne": []any{"$$this", nil}}}}
	return Doc{"$let": Doc{
		"vars": Doc{"k": keys},
		"in":   Doc{"$cond": []any{Doc{"$eq": []any{Doc{"$size": "$$k"}, 0}}, []any{bson.MinKey{}}, "$$k"}},
	}}
}
