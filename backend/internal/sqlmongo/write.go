package sqlmongo

import (
	"fmt"
	"strings"

	"github.com/xwb1989/sqlparser"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func (t *tr) insertPlan(s *sqlparser.Insert) (*Plan, error) {
	if s.Action == sqlparser.ReplaceStr {
		return nil, fmt.Errorf("REPLACE is not supported; use UPDATE or INSERT")
	}
	if len(s.OnDup) > 0 {
		return nil, fmt.Errorf("ON DUPLICATE KEY UPDATE is not supported")
	}
	coll := s.Table.Name.String()
	t.quals[coll] = true
	if len(s.Columns) == 0 {
		return nil, fmt.Errorf("INSERT needs a column list: INSERT INTO %s (a, b) VALUES (1, 'x')", coll)
	}
	rows, ok := s.Rows.(sqlparser.Values)
	if !ok {
		return nil, fmt.Errorf("INSERT … SELECT is not supported; use VALUES")
	}
	plan := &Plan{Collection: coll, Kind: "insert"}
	for n, row := range rows {
		if len(row) != len(s.Columns) {
			return nil, fmt.Errorf("row %d has %d values for %d columns", n+1, len(row), len(s.Columns))
		}
		doc := bson.D{}
		for i, col := range s.Columns {
			v, _, err := t.constant(row[i])
			if err == errNotConst {
				return nil, fmt.Errorf("INSERT values must be constants, got %s", sqlparser.String(row[i]))
			}
			if err != nil {
				return nil, err
			}
			doc = setPath(doc, strings.Split(col.String(), "."), v)
		}
		plan.Documents = append(plan.Documents, doc)
	}
	return plan, nil
}

// setPath sets a dotted path in an ordered document, creating sub-documents:
// columns address.city and address.zip become {address: {city, zip}}.
func setPath(d bson.D, path []string, v any) bson.D {
	for i := range d {
		if d[i].Key != path[0] {
			continue
		}
		if len(path) == 1 {
			d[i].Value = v
		} else {
			sub, _ := d[i].Value.(bson.D)
			d[i].Value = setPath(sub, path[1:], v)
		}
		return d
	}
	if len(path) == 1 {
		return append(d, bson.E{Key: path[0], Value: v})
	}
	return append(d, bson.E{Key: path[0], Value: setPath(nil, path[1:], v)})
}

// writeTarget reads the shared parts of UPDATE and DELETE. A WHERE clause is required
// so a forgotten one cannot touch every document; WHERE 1=1 states the intent.
func (t *tr) writeTarget(verb string, tables sqlparser.TableExprs, where *sqlparser.Where, order sqlparser.OrderBy, limit *sqlparser.Limit) (*Plan, error) {
	coll, err := t.table(tables)
	if err != nil {
		return nil, err
	}
	if where == nil {
		return nil, fmt.Errorf("%s without WHERE would affect every document in %s; add WHERE 1=1 if that is intended", verb, coll)
	}
	if len(order) > 0 {
		return nil, fmt.Errorf("%s … ORDER BY is not supported", verb)
	}
	plan := &Plan{Collection: coll, Kind: strings.ToLower(verb), Multi: true}
	if limit != nil {
		skip, n, err := limits(limit)
		if err != nil {
			return nil, err
		}
		if skip != 0 || n != 1 {
			return nil, fmt.Errorf("%s supports only LIMIT 1", verb)
		}
		plan.Multi = false
	}
	f, err := t.filter(where.Expr)
	if err != nil {
		return nil, err
	}
	if len(t.pre) > 0 {
		return nil, fmt.Errorf("%s supports only uncorrelated subqueries (WHERE x IN (SELECT …) without outer columns)", verb)
	}
	plan.Filter = f
	return plan, nil
}

func (t *tr) updatePlan(s *sqlparser.Update) (*Plan, error) {
	plan, err := t.writeTarget("UPDATE", s.TableExprs, s.Where, s.OrderBy, s.Limit)
	if err != nil {
		return nil, err
	}
	consts, exprs := Doc{}, Doc{}
	pipeline := false
	for _, ue := range s.Exprs {
		p := t.path(ue.Name)
		v, _, err := t.constant(ue.Expr)
		switch {
		case err == nil:
			consts[p] = v
			switch v.(type) {
			case string, int64, float64, bool, nil:
				exprs[p], _ = t.agg(ue.Expr)
			default:
				exprs[p] = Doc{"$literal": v}
			}
		case err == errNotConst:
			// SET n = n + 1 and other expressions need an update pipeline.
			x, err := t.agg(ue.Expr)
			if err != nil {
				return nil, err
			}
			exprs[p] = x
			pipeline = true
		default:
			return nil, err
		}
	}
	if pipeline {
		plan.Update = []Doc{{"$set": exprs}}
	} else {
		plan.Update = Doc{"$set": consts}
	}
	return plan, nil
}

func (t *tr) deletePlan(s *sqlparser.Delete) (*Plan, error) {
	if len(s.Targets) > 0 {
		return nil, fmt.Errorf("multi-collection DELETE is not supported")
	}
	return t.writeTarget("DELETE", s.TableExprs, s.Where, s.OrderBy, s.Limit)
}
