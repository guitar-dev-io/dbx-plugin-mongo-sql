package mongoexec

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/local/dbx-plugin-mongo-sql/internal/sqlmongo"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestJoinIntegration(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("MONGO_TEST_URI not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, err := Connect(ctx, uri, "sqltest_join")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	db := c.Client.Database("sqltest_join")
	_ = db.Drop(ctx)
	defer db.Drop(ctx)

	ann, bob, cy := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	mustInsert := func(coll string, docs ...any) {
		if _, err := db.Collection(coll).InsertMany(ctx, docs); err != nil {
			t.Fatal(err)
		}
	}
	mustInsert("customers",
		bson.M{"_id": ann, "name": "Ann", "country": "TH", "vip": true},
		bson.M{"_id": bob, "name": "Bob", "country": "US", "vip": false},
		bson.M{"_id": cy, "name": "Cy", "country": "TH", "vip": false},
	)
	// customerId is stored inconsistently: ObjectId, hex string, and one missing.
	mustInsert("orders",
		bson.M{"no": 1, "customerId": ann, "total": 120, "at": time.Date(2024, 1, 5, 0, 0, 0, 0, time.UTC)},
		bson.M{"no": 2, "customerId": ann.Hex(), "total": 30, "at": time.Date(2024, 2, 5, 0, 0, 0, 0, time.UTC)},
		bson.M{"no": 3, "customerId": bob.Hex(), "total": 75, "at": time.Date(2024, 2, 9, 0, 0, 0, 0, time.UTC)},
		bson.M{"no": 4, "total": 5},
	)
	mustInsert("items",
		bson.M{"orderNo": 1, "sku": "A", "qty": 2}, bson.M{"orderNo": 1, "sku": "B", "qty": 1},
		bson.M{"orderNo": 3, "sku": "A", "qty": 5},
	)
	run := func(sql string) *Result {
		t.Helper()
		p, err := sqlmongo.Translate(sql)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		r, err := c.Execute(ctx, "", p)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return r
	}
	num := func(v any) float64 {
		switch x := v.(type) {
		case float64:
			return x
		case int:
			return float64(x)
		case int64:
			return float64(x)
		}
		t.Fatalf("not a number: %#v", v)
		return 0
	}

	// INNER JOIN matches ObjectId and hex-string keys alike; the order without a customer drops out.
	r := run("SELECT o.no, c.name FROM orders o INNER JOIN customers c ON c._id = o.customerId ORDER BY o.no")
	if len(r.Rows) != 3 || r.Rows[0]["name"] != "Ann" || r.Rows[1]["name"] != "Ann" || r.Rows[2]["name"] != "Bob" {
		t.Fatalf("inner join: %+v", r.Rows)
	}
	// LEFT JOIN keeps it, with NULL customer columns.
	r = run("SELECT o.no, c.name FROM orders o LEFT JOIN customers c ON o.customerId = c._id ORDER BY o.no")
	if len(r.Rows) != 4 || r.Rows[3]["name"] != nil {
		t.Fatalf("left join: %+v", r.Rows)
	}
	// Extra ON conditions, WHERE on both sides, three tables, aggregates over the join.
	r = run(`SELECT c.name, COUNT(*) AS lines, SUM(i.qty) AS qty
	         FROM customers c
	         JOIN orders o ON o.customerId = c._id AND o.total >= 50
	         JOIN items i ON i.orderNo = o.no
	         WHERE c.country IN ('TH', 'US')
	         GROUP BY c.name ORDER BY qty DESC`)
	if len(r.Rows) != 2 || r.Rows[0]["name"] != "Bob" || num(r.Rows[0]["qty"]) != 5 || r.Rows[1]["name"] != "Ann" || num(r.Rows[1]["lines"]) != 2 {
		t.Fatalf("3-way join: %+v", r.Rows)
	}
	// Customers without orders (LEFT JOIN … IS NULL).
	r = run("SELECT c.name FROM customers c LEFT JOIN orders o ON o.customerId = c._id WHERE o.no IS NULL")
	if len(r.Rows) != 1 || r.Rows[0]["name"] != "Cy" {
		t.Fatalf("anti join: %+v", r.Rows)
	}
	// Non-equi join.
	r = run("SELECT o.no, c.name FROM orders o JOIN customers c ON c.vip = TRUE AND o.total > 100")
	if len(r.Rows) != 1 || num(r.Rows[0]["no"]) != 1 {
		t.Fatalf("non-equi join: %+v", r.Rows)
	}
	// SELECT * keeps joined rows nested; c.* spreads them.
	r = run("SELECT TOP 1 o.no, c.* FROM orders o JOIN customers c ON c._id = o.customerId ORDER BY o.no")
	if len(r.Rows) != 1 || r.Rows[0]["name"] != "Ann" || r.Rows[0]["country"] != "TH" {
		t.Fatalf("c.*: %+v", r.Rows)
	}

	// Subqueries: uncorrelated IN, scalar, correlated EXISTS and scalar.
	r = run("SELECT no FROM orders WHERE customerId IN (SELECT _id FROM customers WHERE vip = TRUE) ORDER BY no")
	if len(r.Rows) != 2 {
		t.Fatalf("IN subquery: %+v", r.Rows)
	}
	r = run("SELECT no FROM orders WHERE total > (SELECT AVG(total) FROM orders)")
	if len(r.Rows) != 2 {
		t.Fatalf("scalar subquery: %+v", r.Rows)
	}
	r = run("SELECT name FROM customers c WHERE NOT EXISTS (SELECT 1 FROM orders o WHERE o.customerId = c._id) ")
	if len(r.Rows) != 1 || r.Rows[0]["name"] != "Cy" {
		t.Fatalf("NOT EXISTS: %+v", r.Rows)
	}
	r = run("SELECT name, (SELECT COUNT(*) FROM orders o WHERE o.customerId = c._id) AS n FROM customers c ORDER BY name")
	if len(r.Rows) != 3 || num(r.Rows[0]["n"]) != 2 || num(r.Rows[2]["n"]) != 0 {
		t.Fatalf("correlated scalar: %+v", r.Rows)
	}

	// T-SQL syntax and functions.
	r = run("SELECT TOP 2 [no], DATEPART(month, [at]) AS m, 'No. ' + CAST([no] AS VARCHAR(10)) AS label FROM dbo.orders WITH (NOLOCK) WHERE [at] >= DATEADD(day, -40, '2024-02-10') ORDER BY [no] DESC")
	if len(r.Rows) != 2 || num(r.Rows[0]["no"]) != 3 || num(r.Rows[0]["m"]) != 2 || r.Rows[0]["label"] != "No. 3" {
		t.Fatalf("t-sql: %+v", r.Rows)
	}
	r = run("SELECT no FROM orders ORDER BY no OFFSET 1 ROWS FETCH NEXT 2 ROWS ONLY")
	if len(r.Rows) != 2 || num(r.Rows[0]["no"]) != 2 {
		t.Fatalf("offset/fetch: %+v", r.Rows)
	}
	r = run("SELECT DATEDIFF(day, at, DATEADD(month, 1, at)) AS d FROM orders WHERE no = 1")
	if num(r.Rows[0]["d"]) != 31 {
		t.Fatalf("datediff/dateadd: %+v", r.Rows)
	}

	// Writes with a subquery.
	r = run("UPDATE orders SET flagged = TRUE WHERE customerId IN (SELECT _id FROM customers WHERE country = 'US')")
	if r.Rows[0]["modified"] != int64(1) {
		t.Fatalf("update with subquery: %+v", r.Rows)
	}
	r = run("DELETE TOP (1) FROM items WHERE orderNo IN (SELECT no FROM orders WHERE flagged = TRUE)")
	if *r.Affected != 1 {
		t.Fatalf("delete with subquery: %+v", r.Rows)
	}
}
