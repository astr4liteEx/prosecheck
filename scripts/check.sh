#!/bin/sh
# Everything CI runs, in order: the pinned backends, formatting, vet, then
# the tests (which fail, rather than skip, without a backend).
set -eu
cd "$(dirname "$0")/.."

echo "== fetching backends"
export XDG_DATA_HOME="$PWD/.cache/data"
go run ./cmd/prosecheck setup

echo "== gofmt"
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	echo "not gofmt'd:"; echo "$unformatted"; exit 1
fi

echo "== go vet"
go vet ./...

echo "== go test"
CI=true go test ./...

echo "== packaging"
scripts/test-packaging.sh
