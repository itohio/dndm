# TypeScript and Go read each other's dndm payloads

A small, runnable example: TypeScript code **generated from dndm's own `.proto` files**
(`proto/types/link/link.proto`, `proto/types/p2p/addrbook.proto`) and the Go types generated from the
same files read each other's bytes.

**What it exchanges.** Protobuf payloads (a `types.link.Hello` and a `types.p2p.Addrbook`), not dndm's
framing. A frame's header, length prefixes and links are Go-only; there is no TypeScript dndm client
here. The payload inside a frame is plain protobuf, which is what this proves is readable from
TypeScript.

## What it does

`golden/` holds four checked-in files. Go writes `hello.go.bin` and `addrbook.go.bin` (the test,
`golden_test.go`); TypeScript writes `hello.ts.bin` and `addrbook.ts.bin` (`src/main.ts write`).
Each side then reads the other's files and compares **the decoded fields**, not the bytes, with its
own expected values, printing one line per field. The messages carry a 64-bit integer above 2^53
(a `bigint` in TypeScript), bytes, strings, a repeated nested message, a float, and fields at their
zero value.

Go decodes with `proto.Unmarshal` on the generated type (`types/link.Hello`,
`types/p2p.Addrbook`): dndm's `codec.DecodeMessage` decodes a whole frame (header and message), which
this example does not use.

## Run it

Needs Go and Node (the CI uses Node 26.7.0).

```sh
make ts-example          # npm ci, then the Go test runs both sides, then checks the golden files did not change
```

or by hand:

```sh
cd examples/typescript && npm ci --ignore-scripts
cd ../.. && REQUIRE_TS=1 go test -count=1 -v ./examples/typescript/
```

Without node the test that needs it is skipped; `REQUIRE_TS=1` (set in CI) makes that a failure
instead. `TestGoReadsTheCheckedInTypeScriptFiles` needs no node: it reads the checked-in
`*.ts.bin` files.

## Generating the TypeScript

```sh
cd examples/typescript && npm ci --ignore-scripts && npm run gen
```

`npm run gen` runs, from the repository root, `buf generate` (the Go tool pinned in `tools/buf`) with
`examples/typescript/buf.gen.yaml`, on the two protos above. The output is in `gen/` and is
checked in. `make proto-check` regenerates it and fails when it differs from what is committed, as it
does for the Go code.

## Why protobuf-es

The generator is **protobuf-es**: `@bufbuild/protoc-gen-es` (the plugin) and `@bufbuild/protobuf`
(the runtime). It is maintained by Buf, whose `buf` tool dndm already generates its Go code with,
so it plugs into the same `buf generate`. It generates plain TypeScript types and uses `bigint` for
64-bit integers, so no value is lost. Last release checked: **2.17.0, released 2026-11-05**
(checked on 2026-12-23 with `npm view`).

Pinned exactly in `package.json` and `package-lock.json`: `@bufbuild/protobuf` 2.17.0,
`@bufbuild/protoc-gen-es` 2.17.0, and `tsx` 4.23.16 (runs the `.ts` program). CI pins Node with
`actions/setup-node` and installs with `npm ci`. Nothing is `latest`.
