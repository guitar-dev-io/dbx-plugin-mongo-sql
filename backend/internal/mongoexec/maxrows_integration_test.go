package mongoexec

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/local/dbx-plugin-mongo-sql/internal/sqlmongo"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestExecuteMaxIntegration(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("MONGO_TEST_URI not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, err := Connect(ctx, uri, "sqltest_max")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	db := c.Client.Database("sqltest_max")
	_ = db.Drop(ctx)
	defer db.Drop(ctx)
	docs := make([]any, 1500)
	for i := range docs {
		docs[i] = bson.D{{Key: "n", Value: i}}
	}
	if _, err := db.Collection("p").InsertMany(ctx, docs); err != nil {
		t.Fatal(err)
	}
	run := func(sql string, max int64) *Result {
		t.Helper()
		plan, err := sqlmongo.Translate(sql)
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.ExecuteMax(ctx, "sqltest_max", plan, max)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if r := run("SELECT * FROM p", 0); len(r.Rows) != DefaultLimit || !r.Truncated {
		t.Fatalf("default cap: %d rows, truncated=%v", len(r.Rows), r.Truncated)
	}
	if r := run("SELECT * FROM p", 5000); len(r.Rows) != 1500 || r.Truncated {
		t.Fatalf("raised cap: %d rows, truncated=%v", len(r.Rows), r.Truncated)
	}
	if r := run("SELECT * FROM p", 200); len(r.Rows) != 200 || !r.Truncated {
		t.Fatalf("lower cap: %d rows, truncated=%v", len(r.Rows), r.Truncated)
	}
	if r := run("SELECT * FROM p LIMIT 7", 5000); len(r.Rows) != 7 || r.Truncated {
		t.Fatalf("user LIMIT wins: %d rows, truncated=%v", len(r.Rows), r.Truncated)
	}
	if r := run("SELECT * FROM p", 10_000_000); len(r.Rows) != 1500 {
		t.Fatalf("clamped cap: %d rows", len(r.Rows))
	}
}
