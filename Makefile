# Thin wrappers around cmd/check, which holds the checks and works without make (go run ./cmd/check).
.PHONY: check check-fast check-network check-all fmt

check:
	go run ./cmd/check

check-fast:
	go run ./cmd/check -fast

check-network:
	go run ./cmd/check -network

check-all:
	go run ./cmd/check -all

fmt:
	gofmt -w .
