// Vercel Function: Xbox Live fallback for players the GeyserMC Global API has not cached (../../xbox.go ported).
// GET /api/xbox?gt=<gamertag> | ?xuid=<decimal xuid> -> {"gamertag": "...", "xuid": <number>}, the GeyserMC shape.
// Env: XBOX_CLIENT_ID and XBOX_REFRESH_TOKEN (from `mxs login`, see README). Unset -> 503, like a GeyserMC cache miss.
// Public, unauthenticated endpoint like the page itself: input is validated, upstream calls time out,
// successful answers are CDN-cached, and the README asks for a Vercel WAF rate limit on /api/.

const MS_TOKEN = "https://login.microsoftonline.com/consumers/oauth2/v2.0/token";
const MS_SCOPE = "XboxLive.signin offline_access";
const TIMEOUT_MS = 10_000;
// Xbox gamertags are letters, digits and spaces, plus a "#1234" suffix for modern ones.
const GAMERTAG = /^[\p{L}\p{N} ]{1,16}(#\d{1,4})?$/u;
const XUID = /^\d{1,20}$/;

// Warm instances keep the rotated refresh token and the XSTS header until it expires.
let refreshToken = process.env.XBOX_REFRESH_TOKEN;
let cached: { auth: string; expires: number } | undefined;

export async function GET(request: Request): Promise<Response> {
  const params = new URL(request.url).searchParams;
  const gt = params.get("gt");
  const xuid = params.get("xuid");
  let user: string;
  if (gt !== null && GAMERTAG.test(gt)) user = `gt(${encodeURIComponent(gt)})`;
  else if (xuid !== null && XUID.test(xuid)) user = `xuid(${xuid})`;
  else return json(400, { message: "expected ?gt=<gamertag> or ?xuid=<decimal xuid>" });

  if (!process.env.XBOX_CLIENT_ID || !refreshToken) return json(503, { message: "Xbox Live lookup is not configured" });
  try {
    const p = await profile(user);
    if (!p) return json(404, { message: "not found" }, "public, s-maxage=3600");
    // Write the digits as-is: a JS number loses XUID precision above 2^53.
    return new Response(`{"gamertag":${JSON.stringify(p.gamertag)},"xuid":${p.xuid}}`, {
      headers: { "content-type": "application/json", "cache-control": "public, s-maxage=86400" },
    });
  } catch (e) {
    console.error("xbox lookup:", e); // details stay in the function log
    return json(502, { message: "Xbox Live lookup failed" });
  }
}

async function profile(user: string): Promise<{ gamertag: string; xuid: string } | undefined> {
  const resp = await fetch(`https://profile.xboxlive.com/users/${user}/profile/settings?settings=Gamertag`, {
    headers: { Authorization: await xboxAuth(), "x-xbl-contract-version": "2", Accept: "application/json" },
    signal: AbortSignal.timeout(TIMEOUT_MS),
  });
  if (resp.status === 404) return undefined;
  if (resp.status === 401) cached = undefined; // retry with a fresh token next time
  if (!resp.ok) throw new Error(`profile: HTTP ${resp.status}`);
  const p = (await resp.json()).profileUsers?.[0];
  const gamertag = p?.settings?.find((s: { id: string }) => s.id === "Gamertag")?.value;
  if (!XUID.test(p?.id ?? "") || BigInt(p.id) === 0n || !gamertag) return undefined;
  return { gamertag, xuid: p.id };
}

async function xboxAuth(): Promise<string> {
  if (cached && cached.expires > Date.now() + 60_000) return cached.auth;
  const tok = await post(
    MS_TOKEN,
    new URLSearchParams({ grant_type: "refresh_token", client_id: process.env.XBOX_CLIENT_ID!, refresh_token: refreshToken!, scope: MS_SCOPE }),
  );
  refreshToken = tok.refresh_token ?? refreshToken;
  const user = await post("https://user.auth.xboxlive.com/user/authenticate", {
    Properties: { AuthMethod: "RPS", SiteName: "user.auth.xboxlive.com", RpsTicket: `d=${tok.access_token}` },
    RelyingParty: "http://auth.xboxlive.com",
    TokenType: "JWT",
  });
  const xsts = await post("https://xsts.auth.xboxlive.com/xsts/authorize", {
    Properties: { SandboxId: "RETAIL", UserTokens: [user.Token] },
    RelyingParty: "http://xboxlive.com",
    TokenType: "JWT",
  });
  const uhs = xsts.DisplayClaims?.xui?.[0]?.uhs;
  if (!uhs || !xsts.Token) throw new Error("xsts: empty response");
  cached = { auth: `XBL3.0 x=${uhs};${xsts.Token}`, expires: Date.parse(xsts.NotAfter) || 0 };
  return cached.auth;
}

// post sends a form (URLSearchParams) or JSON body and returns the parsed 200 response.
async function post(url: string, body: URLSearchParams | object): Promise<any> {
  const form = body instanceof URLSearchParams;
  const resp = await fetch(url, {
    method: "POST",
    headers: { "content-type": form ? "application/x-www-form-urlencoded" : "application/json", accept: "application/json" },
    body: form ? body : JSON.stringify(body),
    signal: AbortSignal.timeout(TIMEOUT_MS),
  });
  if (!resp.ok) throw new Error(`${new URL(url).host}: HTTP ${resp.status} ${await resp.text()}`);
  return resp.json();
}

function json(status: number, body: object, cacheControl = "no-store"): Response {
  return new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json", "cache-control": cacheControl } });
}
