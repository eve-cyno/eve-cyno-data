# industry-wasm

The industry engine (package `industry`) compiled to WebAssembly (`GOOS=js GOARCH=wasm`). The EVE-Cyno desktop Industry plugin runs this module in a Worker. `main_js.go` registers the line protocol (`industryHandle`, one JSON request line in and one JSON answer line out), and `bridge.go` maps each line to an engine op. `main_other.go` keeps the package buildable on other targets, and `oracle/` holds the native-versus-WebAssembly equality check.

## Rebuilding the module from this source

Every `industry.wasm` that EVE-Cyno ships is built from this repository with the commands below. The build is byte-reproducible.

The plugin archive's `engine/MANIFEST.json` names every input:

- `dataCommitFull`: the commit of this repository.
- `sdeBuild`: the Static Data Export build that the embedded pack was made from.
- `packSha256`: the sha256 of the unzipped pack JSON.
- `moduleSha256`: the sha256 of `industry.wasm`.

You need:

- Go at the version in `go.mod` or newer. The `GOEXPERIMENT` setting does not change the output.
- The SDE SQLite file of that `sdeBuild`, made with `go run ./cmd/sde`. Its build id is stored in `<file>.build`. `cmd/sde` fetches Fuzzwork's current dump, so a file for an older `sdeBuild` must come from a copy made when that build was current.

From a clean export of the commit:

```sh
git archive --format=tar <dataCommitFull> | tar -x -C <dir>
cd <dir>
go run -trimpath ./cmd/industrypack -sde <sde.sqlite> -out industry/embedded/pack.json.gz
gzip -dc industry/embedded/pack.json.gz | sha256sum            # = packSha256
GOOS=js GOARCH=wasm go build -trimpath -buildvcs=false -tags industrypack -o industry.wasm ./cmd/industry-wasm
sha256sum industry.wasm                                         # = moduleSha256
```

The sha256 of `pack.json.gz` itself is not compared, because gzip output is not part of the contract. Compare the unzipped JSON.

These are the values of the first published module, rebuilt on 2026-12-07 with go1.27.4, both with and without `GOEXPERIMENT=nodwarf5`:

| Input | Value |
|---|---|
| `dataCommitFull` | `65135776a19d778dfa9f47b32650d231ac317d20` |
| `sdeBuild` | `3682781_20261110` |
| `packSha256` | `fdeccb1b8142ff3128db51312728694663b2cc4184084569c42269131caec3ed` |
| `moduleSha256` | `73c13b6baa7e50bcf160082e1c96b1524c8dd7de0ef47870614ed93b0f9cc7cb` (7,829,513 bytes) |

Engine 2.4.0 (`buyQuantity`, `rest`) module, built twice from a clean `git archive` of the commit with go1.27.5 (`GOEXPERIMENT=nodwarf5`) and the SDE build `3682781_20261110`; both builds gave the same sha256. The desktop re-pin copies these values into the plugin's `MANIFEST.json`.

| Input | Value |
|---|---|
| `dataCommitFull` | `22c806dd1c69396d3750e913146597aeb209a13c` |
| `sdeBuild` | `3682781_20261110` |
| `packSha256` | `fdeccb1b8142ff3128db51312728694663b2cc4184084569c42269131caec3ed` |
| `moduleSha256` | `7f554d3e1c601f7b89d1794014878f633a63e3cd46241b4b7293566853e735e0` (7,849,978 bytes) |

Engine 2.5.0 (slot-aware Track slack, `rig_no_structure`, `fact_correction_taken`) module, built twice from a clean `git archive` of the commit with go1.27.5 (`GOEXPERIMENT=nodwarf5`) and the SDE build `3682781_20261110`; both builds gave the same sha256. The desktop re-pin copies these values into the plugin's `MANIFEST.json`.

| Input | Value |
|---|---|
| `dataCommitFull` | `d7c75a2546d64911fd93757c986cb6c1a1f1c963` |
| `sdeBuild` | `3682781_20261110` |
| `packSha256` | `fdeccb1b8142ff3128db51312728694663b2cc4184084569c42269131caec3ed` |
| `moduleSha256` | `25a574f4431c284ecee308faff34e58a9896f15b439f03cf7f1c51e7c558ce07` (7,855,936 bytes) |

| Engine in source | Module built from it |
|---|---|
| 2.4.0 | built from `22c806dd` (above) |
| 2.5.0 | built from `d7c75a25` (above) |
| 2.5.1 | not built yet: the release that ships it builds it and records it above |
| 2.6.0 | not built yet: the release that ships it builds it and records it above |
| 2.6.1 | not built yet: the release that ships it builds it and records it above |

`wasm_exec.js` in the archive is the Go toolchain's `lib/wasm/wasm_exec.js` of the same Go version. MANIFEST.json gives its sha256 as `wasmExecSha256`.

EVE Online and all related materials are the property of Fenris Creations. EVE-Cyno is not affiliated with Fenris Creations.
