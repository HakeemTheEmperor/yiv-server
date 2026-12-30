# YIV server tasks. Loads .env if present so `make run` picks up local config.
ifneq (,$(wildcard .env))
include .env
export
endif

.PHONY: run build tidy

# run starts the API server.
run:
	go run ./cmd/yiv

# build compiles everything to ./bin/yiv.
build:
	go build -o bin/yiv ./cmd/yiv

# tidy syncs go.mod / go.sum.
tidy:
	go mod tidy
