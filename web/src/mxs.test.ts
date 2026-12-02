// Mirrors ../../main_test.go. Run: npm test
import assert from "node:assert/strict";
import { test } from "node:test";
import { floodgateUUID, javaUUID, parseFloodgateUUID, parseXUID, run } from "./mxs.ts";

test("uuid format", () => {
  assert.equal(floodgateUUID(2535428654845283n), "00000000-0000-0000-0009-01f57c534d63");
  assert.equal(parseFloodgateUUID("00000000-0000-0000-0009-01f57c534d63"), 2535428654845283n);
  assert.throws(() => parseFloodgateUUID("069a79f4-44e9-4726-a5be-fca90e38aaf5"));
  for (const s of ["2535414915229641", "901f2496167c9", "901F2496167C9", "0x901f2496167c9", "00000000-0000-0000-0009-01f2496167c9", "0000000000000000000901f2496167c9"]) {
    assert.equal(parseXUID(s), 2535414915229641n, s);
  }
  assert.throws(() => parseXUID("not-an-id"));
  assert.throws(() => parseXUID("18446744073709551616ff")); // > uint64
  for (const [s, want] of [
    ["069a79f4-44e9-4726-a5be-fca90e38aaf5", true],
    ["069A79F444E94726A5BEFCA90E38AAF5", true],
    ["00000000-0000-0000-0009-01f2496167c9", false], // floodgate
    ["901f2496167c9", false], // hex xuid
    ["2535414915229641", false], // dec xuid
  ] as const) {
    assert.equal(javaUUID(s) !== undefined, want, s);
  }
});

const stub = (status: number, body: string) => async () => new Response(status === 204 ? null : body, { status });

test("run", async () => {
  // XUID above 2^53 keeps full precision.
  assert.deepEqual(await run("bedrock", "Big", stub(200, '{"xuid":18446744073709551615}')), [
    ["Gamertag", "Big"],
    ["XUID(DEC)", "18446744073709551615"],
    ["XUID(HEX)", "ffffffffffffffff"],
    ["Floodgate UUID", "00000000-0000-0000-ffff-ffffffffffff"],
  ]);
  assert.deepEqual(await run("reverse", "069a79f4-44e9-4726-a5be-fca90e38aaf5", stub(200, '{"id":"069a79f444e94726a5befca90e38aaf5","name":"Notch"}')), [
    ["Name", "Notch"],
    ["UUID", "069a79f4-44e9-4726-a5be-fca90e38aaf5"],
  ]);
  await assert.rejects(run("java", "nobody", stub(404, "")), { message: 'java player "nobody" not found' });
  await assert.rejects(run("java", "nobody", stub(204, "")), { message: 'java player "nobody" not found' });
});

// route answers by URL so GeyserMC and PlayerDB can be stubbed separately.
const route = (routes: Record<string, [number, string]>) => async (url: string) => {
  const [status, body] = routes[url] ?? [404, ""];
  return new Response(status === 204 ? null : body, { status });
};

test("playerdb fallback", async () => {
  const notCached: [number, string] = [503, '{"message":"Unable to find user in our cache"}'];
  const player: [number, string] = [200, '{"code":"player.found","data":{"player":{"id":"18446744073709551615","username":"nonon1581"}}}'];
  const get = route({
    "https://api.geysermc.org/v2/xbox/xuid/nonon1581": notCached,
    "https://playerdb.co/api/player/xbox/nonon1581": player,
    "https://api.geysermc.org/v2/xbox/gamertag/18446744073709551615": notCached,
    "https://playerdb.co/api/player/xbox/18446744073709551615": player,
    "https://api.geysermc.org/v2/xbox/xuid/busy": notCached,
    "https://playerdb.co/api/player/xbox/busy": [429, '{"message":"Xbox Live API rate limit exceeded.","code":"xbox.rate_limited"}'],
    "https://api.geysermc.org/v2/xbox/xuid/nobody": notCached,
  });
  // XUID above 2^53 keeps full precision.
  const want = [
    ["Gamertag", "nonon1581"],
    ["XUID(DEC)", "18446744073709551615"],
    ["XUID(HEX)", "ffffffffffffffff"],
    ["Floodgate UUID", "00000000-0000-0000-ffff-ffffffffffff"],
  ];
  assert.deepEqual(await run("bedrock", "nonon1581", get), want);
  assert.deepEqual(await run("reverse", "18446744073709551615", get), want);
  await assert.rejects(run("bedrock", "busy", get), { message: 'bedrock player "busy": playerdb: HTTP 429 Xbox Live API rate limit exceeded.' });
  await assert.rejects(run("bedrock", "nobody", get), { message: 'bedrock player "nobody" not found' });
});
