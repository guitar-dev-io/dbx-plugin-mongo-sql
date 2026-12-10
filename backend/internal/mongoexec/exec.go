// Package mongoexec runs sqlmongo plans against a MongoDB deployment.
package mongoexec

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/local/dbx-plugin-mongo-sql/internal/sqlmongo"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/connstring"
)

// DefaultLimit caps unbounded queries so a stray SELECT * cannot flood the UI.
const DefaultLimit = 1000

// ExportMaxRows is the most rows an export may re-fetch (the grid itself stays at DefaultLimit).
const ExportMaxRows = 100000

// MaxSubqueryRows bounds an uncorrelated subquery, whose values are inlined into the query.
const MaxSubqueryRows = 100000

// Conn is a live MongoDB connection plus its default database.
type Conn struct {
	Client   *mongo.Client
	Database string
}

type Result struct {
	Columns   []string         `json:"columns"`
	Rows      []map[string]any `json:"rows"`
	Truncated bool             `json:"truncated"`
	Plan      *sqlmongo.Plan   `json:"plan"`
	// Ids are the rows' _id values when the query did not select _id (so rows stay editable).
	Ids []any `json:"ids,omitempty"`
	// Affected and Message are set for INSERT/UPDATE/DELETE.
	Affected *int64 `json:"affected,omitempty"`
	Message  string `json:"message,omitempty"`
}

func Connect(ctx context.Context, uri, database string) (*Conn, error) {
	opts := options.Client().ApplyURI(uri)
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	client, err := mongo.Connect(opts)
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, err
	}
	if database == "" {
		database = databaseFromURI(uri)
	}
	return &Conn{Client: client, Database: database}, nil
}

func databaseFromURI(uri string) string {
	cs, err := connstring.ParseAndValidate(uri)
	if err != nil {
		return ""
	}
	return cs.Database
}

func (c *Conn) Close() { _ = c.Client.Disconnect(context.Background()) }

func (c *Conn) Version(ctx context.Context) string {
	var out bson.M
	if err := c.Client.Database("admin").RunCommand(ctx, bson.D{{Key: "buildInfo", Value: 1}}).Decode(&out); err == nil {
		if v, ok := out["version"].(string); ok {
			return v
		}
	}
	return ""
}

func (c *Conn) Databases(ctx context.Context) ([]string, error) {
	return c.Client.ListDatabaseNames(ctx, bson.D{})
}

func (c *Conn) Collections(ctx context.Context, db string) ([]string, error) {
	if db == "" {
		db = c.Database
	}
	if db == "" {
		return nil, fmt.Errorf("no database selected")
	}
	names, err := c.Client.Database(db).ListCollectionNames(ctx, bson.D{})
	sort.Strings(names)
	return names, err
}

// Execute translates nothing: it runs an already translated plan.
func (c *Conn) Execute(ctx context.Context, db string, plan *sqlmongo.Plan) (*Result, error) {
	return c.ExecuteMax(ctx, db, plan, DefaultLimit)
}

// ExecuteMax is Execute with a different cap on the rows an unbounded query returns.
func (c *Conn) ExecuteMax(ctx context.Context, db string, plan *sqlmongo.Plan, maxRows int64) (*Result, error) {
	if maxRows <= 0 {
		maxRows = DefaultLimit
	}
	if maxRows > ExportMaxRows {
		maxRows = ExportMaxRows
	}
	if db == "" {
		db = c.Database
	}
	if plan.Database != "" {
		db = plan.Database
	}
	if db == "" {
		return nil, fmt.Errorf("no database selected: choose one, or include it in the connection string path")
	}
	shown := plan
	if len(plan.Subqueries) > 0 {
		vals := make([][]any, 0, len(plan.Subqueries))
		for i, sp := range plan.Subqueries {
			v, err := c.values(ctx, db, sp.Bind(vals))
			if err != nil {
				return nil, fmt.Errorf("subquery %d: %w", i+1, err)
			}
			vals = append(vals, v)
		}
		plan = plan.Bind(vals)
	}
	coll := c.Client.Database(db).Collection(plan.Collection)
	if plan.IsWrite() {
		res, err := write(ctx, coll, plan)
		if res != nil {
			res.Plan = shown
		}
		return res, err
	}
	// SELECT a, b hides _id; fetch it anyway so the grid can edit the rows.
	hideID := false
	if plan.Kind == "find" && plan.Projection != nil && plan.Projection["_id"] == 0 {
		cp := *plan
		cp.Projection = sqlmongo.Doc{}
		for k, v := range plan.Projection {
			cp.Projection[k] = v
		}
		cp.Projection["_id"] = 1
		plan, hideID = &cp, true
	}
	cur, capped, err := read(ctx, coll, plan, maxRows)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	res := &Result{Plan: shown, Rows: []map[string]any{}, Columns: []string{}}
	seen := map[string]bool{}
	if hideID {
		seen["_id"] = true
		res.Ids = []any{}
	}
	for cur.Next(ctx) {
		raw, err := bson.MarshalExtJSON(cur.Current, false, false)
		if err != nil {
			return nil, err
		}
		row := map[string]any{}
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, err
		}
		for _, k := range keyNames(cur.Current) {
			if !seen[k] {
				seen[k] = true
				res.Columns = append(res.Columns, k)
			}
		}
		if hideID {
			res.Ids = append(res.Ids, row["_id"])
			delete(row, "_id")
		}
		res.Rows = append(res.Rows, row)
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}
	if len(res.Rows) == 0 && len(plan.EmptyRow) > 0 {
		row := map[string]any{}
		for k, v := range plan.EmptyRow {
			row[k] = v
			res.Columns = append(res.Columns, k)
		}
		sort.Strings(res.Columns)
		res.Rows = append(res.Rows, row)
	}
	res.Truncated = capped && int64(len(res.Rows)) >= maxRows
	return res, nil
}

// read runs a find or aggregate plan returning at most max documents; capped reports
// that the limit was imposed here rather than by the query.
func read(ctx context.Context, coll *mongo.Collection, plan *sqlmongo.Plan, max int64) (cur *mongo.Cursor, capped bool, err error) {
	switch plan.Kind {
	case "find":
		filter := any(bson.D{})
		if len(plan.Filter) > 0 {
			filter = plan.Filter
		}
		limit := plan.Limit
		if limit == 0 || limit > max {
			limit, capped = max, true
		}
		opts := options.Find().SetLimit(limit)
		if plan.Skip > 0 {
			opts.SetSkip(plan.Skip)
		}
		if len(plan.Projection) > 0 {
			opts.SetProjection(plan.Projection)
		}
		if len(plan.Sort) > 0 {
			opts.SetSort(plan.Sort)
		}
		cur, err = coll.Find(ctx, filter, opts)
	case "aggregate":
		pipeline := make([]any, 0, len(plan.Pipeline)+1)
		hasLimit := false
		for _, st := range plan.Pipeline {
			if _, ok := st["$limit"]; ok {
				hasLimit = true
			}
			pipeline = append(pipeline, st)
		}
		if !hasLimit {
			pipeline = append(pipeline, bson.D{{Key: "$limit", Value: max}})
			capped = true
		}
		cur, err = coll.Aggregate(ctx, pipeline)
	default:
		err = fmt.Errorf("unknown plan kind %q", plan.Kind)
	}
	return cur, capped, err
}

// values runs an uncorrelated subquery and returns its output column, one value per row.
func (c *Conn) values(ctx context.Context, db string, plan *sqlmongo.Plan) ([]any, error) {
	if plan.Database != "" {
		db = plan.Database
	}
	cur, _, err := read(ctx, c.Client.Database(db).Collection(plan.Collection), plan, MaxSubqueryRows+1)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var out []any
	for cur.Next(ctx) {
		if len(out) == MaxSubqueryRows {
			return nil, fmt.Errorf("returned more than %d rows; narrow it with WHERE, or use JOIN", MaxSubqueryRows)
		}
		var v any
		if plan.Column != "" {
			if rv, err := cur.Current.LookupErr(strings.Split(plan.Column, ".")...); err == nil {
				if err := rv.Unmarshal(&v); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, v)
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 && len(plan.EmptyRow) > 0 {
		out = append(out, plan.EmptyRow[plan.Column])
	}
	return out, nil
}

func write(ctx context.Context, coll *mongo.Collection, plan *sqlmongo.Plan) (*Result, error) {
	filter := any(bson.D{})
	if len(plan.Filter) > 0 {
		filter = plan.Filter
	}
	var row map[string]any
	var n int64
	var msg string
	switch plan.Kind {
	case "insert":
		docs := make([]any, len(plan.Documents))
		for i, d := range plan.Documents {
			docs[i] = d
		}
		r, err := coll.InsertMany(ctx, docs)
		if err != nil {
			return nil, err
		}
		n = int64(len(r.InsertedIDs))
		ids := make([]any, 0, len(r.InsertedIDs))
		for _, id := range r.InsertedIDs {
			if oid, ok := id.(bson.ObjectID); ok {
				ids = append(ids, map[string]any{"$oid": oid.Hex()})
			} else {
				ids = append(ids, id)
			}
		}
		row = map[string]any{"inserted": n, "insertedIds": ids}
		msg = plural(n, "document") + " inserted"
	case "update":
		var r *mongo.UpdateResult
		var err error
		if plan.Multi {
			r, err = coll.UpdateMany(ctx, filter, plan.Update)
		} else {
			r, err = coll.UpdateOne(ctx, filter, plan.Update)
		}
		if err != nil {
			return nil, err
		}
		n = r.ModifiedCount
		row = map[string]any{"matched": r.MatchedCount, "modified": r.ModifiedCount}
		msg = fmt.Sprintf("%s matched, %d modified", plural(r.MatchedCount, "document"), r.ModifiedCount)
	case "delete":
		var r *mongo.DeleteResult
		var err error
		if plan.Multi {
			r, err = coll.DeleteMany(ctx, filter)
		} else {
			r, err = coll.DeleteOne(ctx, filter)
		}
		if err != nil {
			return nil, err
		}
		n = r.DeletedCount
		row = map[string]any{"deleted": n}
		msg = plural(n, "document") + " deleted"
	}
	cols := make([]string, 0, len(row))
	for k := range row {
		cols = append(cols, k)
	}
	sort.Strings(cols)
	return &Result{Plan: plan, Columns: cols, Rows: []map[string]any{row}, Affected: &n, Message: msg}, nil
}

func plural(n int64, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func keyNames(doc bson.Raw) []string {
	els, err := doc.Elements()
	if err != nil {
		return nil
	}
	keys := make([]string, 0, len(els))
	for _, e := range els {
		keys = append(keys, e.Key())
	}
	return keys
}
