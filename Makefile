.PHONY: test build
test:
	cd backend && go test ./...

# Integration tests need a MongoDB: MONGO_TEST_URI=mongodb://localhost:27017 make test
build:
	cd backend && go build -o ../bin/dbx-plugin-mongo-sql .
