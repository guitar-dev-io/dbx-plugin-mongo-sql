package mongoexec

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/local/dbx-plugin-mongo-sql/internal/sqlmongo"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEditIntegration(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("MONGO_TEST_URI not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Connect(ctx, uri, "sqltest_edit")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	db := c.Client.Database("sqltest_edit")
	_ = db.Drop(ctx)
	defer db.Drop(ctx)
	id, ref := bson.NewObjectID(), bson.NewObjectID()
	_, err = db.Collection("p").InsertOne(ctx, bson.D{
		{Key: "_id", Value: id}, {Key: "name", Value: "Ann"}, {Key: "big", Value: int64(5)}, {Key: "small", Value: int32(1)},
		{Key: "price", Value: 9.5}, {Key: "at", Value: time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)}, {Key: "ref", Value: ref},
		{Key: "ok", Value: true}, {Key: "sub", Value: bson.D{{Key: "n", Value: int64(1)}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	typeOf := func(path string) bson.Type {
		t.Helper()
		raw, err := db.Collection("p").FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Raw()
		if err != nil {
			t.Fatal(err)
		}
		return raw.Lookup(strings.Split(path, ".")...).Type
	}
	idv, _ := ParseExt(`{"$oid":"` + id.Hex() + `"}`)
	set := func(path, value string) {
		t.Helper()
		v, err := ParseExt(value)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.SetField(ctx, "", "p", idv, path, v, true); err != nil {
			t.Fatalf("set %s=%s: %v", path, value, err)
		}
	}
	set("big", "7")
	set("small", `"42"`)
	set("price", "10")
	set("at", `"2025-01-02T03:04:05Z"`)
	set("ref", `"`+bson.NewObjectID().Hex()+`"`)
	set("ok", `"false"`)
	set("name", "123")
	for path, want := range map[string]bson.Type{"big": bson.TypeInt64, "small": bson.TypeInt32, "price": bson.TypeDouble,
		"at": bson.TypeDateTime, "ref": bson.TypeObjectID, "ok": bson.TypeBoolean, "name": bson.TypeString} {
		if got := typeOf(path); got != want {
			t.Errorf("%s: type %v, want %v", path, got, want)
		}
	}
	if v, _ := ParseExt(`"abc"`); true {
		if _, err := c.SetField(ctx, "", "p", idv, "big", v, true); err == nil {
			t.Error("non-number into a number field should fail")
		}
	}
	// Replace from relaxed JSON (as the UI sends it) keeps Int64 and the date.
	doc, err := c.GetDoc(ctx, "", "p", idv)
	if err != nil {
		t.Fatal(err)
	}
	d, err := ParseExtDoc(`{"_id":{"$oid":"` + id.Hex() + `"},"name":"Bo","big":8,"at":"2026-01-01","sub":{"n":2},"extra":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if doc, err = c.ReplaceDoc(ctx, "", "p", idv, d); err != nil || doc["name"] != "Bo" {
		t.Fatalf("replace: %v %v", doc, err)
	}
	if typeOf("big") != bson.TypeInt64 || typeOf("at") != bson.TypeDateTime || typeOf("sub.n") != bson.TypeInt64 || typeOf("price") != 0 {
		t.Errorf("replace types: big %v at %v sub.n %v price %v", typeOf("big"), typeOf("at"), typeOf("sub.n"), typeOf("price"))
	}
	bad, _ := ParseExtDoc(`{"_id":{"$oid":"` + bson.NewObjectID().Hex() + `"}}`)
	if _, err := c.ReplaceDoc(ctx, "", "p", idv, bad); err == nil {
		t.Error("changing _id should fail")
	}
	// Insert, then delete.
	nd, _ := ParseExtDoc(`{"name":"Cy"}`)
	ins, err := c.InsertDoc(ctx, "", "p", nd)
	if err != nil || ins["_id"] == nil {
		t.Fatalf("insert: %v %v", ins, err)
	}
	insID, _ := ParseExt(`{"$oid":"` + ins["_id"].(map[string]any)["$oid"].(string) + `"}`)
	if err := c.DeleteDoc(ctx, "", "p", insID); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteDoc(ctx, "", "p", insID); err == nil {
		t.Error("second delete should report not found")
	}
	// SELECT name returns ids for editing without showing an _id column.
	p, _ := sqlmongo.Translate("SELECT name FROM p")
	r, err := c.Execute(ctx, "", p)
	if err != nil || len(r.Ids) != 1 || r.Rows[0]["_id"] != nil || len(r.Columns) != 1 {
		t.Fatalf("hidden ids: %+v %v", r, err)
	}
}
