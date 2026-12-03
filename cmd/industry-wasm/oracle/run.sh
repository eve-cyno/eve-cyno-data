#!/usr/bin/env bash
# Oracle layer 8: every request of testdata/requests.ndjson and testdata/goldens.ndjson must give
# byte-equal responses natively and in WASM. Local gate (Node is not in CI).
# usage: run.sh <scratch dir>   (needs EVE_CORE_SDE_PATH-built pack in industry/embedded/pack.json.gz)
# Run it inside the memory cap and heavy-slot wrapper; it does not wrap itself.
set -euo pipefail

scratch=${1:?usage: run.sh <scratch dir>}
here=$(cd "$(dirname "$0")" && pwd)
mod=$(cd "$here/../../.." && pwd)
mkdir -p "$scratch"

command -v node >/dev/null || { echo "node not found" >&2; exit 2; }
wasm_exec="$(go env GOROOT)/lib/wasm/wasm_exec.js"
[ -f "$wasm_exec" ] || wasm_exec="$(go env GOROOT)/misc/wasm/wasm_exec.js"
[ -f "$wasm_exec" ] || { echo "wasm_exec.js not found under GOROOT" >&2; exit 2; }

cd "$mod"
cat cmd/industry-wasm/testdata/requests.ndjson cmd/industry-wasm/testdata/goldens.ndjson >"$scratch/requests.ndjson"
n=$(grep -c . "$scratch/requests.ndjson")

go build -tags industrypack -o "$scratch/industry-native" ./cmd/industry-wasm
GOOS=js GOARCH=wasm go build -tags industrypack -o "$scratch/industry.wasm" ./cmd/industry-wasm

rm -f "$scratch/native.ndjson" "$scratch/wasm.ndjson"
"$scratch/industry-native" <"$scratch/requests.ndjson" >"$scratch/native.ndjson"
node "$here/oracle.mjs" "$wasm_exec" "$scratch/industry.wasm" "$scratch/requests.ndjson" "$scratch/wasm.ndjson"

nl=$(grep -c . "$scratch/native.ndjson" || true)
wl=$(grep -c . "$scratch/wasm.ndjson" || true)
echo "requests=$n native_lines=$nl wasm_lines=$wl native_sha256=$(sha256sum <"$scratch/native.ndjson" | cut -c1-16) wasm_sha256=$(sha256sum <"$scratch/wasm.ndjson" | cut -c1-16)"
if [ "$nl" -ne "$n" ] || [ "$wl" -ne "$n" ]; then
  echo "FAIL: line count differs from the request count" >&2
  exit 1
fi
if ! cmp "$scratch/native.ndjson" "$scratch/wasm.ndjson"; then
  echo "FAIL: native and WASM responses differ" >&2
  exit 1
fi
echo "OK: $n responses byte-equal, native vs WASM"
