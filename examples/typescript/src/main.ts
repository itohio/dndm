// Writes and reads dndm payloads from TypeScript, generated from dndm's own .proto files
// (gen/, by protoc-gen-es): `tsx src/main.ts write` puts golden/*.ts.bin; `tsx src/main.ts read`
// decodes golden/*.go.bin, written by the Go test, and compares every field with the values
// expected here (the decoded fields, not the bytes). It exits 1, naming each field that differs.
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { HelloSchema, Profile } from "../gen/types/link/link_pb.js";
import { AddrbookEntrySchema, AddrbookSchema } from "../gen/types/p2p/addrbook_pb.js";

const golden = (name: string) => fileURLToPath(new URL(`../golden/${name}`, import.meta.url));

// The values both sides write and expect. The 64-bit integers are above 2^53, so a JavaScript
// number could not hold them: they are bigint.
const hello = create(HelloSchema, {
  version: 2,
  profile: Profile.ZONE_PSK,
  nonce: Uint8Array.from([0xde, 0xad, 0xbe, 0xef, 0x00, 0x01, 0x02, 0x03]),
  maxFrame: 1024,
  maxRoutes: 0, // a field at its zero value: not on the wire, read back as 0
  session: 0xf000000000000001n,
});

const addrbook = create(AddrbookSchema, {
  entries: [
    create(AddrbookEntrySchema, {
      peer: "tcp://10.0.0.7:7000",
      maxAttempts: 5,
      defaultBackoff: 1_000_000_000n,
      maxBackoff: 0xffffffffffffff00n,
      backoffMultiplier: 1.5,
      attempts: 0, // zero value
      failedAttempts: 2,
      lastSuccess: 1_766_000_000_000n,
      backoff: 2_000_000_000n,
      persistent: true,
    }),
    create(AddrbookEntrySchema, { peer: "serial:///dev/ttyACM0" }), // everything else zero
  ],
});

let failed = 0;
function check(what: string, got: unknown, want: unknown) {
  const g = typeof got === "bigint" ? `${got}n` : JSON.stringify(got);
  const w = typeof want === "bigint" ? `${want}n` : JSON.stringify(want);
  const ok = got === want;
  console.log(`${ok ? "ok  " : "FAIL"} ts reads go: ${what} = ${g}${ok ? "" : ` (want ${w})`}`);
  if (!ok) failed++;
}
const bytesHex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");

function read() {
  const h = fromBinary(HelloSchema, readFileSync(golden("hello.go.bin")));
  check("hello.version", h.version, hello.version);
  check("hello.profile", h.profile, hello.profile);
  check("hello.nonce", bytesHex(h.nonce), bytesHex(hello.nonce));
  check("hello.max_frame", h.maxFrame, hello.maxFrame);
  check("hello.max_routes", h.maxRoutes, hello.maxRoutes);
  check("hello.session", h.session, hello.session);

  const a = fromBinary(AddrbookSchema, readFileSync(golden("addrbook.go.bin")));
  check("addrbook.entries.length", a.entries.length, addrbook.entries.length);
  addrbook.entries.forEach((want, i) => {
    const got = a.entries[i];
    if (!got) return;
    const p = `addrbook.entries[${i}]`;
    check(`${p}.peer`, got.peer, want.peer);
    check(`${p}.max_attempts`, got.maxAttempts, want.maxAttempts);
    check(`${p}.default_backoff`, got.defaultBackoff, want.defaultBackoff);
    check(`${p}.max_backoff`, got.maxBackoff, want.maxBackoff);
    check(`${p}.backoff_multiplier`, got.backoffMultiplier, want.backoffMultiplier);
    check(`${p}.attempts`, got.attempts, want.attempts);
    check(`${p}.failed_attempts`, got.failedAttempts, want.failedAttempts);
    check(`${p}.last_success`, got.lastSuccess, want.lastSuccess);
    check(`${p}.backoff`, got.backoff, want.backoff);
    check(`${p}.persistent`, got.persistent, want.persistent);
  });
  if (failed > 0) {
    console.error(`${failed} field(s) differ`);
    process.exit(1);
  }
}

function write() {
  writeFileSync(golden("hello.ts.bin"), toBinary(HelloSchema, hello));
  writeFileSync(golden("addrbook.ts.bin"), toBinary(AddrbookSchema, addrbook));
  console.log("ts wrote golden/hello.ts.bin and golden/addrbook.ts.bin");
}

switch (process.argv[2]) {
  case "write":
    write();
    break;
  case "read":
    read();
    break;
  default:
    console.error("usage: tsx src/main.ts write|read");
    process.exit(2);
}
