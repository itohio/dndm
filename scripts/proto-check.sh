#!/bin/sh
# proto-check: what CI runs for the protos (make proto-check). For each buf module:
#   1. buf lint;
#   2. remove the module's tracked generated files (only those);
#   3. regenerate;
#   4. git status --porcelain on the generated paths must print nothing (this
#      catches untracked and deleted files, which git diff misses).
# Also: every .proto is in a buf module, and every buf module is listed here.
# A hand edit to a generated file that is not committed yet is caught too: each
# file is hashed before it is removed and compared with its regenerated twin.
# buf and protoc-gen-go are the Go tools pinned in tools/ (go.mod): no @latest.
set -eu

# module directory (holds buf.yaml and buf.gen.yaml) : directory its Go code is generated into
MODULES=". : types
examples/embedded/proto : examples/embedded/types"

ROOT=$(git rev-parse --show-toplevel)
cd "$ROOT"
BUF="go tool -modfile=$ROOT/tools/buf/go.mod buf"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
fail=0
bad() { echo "proto-check: $*" >&2; fail=1; }

# every buf.yaml is a listed module
git ls-files -co --exclude-standard -- 'buf.yaml' '*/buf.yaml' | sed 's|/\{0,1\}buf.yaml$||; s|^$|.|' | sort >"$TMP/yaml"
echo "$MODULES" | sed 's| *:.*||' | sort >"$TMP/listed"
if ! diff "$TMP/listed" "$TMP/yaml" >"$TMP/d"; then
	bad "buf modules found by git and modules listed in scripts/proto-check.sh differ:"
	cat "$TMP/d" >&2
fi

# every .proto is in a listed module
git ls-files -co --exclude-standard -- '*.proto' | sort >"$TMP/protos"
: >"$TMP/inmod"
echo "$MODULES" | while IFS=: read -r dir gen; do
	dir=$(echo "$dir" | tr -d ' ')
	(cd "$dir" && $BUF ls-files) | sed "s|^|$dir/|; s|^\./||" >>"$TMP/inmod"
done
sort -o "$TMP/inmod" "$TMP/inmod"
if ! diff "$TMP/protos" "$TMP/inmod" >"$TMP/d"; then
	bad ".proto files (git, left) and files in the buf modules (right) differ:"
	cat "$TMP/d" >&2
fi

echo "$MODULES" | while IFS=: read -r dir gen; do
	dir=$(echo "$dir" | tr -d ' ')
	gen=$(echo "$gen" | tr -d ' ')
	echo "proto-check: module $dir (generated into $gen)"
	(cd "$dir" && $BUF lint --error-format=msvs) || { echo "proto-check: $dir: buf lint failed" >&2; exit 1; }
	git ls-files -z -- "$gen/*.pb.go" >"$TMP/gen0"
	xargs -0 shasum -a 256 <"$TMP/gen0" >"$TMP/before" 2>/dev/null || true
	xargs -0 rm -f <"$TMP/gen0"
	(cd "$dir" && $BUF generate) || { echo "proto-check: $dir: buf generate failed" >&2; exit 1; }
	: >"$TMP/after"
	tr '\0' '\n' <"$TMP/gen0" | while read -r f; do [ -f "$f" ] && shasum -a 256 "$f" >>"$TMP/after"; done || true
	if ! diff "$TMP/before" "$TMP/after" >"$TMP/d"; then
		echo "proto-check: $dir: a generated file differs from a fresh regenerate (edited by hand, or stale):" >&2
		sed -n 's/^[<>] [0-9a-f]*  //p' "$TMP/d" | sort -u >&2
		exit 1
	fi
	st=$(git status --porcelain -- "$gen")
	if [ -n "$st" ]; then
		echo "proto-check: $dir: the generated code is not what is committed (not staged, or stale, or new, or deleted):" >&2
		echo "$st" >&2
		exit 1
	fi
done || fail=1

if [ "$fail" -ne 0 ]; then
	echo "proto-check: FAILED (a failed run may have regenerated files in place: see git status, git diff)" >&2
	exit 1
fi
echo "proto-check: ok"
