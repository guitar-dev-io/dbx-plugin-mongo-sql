# DBX Mongo SQL

DBX plugin that lets you query and modify MongoDB with SQL. The Go sidecar translates each statement into a
`find`, `aggregate`, `insertMany`, `updateMany`/`updateOne` or `deleteMany`/`deleteOne` call (the translated
query is in the **Query** tab), then runs it with the official driver.

## SELECT

- Columns, `*`, aliases, expressions (`price * qty AS total`, `LOWER(name)`, `CASE WHEN … END`)
- `WHERE` with `= != < <= > >=`, `AND/OR/NOT`, `IN`, `LIKE`/`ILIKE`, `REGEXP`, `IS [NOT] NULL`, `BETWEEN`
- Nested fields (`address.city`); a collection name or alias prefix is dropped (`FROM users u … u.name`)
- `ORDER BY` columns, aliases, positions or expressions; `LIMIT/OFFSET`
- `GROUP BY` (columns, aliases or expressions), `HAVING`, `DISTINCT`,
  `COUNT/SUM/AVG/MIN/MAX`, `COUNT(DISTINCT x)`, aggregates of expressions (`SUM(price * qty)`)
- Unbounded queries are capped at 1000 rows. Not supported: `RIGHT/FULL JOIN`, `UNION`, window functions.

## JOIN

```sql
SELECT o.no, c.name, SUM(i.qty) AS qty
FROM orders o
JOIN customers c ON c._id = o.customerId AND c.active = 1
LEFT JOIN items i ON i.orderNo = o.no
WHERE o.total > 100
GROUP BY o.no, c.name
```

- `JOIN` / `INNER JOIN`, `LEFT [OUTER] JOIN`, `JOIN … USING (col)`, any number of tables.
- Each join is a `$lookup` + `$unwind`. An equality in `ON` becomes `localField`/`foreignField`, so the joined
  collection's index is used; other `ON` conditions filter the matches. Joins without an equality use a
  `$lookup` pipeline (scans the joined collection per row).
- Join keys match across storage types: an `ObjectId` `_id` joins a hex-string `customerId`, `42` joins `"42"`.
  NULL keys never match, as in SQL.
- `WHERE` conditions on the first table alone run before the joins (index friendly); the rest after.
- Qualify joined columns (`c.name`); an unqualified column means the first table. Output columns are named like
  SQL (`c.name` → `name`; duplicates get a suffix). `SELECT *` nests joined rows under their alias, `c.*` spreads
  them.

## Subqueries

- `x IN (SELECT …)`, `NOT IN`, scalar `(SELECT AVG(…) FROM …)`: uncorrelated subqueries run first and their values
  are inlined (up to 100,000 rows), so the outer query still uses indexes. They also work in `UPDATE`/`DELETE`.
- Correlated `EXISTS` / `NOT EXISTS` / `IN` / scalar subqueries (`WHERE o.customerId = c._id`) become a `$lookup`
  with `let` variables; their keys match across types like join keys.

## SQL Server (T-SQL) syntax

`[bracketed names]`, `dbo.` prefixes, `SELECT TOP n`, `OFFSET n ROWS FETCH NEXT m ROWS ONLY`, `UPDATE/DELETE TOP (1)`,
`N'unicode'` strings, `WITH (NOLOCK)` hints (ignored), `'a' + b` string concatenation, `CAST(x AS VARCHAR(50))`,
`CONVERT(type, x)`, `LIKE '[A-C]%'` character classes, and `GETDATE() ISNULL(x, y) IIF LEN CHARINDEX LEFT RIGHT
REPLACE DATEADD DATEDIFF DATEPART DATEFROMPARTS COUNT_BIG`. A constant `DATEADD(day, -7, GETDATE())` is computed up
front so the comparison stays index friendly. Everything targets MongoDB 4.4+.

Not like SQL Server: string comparison is case-sensitive (`LIKE` is not), there is no transaction across
statements, and `DATEADD(month, …)` on the 31st rolls into the next month.

### How WHERE matches Mongo types

Mongo only compares values of the same BSON type, so literals are matched against every type they plausibly
mean. Comparisons on a field with constants stay native operators, so indexes still apply.

| SQL | Matches |
| --- | --- |
| `_id = '64b7f0c2a1b2c3d4e5f60718'` | that ObjectId **or** that string |
| `created >= '2024-01-01'` | Dates on/after 2024-01-01 UTC **or** ISO strings that sort after it |
| `age = 18` / `code = '42'` | the number **or** its string form (equality and `IN` only) |
| `x = NULL` | treated as `x IS NULL` (null or missing) |
| `name LIKE 'an%'` | case-insensitive, as in MySQL; `ILIKE` is the same |

To pin a type, use a constructor: `ObjectId('…')`, `ISODate('…')`, `DATE('2024-01-01')` / `DATE '2024-01-01'`,
`NOW()`, `UUID('…')`, `JSON('{"a": [1, 2]}')`. Anything that is not *field op constant* (functions, arithmetic,
field-to-field comparisons) becomes `{$expr: …}`.

Functions: `LOWER UPPER LENGTH CONCAT SUBSTRING TRIM COALESCE IFNULL NULLIF IF ROUND ABS CEIL FLOOR POWER MOD
YEAR MONTH DAY HOUR MINUTE SECOND DATE SIZE GREATEST LEAST CAST`, plus the T-SQL ones above.

## INSERT, UPDATE, DELETE

```sql
INSERT INTO users (name, age, `address.city`) VALUES ('Ann', 30, 'BKK'), ('Bo', 25, 'CNX');
UPDATE users SET status = 'vip', visits = visits + 1 WHERE _id = '64b7f0c2a1b2c3d4e5f60718';
DELETE FROM sessions WHERE expires < NOW();
```

- Dotted columns in `INSERT` build sub-documents.
- `UPDATE` with only constants uses `{$set}`; `SET` expressions use an update pipeline.
- `UPDATE`/`DELETE` require `WHERE` (write `WHERE 1=1` to touch every document); `LIMIT 1` updates or deletes a
  single document.

## Editing results

Rows from a single-collection `SELECT` (no JOIN, GROUP BY or computed columns) are editable; the sidecar fetches
`_id` even when you did not select it.

- **Double-click a cell** to edit it: Enter or Tab saves, Esc cancels, `null` clears the value. The value keeps the
  field's stored type: `7` typed into an Int64 field is saved as Int64, `2024-03-01 17:00` into a Date field is
  a Date in your local time (or give `Z` / `+07:00`), a hex string into an ObjectId field stays an ObjectId.
- **Document panel**: **Edit** opens the whole document as Extended JSON (⌘S saves; numbers, dates and ids keep
  their stored types, `_id` cannot change), **Duplicate** inserts a copy with a new `_id`, **Delete** asks for a
  second click.
- **Insert** on the result bar adds a document, pre-filled with the result's columns.

Edits run `updateOne` / `replaceOne` / `insertOne` / `deleteOne` by `_id`, immediately.

## Display

The **Display** menu shows dates as local time, ISO (UTC) or relative, and ObjectIds as the id, the id plus its
creation time, or the creation time alone. Hover a date or ObjectId cell for every format; the document panel
shows `ObjectId("…")` / `ISODate("…")` with local-time notes, and copies a value on click.

The connection string is stored as a DBX secret.

    make test     # unit tests; set MONGO_TEST_URI to include the MongoDB integration tests
    make build
    make package  # dist/*.dbxp
