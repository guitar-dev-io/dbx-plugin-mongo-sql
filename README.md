# DBX Mongo SQL

DBX plugin that lets you query MongoDB with SQL. SQL `SELECT` is translated in the Go sidecar to a `find` or
`aggregate` pipeline (the translated query is shown under the result), then run with the official driver.

Supported: `SELECT` columns/`*`, `WHERE` (`= != < <= > >=`, `AND/OR/NOT`, `IN`, `LIKE`, `IS [NOT] NULL`, `BETWEEN`),
nested fields (`address.city`), `ORDER BY`, `LIMIT/OFFSET`, `GROUP BY` with `COUNT/SUM/AVG/MIN/MAX`.
Not yet: `JOIN`, subqueries, `DISTINCT`, expressions, writes. Unbounded queries are capped at 1000 rows.

The connection string is stored as a DBX secret. Read-only by design: only `SELECT` is accepted.

    make test     # unit tests; set MONGO_TEST_URI to include the MongoDB integration test
    make build
