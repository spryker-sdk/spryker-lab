# spryker-lab developer Makefile.
#
# `make build`   -> ./lab in the repo root (README quick-start form).
# `make install` -> put `lab` on your $PATH via `go install` (into
#                   $(go env GOPATH)/bin, usually ~/go/bin), so you can run
#                   `lab up` from anywhere instead of `./lab up`.
#
# Caveat for the snapshot/seed pipeline: `lab snapshot build` and
# `lab up --seed` resolve their helper scripts relative to the current
# directory (or $LAB_SCRIPTS_DIR). Run those two from the repo root, or export
# LAB_SCRIPTS_DIR=<repo>/scripts/snapshot. Everyday commands (up, down, exec,
# console, cli, testing, logs, ps, restart, stop, assets, jobs, trust) work
# from anywhere once installed.

BINARY := lab

.PHONY: build install test tidy

build:
	go build -o $(BINARY) ./cmd/lab

install:
	go install ./cmd/lab

test:
	go test ./...

tidy:
	go mod tidy
