// Package mongoexec runs sqlmongo plans against a MongoDB deployment.
package mongoexec

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/local/dbx-plugin-mongo-sql/internal/sqlmongo"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/connstring"
)

// DefaultLimit caps unbounded queries so a stray SELECT * cannot flood the UI.
const DefaultLimit = 1000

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
	if db == "" {
		db = c.Database
	}
	if db == "" {
		return nil, fmt.Errorf("no database selected: choose one, or include it in the connection string path")
	}
	coll := c.Client.Database(db).Collection(plan.Collection)
	var cur *mongo.Cursor
	var err error
	capped := false
	switch plan.Kind {
	case "find":
		filter := any(bson.D{})
		if len(plan.Filter) > 0 {
			filter = plan.Filter
		}
		limit := plan.Limit
		if limit == 0 || limit > DefaultLimit {
			limit, capped = DefaultLimit, plan.Limit == 0 || plan.Limit > DefaultLimit
		}
		opts := options.Find().SetLimit(limit)
		if plan.Skip > 0 {
			opts.SetSkip(plan.Skip)
		}
		if len(plan.Projection) > 0 {
			opts.SetProjection(plan.Projection)
		}
		if len(plan.Sort) > 0 {
			var sorts bson.D
			for _, s := range plan.Sort {
				for k, v := range s {
					sorts = append(sorts, bson.E{Key: k, Value: v})
				}
			}
			opts.SetSort(sorts)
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
			pipeline = append(pipeline, bson.D{{Key: "$limit", Value: int64(DefaultLimit)}})
			capped = true
		}
		cur, err = coll.Aggregate(ctx, pipeline)
	default:
		return nil, fmt.Errorf("unknown plan kind %q", plan.Kind)
	}
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	res := &Result{Plan: plan, Rows: []map[string]any{}, Columns: []string{}}
	seen := map[string]bool{}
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
	res.Truncated = capped && len(res.Rows) >= DefaultLimit
	return res, nil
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
