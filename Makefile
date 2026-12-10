.PHONY: test build package
DBX_PLUGIN ?= $(shell command -v dbx-plugin 2>/dev/null || echo npx --yes @dbx-app/plugin-cli)

test:
	cd backend && go test ./...

# Integration tests need a MongoDB: MONGO_TEST_URI=mongodb://localhost:27017 make test
build:
	cd backend && go build -o ../bin/dbx-plugin-mongo-sql .

# Emits dist/<id>-<version>-<os>-<arch>.dbxp for installing in DBX.
package: test
	$(DBX_PLUGIN) package . --output-dir dist
