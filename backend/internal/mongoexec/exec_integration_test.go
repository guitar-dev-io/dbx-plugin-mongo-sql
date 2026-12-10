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
	if r = run("SELECT DISTINCT addr.city FROM orders"); len(r.Rows) != 2 {
		t.Fatalf("distinct: %+v", r.Rows)
	}
	r = run("SELECT addr.city AS city, COUNT(*) AS n FROM orders GROUP BY city HAVING n > 1")
	if len(r.Rows) != 1 || r.Rows[0]["city"] != "BKK" || r.Rows[0]["n"].(float64) != 2 {
		t.Fatalf("having: %+v", r.Rows)
	}
	r = run("SELECT COUNT(DISTINCT status) AS k, MAX(total) - MIN(total) AS spread FROM orders")
	if r.Rows[0]["k"].(float64) != 2 || r.Rows[0]["spread"].(float64) != 25 {
		t.Fatalf("count distinct: %+v", r.Rows)
	}
	if cols, err := c.Collections(ctx, ""); err != nil || len(cols) == 0 {
		t.Fatalf("collections %v %v", cols, err)
	}

	// WHERE matches values whatever type they were stored as.
	people := c.Client.Database("sqltest").Collection("people")
	_ = people.Drop(ctx)
	defer people.Drop(ctx)
	id := bson.NewObjectID()
	_, err = people.InsertMany(ctx, []any{
		bson.M{"_id": id, "name": "Ann", "code": "42", "joined": time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC), "tags": bson.A{"a", "b", "c"}},
		bson.M{"name": "bob", "code": 7, "joined": "2023-05-01", "tags": bson.A{"a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	count := func(sql string) int {
		t.Helper()
		return len(run(sql).Rows)
	}
	for sql, want := range map[string]int{
		"SELECT * FROM people WHERE _id = '" + id.Hex() + "'":      1,
		"SELECT * FROM people WHERE code = 42":                     1,
		"SELECT * FROM people WHERE code = '7'":                    1,
		"SELECT * FROM people WHERE joined >= '2024-01-01'":        1,
		"SELECT * FROM people WHERE joined < '2024-01-01'":         1,
		"SELECT * FROM people WHERE name LIKE 'B%'":                1,
		"SELECT * FROM people WHERE SIZE(tags) > 1":                1,
		"SELECT * FROM people WHERE LOWER(name) IN ('ann', 'bob')": 2,
		"SELECT * FROM people p WHERE p.tags = 'a'":                2,
	} {
		if got := count(sql); got != want {
			t.Errorf("%s: %d rows, want %d", sql, got, want)
		}
	}
	r = run("SELECT UPPER(name) AS n, SIZE(tags) AS k FROM people ORDER BY k DESC")
	if len(r.Rows) != 2 || r.Rows[0]["n"] != "ANN" || r.Rows[0]["k"].(float64) != 3 {
		t.Fatalf("computed: %+v", r.Rows)
	}

	// Writes.
	r = run("INSERT INTO people (name, `addr.city`, visits) VALUES ('Cy', 'BKK', 1), ('Di', 'CNX', 5)")
	if *r.Affected != 2 {
		t.Fatalf("insert: %+v", r)
	}
	r = run("UPDATE people SET visits = visits + 1 WHERE addr.city = 'BKK'")
	if r.Rows[0]["matched"] != int64(1) || r.Rows[0]["modified"] != int64(1) {
		t.Fatalf("update: %+v", r.Rows)
	}
	if r = run("SELECT visits FROM people WHERE name = 'Cy'"); r.Rows[0]["visits"].(float64) != 2 {
		t.Fatalf("after update: %+v", r.Rows)
	}
	r = run("UPDATE people SET status = 'vip' WHERE visits >= 1 LIMIT 1")
	if r.Rows[0]["modified"] != int64(1) {
		t.Fatalf("update one: %+v", r.Rows)
	}
	r = run("DELETE FROM people WHERE visits IS NOT NULL")
	if *r.Affected != 2 || count("SELECT * FROM people") != 2 {
		t.Fatalf("delete: %+v", r.Rows)
	}
}
