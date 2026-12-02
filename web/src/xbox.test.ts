// Tests ../api/xbox.ts. Kept out of api/, where Vercel would deploy it as a function. Run: npm test
import assert from "node:assert/strict";
import { test } from "node:test";

process.env.XBOX_CLIENT_ID = "cid";
process.env.XBOX_REFRESH_TOKEN = "rt";
const { GET } = await import("../api/xbox.ts");

const upstream: Record<string, [number, string]> = {
  "https://login.microsoftonline.com/consumers/oauth2/v2.0/token": [200, '{"access_token":"at","refresh_token":"rotated"}'],
  "https://user.auth.xboxlive.com/user/authenticate": [200, '{"Token":"ut"}'],
  "https://xsts.auth.xboxlive.com/xsts/authorize": [200, '{"Token":"xt","NotAfter":"2999-01-01T00:00:00Z","DisplayClaims":{"xui":[{"uhs":"123"}]}}'],
  "https://profile.xboxlive.com/users/gt(nonon1581)/profile/settings?settings=Gamertag": [
    200,
    '{"profileUsers":[{"id":"18446744073709551615","settings":[{"id":"Gamertag","value":"nonon1581"}]}]}',
  ],
};
const calls: string[] = [];
globalThis.fetch = async (input: string | URL | Request, init?: RequestInit) => {
  const url = String(input);
  calls.push(url);
  if (url.startsWith("https://profile.xboxlive.com/")) assert.equal(new Headers(init?.headers).get("authorization"), "XBL3.0 x=123;xt");
  const [status, body] = upstream[url] ?? [404, ""];
  return new Response(body, { status });
};

const get = (query: string) => GET(new Request(`https://mxs.example/api/xbox?${query}`));

test("xbox lookup", async () => {
  const resp = await get("gt=nonon1581");
  assert.equal(resp.status, 200);
  // XUID above 2^53 keeps full precision.
  assert.equal(await resp.text(), '{"gamertag":"nonon1581","xuid":18446744073709551615}');

  assert.equal((await get("xuid=2535400000000001")).status, 404);
  // The XSTS header is reused until NotAfter: one token round trip for both lookups.
  assert.equal(calls.filter((u) => u.includes("xsts")).length, 1);

  for (const q of ["", "gt=", "gt=a/b", "gt=" + "a".repeat(17), "xuid=12a"]) {
    assert.equal((await get(q)).status, 400, q);
  }
});

test("upstream failure hides details", async () => {
  upstream["https://profile.xboxlive.com/users/gt(broken)/profile/settings?settings=Gamertag"] = [500, "internal detail"];
  const resp = await get("gt=broken");
  assert.equal(resp.status, 502);
  assert.equal(await resp.text(), '{"message":"Xbox Live lookup failed"}');
});
