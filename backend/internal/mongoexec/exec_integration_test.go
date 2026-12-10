package mongoexec

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/local/dbx-plugin-mongo-sql/internal/sqlmongo"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestIntegration(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("MONGO_TEST_URI not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Connect(ctx, uri, "sqltest")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	coll := c.Client.Database("sqltest").Collection("orders")
	_ = coll.Drop(ctx)
	_, err = coll.InsertMany(ctx, []any{
		bson.M{"status": "paid", "total": 10, "addr": bson.M{"city": "BKK"}},
		bson.M{"status": "paid", "total": 30, "addr": bson.M{"city": "CNX"}},
		bson.M{"status": "new", "total": 5, "addr": bson.M{"city": "BKK"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer coll.Drop(ctx)

	run := func(sql string) *Result {
		t.Helper()
		p, err := sqlmongo.Translate(sql)
		if err != nil {
			t.Fatal(err)
		}
		r, err := c.Execute(ctx, "", p)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return r
	}

	r := run("SELECT status, total FROM orders WHERE addr.city = 'BKK' ORDER BY total DESC")
	if len(r.Rows) != 2 || r.Rows[0]["total"].(float64) != 10 {
		t.Fatalf("find rows: %+v", r.Rows)
	}
	r = run("SELECT status, COUNT(*) AS n, SUM(total) AS s FROM orders GROUP BY status ORDER BY n DESC")
	if len(r.Rows) != 2 || r.Rows[0]["status"] != "paid" || r.Rows[0]["n"].(float64) != 2 || r.Rows[0]["s"].(float64) != 40 {
		t.Fatalf("group rows: %+v", r.Rows)
	}
	r = run("SELECT COUNT(*) FROM orders WHERE total >= 10")
	if len(r.Rows) != 1 || r.Rows[0]["count"].(float64) != 2 {
		t.Fatalf("count rows: %+v", r.Rows)
	}
	r = run("SELECT * FROM orders LIMIT 1")
	if len(r.Rows) != 1 || len(r.Columns) < 3 {
		t.Fatalf("star: %+v cols=%v", r.Rows, r.Columns)
	}
	r = run("SELECT COUNT(*) AS n, SUM(total) AS s FROM orders WHERE total > 9999")
	if len(r.Rows) != 1 || r.Rows[0]["n"] != 0 || r.Rows[0]["s"] != nil {
		t.Fatalf("empty aggregate: %+v", r.Rows)
	}
	if cols, err := c.Collections(ctx, ""); err != nil || len(cols) == 0 {
		t.Fatalf("collections %v %v", cols, err)
	}
}
