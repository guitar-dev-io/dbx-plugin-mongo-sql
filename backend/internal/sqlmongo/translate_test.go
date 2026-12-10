package sqlmongo

import (
	"encoding/json"
	"testing"
)

func js(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFind(t *testing.T) {
	p, err := Translate("SELECT name, age FROM users WHERE age >= 18 AND (city = 'BKK' OR city LIKE 'Ch%') ORDER BY age DESC, name LIMIT 10 OFFSET 5")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != "find" || p.Collection != "users" || p.Limit != 10 || p.Skip != 5 {
		t.Fatalf("bad plan %+v", p)
	}
	want := `{"$and":[{"age":{"$gte":18}},{"$or":[{"city":"BKK"},{"city":{"$regex":"^Ch.*$"}}]}]}`
	if got := js(t, p.Filter); got != want {
		t.Fatalf("filter\n got %s\nwant %s", got, want)
	}
	if got := js(t, p.Projection); got != `{"age":1,"name":1}` {
		t.Fatalf("projection %s", got)
	}
	if got := js(t, p.Sort); got != `[{"age":-1},{"name":1}]` {
		t.Fatalf("sort %s", got)
	}
}

func TestStarAndNested(t *testing.T) {
	p, err := Translate("SELECT * FROM orders WHERE address.city IN ('A','B') AND deleted IS NULL AND total BETWEEN 1 AND 9")
	if err != nil {
		t.Fatal(err)
	}
	if p.Projection != nil {
		t.Fatalf("star should not project")
	}
	want := `{"$and":[{"$and":[{"address.city":{"$in":["A","B"]}},{"deleted":null}]},{"total":{"$gte":1,"$lte":9}}]}`
	if got := js(t, p.Filter); got != want {
		t.Fatalf("filter\n got %s\nwant %s", got, want)
	}
}

func TestGroupBy(t *testing.T) {
	p, err := Translate("SELECT status, COUNT(*) AS n, SUM(total) FROM orders WHERE total > 0 GROUP BY status ORDER BY n DESC LIMIT 3")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != "aggregate" || len(p.Pipeline) != 5 {
		t.Fatalf("bad plan %s", js(t, p))
	}
	want := `[{"$match":{"total":{"$gt":0}}},{"$group":{"_id":{"status":"$status"},"n":{"$sum":1},"sum_total":{"$sum":"$total"}}},{"$project":{"_id":0,"n":1,"status":"$_id.status","sum_total":1}},{"$sort":{"n":-1}},{"$limit":3}]`
	if got := js(t, p.Pipeline); got != want {
		t.Fatalf("pipeline\n got %s\nwant %s", got, want)
	}
}

func TestCountAll(t *testing.T) {
	p, err := Translate("SELECT COUNT(*) FROM users")
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"$group":{"_id":null,"count":{"$sum":1}}},{"$project":{"_id":0,"count":1}}]`
	if got := js(t, p.Pipeline); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestRejects(t *testing.T) {
	for _, q := range []string{
		"DELETE FROM users",
		"SELECT * FROM a JOIN b ON a.x = b.x",
		"SELECT * FROM a, b",
		"SELECT * FROM users WHERE age + 1 > 3",
		"SELEKT",
	} {
		if _, err := Translate(q); err == nil {
			t.Errorf("expected error for %q", q)
		}
	}
}
