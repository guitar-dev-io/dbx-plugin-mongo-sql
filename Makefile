.PHONY: test build package ui
DBX_PLUGIN ?= $(shell command -v dbx-plugin 2>/dev/null || echo npx --yes @dbx-app/plugin-cli)

test:
	cd backend && go test ./...

# Integration tests need a MongoDB: MONGO_TEST_URI=mongodb://localhost:27017 make test
# ui/src (styles.css + js/*.js + index.html) is bundled into ui/dist/index.html.
ui:
	node ui/build.mjs

build: ui
	cd backend && go build -o ../bin/dbx-plugin-mongo-sql .

# Emits dist/<id>-<version>-<os>-<arch>.dbxp for installing in DBX.
package: ui test
	$(DBX_PLUGIN) package . --output-dir dist
