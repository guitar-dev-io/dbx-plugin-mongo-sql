package mongoexec

import (
	"context"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSetFieldScopeIntegration(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("MONGO_TEST_URI not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Connect(ctx, uri, "sqltest_scope")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	db := c.Client.Database("sqltest_scope")
	_ = db.Drop(ctx)
	defer db.Drop(ctx)
	_, err = db.Collection("p").InsertMany(ctx, []any{
		bson.D{{Key: "a", Value: 1}, {Key: "tag", Value: "x"}},
		bson.D{{Key: "a", Value: 2}, {Key: "tag", Value: "y"}},
		bson.D{{Key: "a", Value: 3}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scope string
		count int64
	}{{"all", 3}, {"has", 2}, {"missing", 1}} {
		n, err := c.CountScope(ctx, "sqltest_scope", "p", "tag", tc.scope)
		if err != nil || n != tc.count {
			t.Fatalf("count %s = %d, %v; want %d", tc.scope, n, err, tc.count)
		}
	}
	matched, modified, err := c.SetFieldScope(ctx, "sqltest_scope", "p", "tag", int32(7), "missing")
	if err != nil || matched != 1 || modified != 1 {
		t.Fatalf("missing: %d %d %v", matched, modified, err)
	}
	n, _ := db.Collection("p").CountDocuments(ctx, bson.D{{Key: "tag", Value: int32(7)}})
	if n != 1 {
		t.Fatalf("%d documents hold 7, want 1", n)
	}
	if _, _, err := c.SetFieldScope(ctx, "sqltest_scope", "p", "_id", 1, "all"); err == nil {
		t.Fatal("_id must be rejected")
	}
	if _, _, err := c.SetFieldScope(ctx, "sqltest_scope", "p", "tag", 1, "bogus"); err == nil {
		t.Fatal("unknown scope must be rejected")
	}
}
