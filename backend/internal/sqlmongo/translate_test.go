package sqlmongo

import (
	"strings"
	"testing"
)

func js(t *testing.T, v any) string {
	t.Helper()
	return JSON(v)
}

func TestFind(t *testing.T) {
	p, err := Translate("SELECT name, age FROM users WHERE age >= 18 AND (city = 'BKK' OR city LIKE 'Ch%') ORDER BY age DESC, name LIMIT 10 OFFSET 5")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != "find" || p.Collection != "users" || p.Limit != 10 || p.Skip != 5 {
		t.Fatalf("bad plan %+v", p)
	}
	want := `{"$and":[{"age":{"$gte":18}},{"$or":[{"city":"BKK"},{"city":{"$options":"i","$regex":"^Ch"}}]}]}`
	if got := js(t, p.Filter); got != want {
		t.Fatalf("filter\n got %s\nwant %s", got, want)
	}
	if got := js(t, p.Projection); got != `{"_id":0,"age":1,"name":1}` {
		t.Fatalf("projection %s", got)
	}
	if got := js(t, p.Sort); got != `{"age":-1,"name":1}` {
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
	want := `{"$and":[{"address.city":{"$in":["A","B"]}},{"deleted":null},{"total":{"$gte":1,"$lte":9}}]}`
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
	want := `[{"$match":{"total":{"$gt":0}}},{"$group":{"_id":{"status":"$status"},"n":{"$sum":1},"sum_total":{"$sum":"$total"}}},{"$sort":{"n":-1}},{"$limit":3},{"$project":{"_id":0,"n":"$n","status":"$_id.status","sum_total":"$sum_total"}}]`
	if got := js(t, p.Pipeline); got != want {
		t.Fatalf("pipeline\n got %s\nwant %s", got, want)
	}
}

func TestCountAll(t *testing.T) {
	p, err := Translate("SELECT COUNT(*) FROM users")
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"$group":{"_id":null,"count":{"$sum":1}}},{"$project":{"_id":0,"count":"$count"}}]`
	if got := js(t, p.Pipeline); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestRejects(t *testing.T) {
	for _, q := range []string{
		"DELETE FROM users",
		"UPDATE users SET a = 1",
		"UPDATE users SET a = 1 WHERE b = 2 LIMIT 5",
		"INSERT INTO users VALUES (1)",
		"INSERT INTO users (a) VALUES (b + 1)",
		"SELECT * FROM a RIGHT JOIN b ON a.x = b.x",
		"SELECT * FROM a JOIN a ON a.x = a.y",
		"SELECT * FROM a JOIN other.b ON a.x = b.x",
		"SELECT * FROM a, b",
		"SELECT * FROM a UNION SELECT * FROM b",
		"SELECT * FROM a WHERE x IN (SELECT * FROM b)",
		"DELETE FROM a WHERE EXISTS (SELECT 1 FROM b WHERE b.x = a.x)",
		"SELECT * FROM users WHERE _id = ObjectId('nothex')",
		"SELECT name, COUNT(*) FROM users GROUP BY city",
		"SELECT *, COUNT(*) FROM users",
		"SELEKT",
	} {
		if _, err := Translate(q); err == nil {
			t.Errorf("expected error for %q", q)
		}
	}
}

// The UI quotes odd names with backticks and doubles an embedded backtick (MySQL
// rules, as the parser reads them), so the plan addresses the exact collection.
func TestQuotedIdentifiers(t *testing.T) {
	cases := []struct{ sql, collection, filter string }{
		{"SELECT * FROM `audit.logs`", "audit.logs", ``},
		{"SELECT * FROM `odd``name` WHERE `my-field` = 1", "odd`name", `{"my-field":{"$in":[1,"1"]}}`},
	}
	for _, c := range cases {
		p, err := Translate(c.sql)
		if err != nil {
			t.Fatalf("%s: %v", c.sql, err)
		}
		if p.Collection != c.collection {
			t.Fatalf("%s: collection %q, want %q", c.sql, p.Collection, c.collection)
		}
		if c.filter != "" {
			if got := js(t, p.Filter); got != c.filter {
				t.Fatalf("%s: filter %s, want %s", c.sql, got, c.filter)
			}
		}
	}
}

func TestSmartWhere(t *testing.T) {
	cases := []struct{ sql, filter string }{
		// 24-hex strings also match ObjectIds; numbers also match their string form.
		{"SELECT * FROM u WHERE _id = '64b7f0c2a1b2c3d4e5f60718'", `{"_id":{"$in":[{"$oid":"64b7f0c2a1b2c3d4e5f60718"},"64b7f0c2a1b2c3d4e5f60718"]}}`},
		{"SELECT * FROM u WHERE _id = ObjectId('64b7f0c2a1b2c3d4e5f60718')", `{"_id":{"$oid":"64b7f0c2a1b2c3d4e5f60718"}}`},
		{"SELECT * FROM u WHERE age = 18", `{"age":{"$in":[18,"18"]}}`},
		{"SELECT * FROM u WHERE code = '42'", `{"code":{"$in":["42",42]}}`},
		{"SELECT * FROM u WHERE name = 'Ann'", `{"name":"Ann"}`},
		{"SELECT * FROM u WHERE name != 'Ann'", `{"name":{"$ne":"Ann"}}`},
		{"SELECT * FROM u WHERE age != 3", `{"age":{"$nin":[3,"3"]}}`},
		{"SELECT * FROM u WHERE age > 18", `{"age":{"$gt":18}}`},
		{"SELECT * FROM u WHERE 18 < age", `{"age":{"$gt":18}}`},
		{"SELECT * FROM u WHERE active", `{"active":true}`},
		{"SELECT * FROM u WHERE active = TRUE", `{"active":true}`},
		// Date-looking strings are tried as Dates and as strings.
		{"SELECT * FROM u WHERE created >= '2024-01-01'", `{"$or":[{"created":{"$gte":{"$date":"2024-01-01T00:00:00.000Z"}}},{"created":{"$gte":"2024-01-01"}}]}`},
		{"SELECT * FROM u WHERE created < ISODate('2024-01-01T07:00:00+07:00')", `{"created":{"$lt":{"$date":"2024-01-01T00:00:00.000Z"}}}`},
		{"SELECT * FROM u WHERE created >= DATE '2024-03-01'", `{"created":{"$gte":{"$date":"2024-03-01T00:00:00.000Z"}}}`},
		{"SELECT * FROM u WHERE created BETWEEN '2024-01-01' AND '2024-02-01'", `{"$or":[{"created":{"$gte":{"$date":"2024-01-01T00:00:00.000Z"},"$lte":{"$date":"2024-02-01T00:00:00.000Z"}}},{"created":{"$gte":"2024-01-01","$lte":"2024-02-01"}}]}`},
		// x = NULL means IS NULL.
		{"SELECT * FROM u WHERE deleted = NULL", `{"deleted":null}`},
		{"SELECT * FROM u WHERE deleted IS NOT NULL", `{"deleted":{"$ne":null}}`},
		// LIKE is case-insensitive and anchored only where the pattern is.
		{"SELECT * FROM u WHERE name LIKE '%son'", `{"name":{"$options":"i","$regex":"son$"}}`},
		{"SELECT * FROM u WHERE name ILIKE '%a.b%'", `{"name":{"$options":"i","$regex":"a\\.b"}}`},
		{"SELECT * FROM u WHERE name LIKE '50\\\\%'", `{"name":{"$options":"i","$regex":"^50%$"}}`},
		{"SELECT * FROM u WHERE name NOT LIKE 'x_'", `{"name":{"$not":{"$options":"i","$regex":"^x.$"}}}`},
		{"SELECT * FROM u WHERE name REGEXP '^A[0-9]+'", `{"name":{"$regex":"^A[0-9]+"}}`},
		// Table alias and collection name prefixes are dropped.
		{"SELECT * FROM users u WHERE u.address.city = 'BKK'", `{"address.city":"BKK"}`},
		{"SELECT * FROM users WHERE users.age > 1", `{"age":{"$gt":1}}`},
		{"SELECT * FROM u WHERE a = 1 AND (b = 'x' OR c = 'y') AND d = 'z'", `{"$and":[{"a":{"$in":[1,"1"]}},{"$or":[{"b":"x"},{"c":"y"}]},{"d":"z"}]}`},
		{"SELECT * FROM u WHERE NOT (a > 1)", `{"$nor":[{"a":{"$gt":1}}]}`},
		{"SELECT * FROM u WHERE status IN ('a', 1)", `{"status":{"$in":["a",1,"1"]}}`},
		// Anything else becomes $expr.
		{"SELECT * FROM u WHERE age + 1 > 3", `{"$expr":{"$gt":[{"$add":["$age",1]},3]}}`},
		{"SELECT * FROM u WHERE price > cost", `{"$expr":{"$gt":["$price","$cost"]}}`},
		{"SELECT * FROM u WHERE LOWER(email) = 'a@b.c'", `{"$expr":{"$eq":[{"$toLower":"$email"},"a@b.c"]}}`},
		{"SELECT * FROM u WHERE YEAR(created) = 2024", `{"$expr":{"$eq":[{"$year":"$created"},2024]}}`},
		{"SELECT * FROM u WHERE SIZE(tags) > 2", `{"$expr":{"$gt":[{"$size":{"$ifNull":["$tags",[]]}},2]}}`},
		{"SELECT * FROM u WHERE id = UUID('0f8fad5b-d9cb-469f-a165-70867728950e')", `{"id":{"$binary":{"base64":"D4+tW9nLRp+hZXCGdyiVDg==","subType":"04"}}}`},
	}
	for _, c := range cases {
		p, err := Translate(c.sql)
		if err != nil {
			t.Errorf("%s: %v", c.sql, err)
			continue
		}
		if got := js(t, p.Filter); got != c.filter {
			t.Errorf("%s\n got %s\nwant %s", c.sql, got, c.filter)
		}
	}
}

func TestComputedSelect(t *testing.T) {
	p, err := Translate("SELECT name, price * qty AS total FROM orders WHERE qty > 0 ORDER BY total DESC LIMIT 5")
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"$match":{"qty":{"$gt":0}}},{"$set":{"__c1":{"$multiply":["$price","$qty"]}}},{"$sort":{"__c1":-1}},{"$limit":5},{"$project":{"_id":0,"name":1,"total":"$__c1"}}]`
	if p.Kind != "aggregate" || js(t, p.Pipeline) != want {
		t.Fatalf("pipeline\n got %s\nwant %s", js(t, p.Pipeline), want)
	}
	p, err = Translate("SELECT name AS n, _id FROM users ORDER BY n")
	if err != nil {
		t.Fatal(err)
	}
	if got := js(t, p.Projection); got != `{"_id":1,"n":"$name"}` || js(t, p.Sort) != `{"name":1}` {
		t.Fatalf("alias projection %s sort %s", got, js(t, p.Sort))
	}
}

func TestGroupFeatures(t *testing.T) {
	cases := []struct{ sql, pipeline string }{
		{"SELECT DISTINCT city FROM users", `[{"$group":{"_id":{"city":"$city"}}},{"$project":{"_id":0,"city":"$_id.city"}}]`},
		{"SELECT city, COUNT(*) AS n FROM users GROUP BY city HAVING n > 1 ORDER BY 2 DESC",
			`[{"$group":{"_id":{"city":"$city"},"n":{"$sum":1}}},{"$match":{"$expr":{"$gt":["$n",1]}}},{"$sort":{"n":-1}},{"$project":{"_id":0,"city":"$_id.city","n":"$n"}}]`},
		{"SELECT COUNT(DISTINCT city) AS c FROM users",
			`[{"$group":{"_id":null,"c":{"$addToSet":"$city"}}},{"$project":{"_id":0,"c":{"$size":{"$filter":{"cond":{"$ne":["$$this",null]},"input":"$c"}}}}}]`},
		{"SELECT YEAR(created) AS y, SUM(price * qty) AS revenue FROM orders GROUP BY y",
			`[{"$group":{"_id":{"k0":{"$year":"$created"}},"revenue":{"$sum":{"$multiply":["$price","$qty"]}}}},{"$project":{"_id":0,"revenue":"$revenue","y":"$_id.k0"}}]`},
		{"SELECT status, COUNT(*) FROM orders GROUP BY status HAVING COUNT(*) >= 2",
			`[{"$group":{"_id":{"status":"$status"},"count":{"$sum":1}}},{"$match":{"$expr":{"$gte":["$count",2]}}},{"$project":{"_id":0,"count":"$count","status":"$_id.status"}}]`},
	}
	for _, c := range cases {
		p, err := Translate(c.sql)
		if err != nil {
			t.Errorf("%s: %v", c.sql, err)
			continue
		}
		if got := js(t, p.Pipeline); got != c.pipeline {
			t.Errorf("%s\n got %s\nwant %s", c.sql, got, c.pipeline)
		}
	}
}

func TestWrites(t *testing.T) {
	cases := []struct{ sql, want string }{
		{"INSERT INTO users (name, age, `address.city`, _id) VALUES ('Ann', 30, 'BKK', ObjectId('64b7f0c2a1b2c3d4e5f60718')), ('Bo', NULL, 'CNX', ObjectId('64b7f0c2a1b2c3d4e5f60719'))",
			`{"collection":"users","kind":"insert","documents":[{"name":"Ann","age":30,"address":{"city":"BKK"},"_id":{"$oid":"64b7f0c2a1b2c3d4e5f60718"}},{"name":"Bo","age":null,"address":{"city":"CNX"},"_id":{"$oid":"64b7f0c2a1b2c3d4e5f60719"}}]}`},
		{"INSERT INTO t (tags) VALUES (JSON('[\"a\", {\"b\": 1}]'))",
			`{"collection":"t","kind":"insert","documents":[{"tags":["a",{"b":1}]}]}`},
		{"UPDATE users SET status = 'active', score = NULL WHERE _id = ObjectId('64b7f0c2a1b2c3d4e5f60718')",
			`{"collection":"users","kind":"update","filter":{"_id":{"$oid":"64b7f0c2a1b2c3d4e5f60718"}},"update":{"$set":{"score":null,"status":"active"}},"multi":true}`},
		{"UPDATE users u SET u.visits = u.visits + 1 WHERE u.name = 'Ann' LIMIT 1",
			`{"collection":"users","kind":"update","filter":{"name":"Ann"},"update":[{"$set":{"visits":{"$add":["$visits",1]}}}],"multi":false}`},
		{"DELETE FROM logs WHERE created < '2024-01-01'",
			`{"collection":"logs","kind":"delete","filter":{"$or":[{"created":{"$lt":{"$date":"2024-01-01T00:00:00.000Z"}}},{"created":{"$lt":"2024-01-01"}}]},"multi":true}`},
		{"DELETE FROM logs WHERE 1=1",
			`{"collection":"logs","kind":"delete","filter":{"$expr":{"$eq":[1,1]}},"multi":true}`},
	}
	for _, c := range cases {
		p, err := Translate(c.sql)
		if err != nil {
			t.Errorf("%s: %v", c.sql, err)
			continue
		}
		b, err := p.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if got := string(b); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.sql, got, c.want)
		}
	}
	if _, err := Translate("DELETE FROM users"); err == nil || !strings.Contains(err.Error(), "WHERE 1=1") {
		t.Fatalf("DELETE without WHERE: %v", err)
	}
}

func pipeOf(t *testing.T, sql string) string {
	t.Helper()
	p, err := Translate(sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return js(t, p.Pipeline)
}

func TestJoin(t *testing.T) {
	p, err := Translate("SELECT o.total, c.name FROM orders o JOIN customers c ON c._id = o.customerId WHERE o.total > 10 AND c.country = 'TH' ORDER BY o.total DESC")
	if err != nil {
		t.Fatal(err)
	}
	got := js(t, p.Pipeline)
	for _, want := range []string{
		// base-only WHERE terms run first, before the join
		`[{"$match":{"total":{"$gt":10}}},{"$set":{"__jk0":`,
		`{"$lookup":{"as":"c","foreignField":"_id","from":"customers","localField":"__jk0"}},{"$unset":"__jk0"},{"$unwind":{"path":"$c","preserveNullAndEmptyArrays":false}}`,
		`{"$match":{"c.country":"TH"}},{"$sort":{"total":-1}},{"$project":{"_id":0,"name":"$c.name","total":1}}]`,
		// the key is tried as ObjectId and as string
		`{"$convert":{"input":"$$this","onError":null,"onNull":null,"to":"objectId"}}`,
		`[{"$minKey":1}]`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("join pipeline lacks %s\n got %s", want, got)
		}
	}
	left := pipeOf(t, "SELECT * FROM a LEFT JOIN b ON b.k = a.k AND b.active = 1")
	for _, want := range []string{
		`{"$set":{"b":{"$filter":{"as":"jrow","cond":{"$eq":["$$jrow.active",1]},"input":"$b"}}}}`,
		`{"$unwind":{"path":"$b","preserveNullAndEmptyArrays":true}}`,
	} {
		if !strings.Contains(left, want) {
			t.Errorf("left join lacks %s\n got %s", want, left)
		}
	}
	theta := pipeOf(t, "SELECT * FROM a JOIN b ON b.start <= a.at AND b.end > a.at")
	if !strings.Contains(theta, `{"$lookup":{"as":"b","from":"b","let":{"l0":"$at"},"pipeline":[{"$match":{"$expr":{"$and":[{"$lte":["$start","$$l0"]},{"$gt":["$end","$$l0"]}]}}}]}}`) {
		t.Errorf("non-equi join\n got %s", theta)
	}
	grouped := pipeOf(t, "SELECT c.name, COUNT(*) AS n FROM orders o JOIN customers c ON o.cid = c.id GROUP BY c.name")
	if !strings.Contains(grouped, `{"$group":{"_id":{"c_name":"$c.name"},"n":{"$sum":1}}},{"$project":{"_id":0,"n":"$n","name":"$_id.c_name"}}`) {
		t.Errorf("grouped join\n got %s", grouped)
	}
	stars := pipeOf(t, "SELECT o.*, c.name AS customer FROM orders o JOIN customers c USING (cid)")
	if !strings.HasSuffix(stars, `{"$replaceWith":{"$mergeObjects":["$$ROOT",{"customer":"$c.name"}]}},{"$unset":["c"]}]`) {
		t.Errorf("o.* output\n got %s", stars)
	}
}

func TestSubqueries(t *testing.T) {
	p, err := Translate("SELECT * FROM orders WHERE customerId IN (SELECT _id FROM customers WHERE vip = 1)")
	if err != nil {
		t.Fatal(err)
	}
	if got := js(t, p.Filter); got != `{"customerId":{"$in":{"$subquery":1,"use":"list"}}}` || len(p.Subqueries) != 1 || p.Subqueries[0].Column != "_id" {
		t.Fatalf("uncorrelated IN: %s %d", got, len(p.Subqueries))
	}
	bound := p.Bind([][]any{{"64b7f0c2a1b2c3d4e5f60718", int64(5)}})
	if got := js(t, bound.Filter); got != `{"customerId":{"$in":[{"$oid":"64b7f0c2a1b2c3d4e5f60718"},"64b7f0c2a1b2c3d4e5f60718",5,"5"]}}` {
		t.Fatalf("bound IN: %s", got)
	}
	p, err = Translate("SELECT * FROM products WHERE price > (SELECT AVG(price) FROM products)")
	if err != nil {
		t.Fatal(err)
	}
	if got := js(t, p.Bind([][]any{{12.5}}).Filter); got != `{"price":{"$gt":12.5}}` {
		t.Fatalf("scalar: %s", got)
	}
	got := pipeOf(t, "SELECT c.name FROM customers c WHERE EXISTS (SELECT 1 FROM orders o WHERE o.customerId = c._id AND o.total > 100)")
	if !strings.Contains(got, `{"$lookup":{"as":"__sq0","from":"orders","let":{"o0":"$_id"},"pipeline":[{"$match":{"$and":[{"$expr":{"$in":["$customerId",{"$let":`) ||
		!strings.Contains(got, `"input":{"$cond":[{"$isArray":"$$o0"},"$$o0",["$$o0"]]}`) ||
		!strings.Contains(got, `{"total":{"$gt":100}}]}}`) ||
		!strings.Contains(got, `{"$match":{"$expr":{"$gt":[{"$size":"$__sq0"},0]}}}`) {
		t.Fatalf("EXISTS\n got %s", got)
	}
	got = pipeOf(t, "SELECT name, (SELECT COUNT(*) FROM orders o WHERE o.customerId = c._id) AS orders FROM customers c")
	if !strings.Contains(got, `{"$set":{"__c1":{"$ifNull":[{"$arrayElemAt":["$__sq0.count",0]},0]}}}`) {
		t.Fatalf("scalar correlated\n got %s", got)
	}
	p, err = Translate("DELETE FROM sessions WHERE userId IN (SELECT _id FROM users WHERE banned = TRUE)")
	if err != nil || len(p.Subqueries) != 1 {
		t.Fatalf("delete with subquery: %v", err)
	}
}

func TestTSQL(t *testing.T) {
	cases := []struct{ in, out string }{
		{"SELECT TOP 10 * FROM [order details] WITH (NOLOCK) WHERE [unit price] > 5", "SELECT * FROM `order details`  WHERE `unit price` > 5 limit 10"},
		{"SELECT TOP (5) name FROM users ORDER BY name;", "SELECT name FROM users ORDER BY name limit 5;"},
		{"SELECT * FROM t WHERE x IN (SELECT TOP 3 y FROM u) ORDER BY x", "SELECT * FROM t WHERE x IN (SELECT y FROM u limit 3) ORDER BY x"},
		{"SELECT * FROM t ORDER BY x OFFSET 20 ROWS FETCH NEXT 10 ROWS ONLY", "SELECT * FROM t ORDER BY x limit 20, 10"},
		{"SELECT CONVERT(VARCHAR(10), d, 120), CAST(n AS NVARCHAR(MAX)) FROM t WHERE s = N'ไทย'", "SELECT cast(d as char), CAST(n as char) FROM t WHERE s = 'ไทย'"},
		{"DELETE TOP (1) FROM t WHERE a = 1", "DELETE FROM t WHERE a = 1 limit 1"},
		{"SELECT '[x]', \"TOP 1\" FROM t", "SELECT '[x]', \"TOP 1\" FROM t"},
	}
	for _, c := range cases {
		if got := tsql(brackets(c.in)); got != c.out {
			t.Errorf("%s\n got %s\nwant %s", c.in, got, c.out)
		}
	}
	filters := []struct{ sql, filter string }{
		{"SELECT * FROM t WHERE d >= DATEADD(day, -7, '2024-03-08')", `{"d":{"$gte":{"$date":"2024-03-01T00:00:00.000Z"}}}`},
		{"SELECT * FROM t WHERE ISNULL(nick, name) = 'x'", `{"$expr":{"$eq":[{"$ifNull":["$nick","$name"]},"x"]}}`},
		{"SELECT * FROM t WHERE first + ' ' + last = 'A B'", `{"$expr":{"$eq":[{"$concat":["$first"," ","$last"]},"A B"]}}`},
		{"SELECT * FROM t WHERE DATEDIFF(day, created, closed) < 30", `{"$expr":{"$lt":[{"$subtract":[{"$floor":{"$divide":[{"$toLong":"$closed"},86400000]}},{"$floor":{"$divide":[{"$toLong":"$created"},86400000]}}]},30]}}`},
		{"SELECT * FROM t WHERE code LIKE '[A-C]%'", `{"code":{"$options":"i","$regex":"^[A-C]"}}`},
		{"SELECT * FROM t WHERE LEN(name) > 3", `{"$expr":{"$gt":[{"$strLenCP":"$name"},3]}}`},
	}
	for _, c := range filters {
		p, err := Translate(c.sql)
		if err != nil {
			t.Errorf("%s: %v", c.sql, err)
			continue
		}
		if got := js(t, p.Filter); got != c.filter {
			t.Errorf("%s\n got %s\nwant %s", c.sql, got, c.filter)
		}
	}
	if p, err := Translate("SELECT TOP 5 [Name] FROM dbo.[Users] u"); err != nil || p.Collection != "Users" || p.Limit != 5 || p.Database != "" {
		t.Fatalf("dbo/top: %+v %v", p, err)
	}
}
