# YIV server tasks. Loads .env if present so `make run` picks up local config.
ifneq (,$(wildcard .env))
include .env
export
endif

DATABASE_URL ?= postgres://yiv:yiv@localhost:5432/yiv?sslmode=disable

.PHONY: run build tidy db db-down seed dev

# run starts the API server (migrations run automatically on boot).
run:
	go run ./cmd/yiv

# build compiles everything to ./bin/yiv.
build:
	go build -o bin/yiv ./cmd/yiv

# tidy syncs go.mod / go.sum.
tidy:
	go mod tidy

# db starts local Postgres (Docker) and waits for it to be ready.
db:
	docker compose up -d --wait db

# db-down stops local Postgres. Add ARGS=-v to also wipe the data volume.
db-down:
	docker compose down $(ARGS)

# seed loads sample development data into the running database.
seed:
	psql "$(DATABASE_URL)" -f scripts/seed.sql

# dev brings up the database, then runs the API in the foreground.
dev: db run
