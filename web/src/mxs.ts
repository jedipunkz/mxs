// Port of ../../main.go: looks up Minecraft player IDs (Bedrock XUID, Java UUID, Floodgate UUID).

export type Line = [label: string, value: string];
type Fetch = (url: string) => Promise<Response>;

// Mojang paths are proxied same-origin (vercel.json / astro.config.mjs); GeyserMC and PlayerDB allow CORS.
const MOJANG_API = "/mojang/api";
const MOJANG_SESSION = "/mojang/session";
const GEYSER = "https://api.geysermc.org/v2/xbox";
const PLAYERDB = "https://playerdb.co/api/player/xbox";
const UINT64_MAX = 2n ** 64n - 1n;
const ZERO16 = "0".repeat(16);

export async function run(cmd: string, arg: string, get: Fetch = fetch): Promise<Line[]> {
  switch (cmd) {
    case "bedrock":
      return bedrockInfo(arg, await bedrockXUID(arg, get));
    case "java":
      return javaProfile(`${MOJANG_API}/users/profiles/minecraft/${encodeURIComponent(arg)}`, `java player ${q(arg)}`, get);
    case "reverse": {
      const h = javaUUID(arg);
      if (h) return javaProfile(`${MOJANG_SESSION}/session/minecraft/profile/${h}`, `java uuid ${arg}`, get);
      const xuid = parseXUID(arg);
      return bedrockInfo(await bedrockGamertag(xuid, get), xuid);
    }
    default:
      throw new Error(`unknown command ${q(cmd)}`);
  }
}

// javaUUID returns the undashed hex of s if s is a UUID that is not a Floodgate UUID.
export function javaUUID(s: string): string | undefined {
  const h = s.replaceAll("-", "").toLowerCase();
  return /^[0-9a-f]{32}$/.test(h) && !h.startsWith(ZERO16) ? h : undefined;
}

function bedrockInfo(gamertag: string, xuid: bigint): Line[] {
  return [
    ["Gamertag", gamertag],
    ["XUID(DEC)", xuid.toString()],
    ["XUID(HEX)", xuid.toString(16)],
    ["Floodgate UUID", floodgateUUID(xuid)],
  ];
}

// parseXUID accepts a decimal XUID, a hex XUID, or a Floodgate UUID.
// ponytail: digits-only input is read as decimal; a digits-only hex XUID needs the 0x prefix.
export function parseXUID(s: string): bigint {
  if (s.includes("-") || s.length === 32) return parseFloodgateUUID(s);
  const lower = s.toLowerCase();
  const prefixed = lower.startsWith("0x");
  if (!prefixed && /^\d+$/.test(s) && BigInt(s) <= UINT64_MAX) return BigInt(s);
  const h = prefixed ? lower.slice(2) : lower;
  if (!/^[0-9a-f]{1,16}$/.test(h)) throw new Error(`invalid xuid ${q(s)}`);
  return BigInt("0x" + h);
}

// bedrockXUID asks the GeyserMC Global API, which only knows players who have joined a Geyser server,
// and falls back to PlayerDB, which queries Xbox Live, for the rest.
async function bedrockXUID(gamertag: string, get: Fetch): Promise<bigint> {
  const what = `bedrock player ${q(gamertag)}`;
  let body: string;
  try {
    body = await getText(`${GEYSER}/xuid/${encodeURIComponent(gamertag)}`, what, get);
  } catch (e) {
    if ((e as HTTPError).status !== 503) throw e;
    return (await playerDB(gamertag, what, get)).xuid;
  }
  // Read the digits instead of JSON.parse: a JS number loses XUID precision above 2^53.
  const m = body.match(/"xuid"\s*:\s*(\d+)/);
  if (!m || BigInt(m[1]) === 0n) throw new Error(`${what} not found`);
  return BigInt(m[1]);
}

async function bedrockGamertag(xuid: bigint, get: Fetch): Promise<string> {
  const what = `bedrock xuid ${xuid}`;
  let body: string;
  try {
    body = await getText(`${GEYSER}/gamertag/${xuid}`, what, get);
  } catch (e) {
    if ((e as HTTPError).status !== 503) throw e;
    return (await playerDB(xuid.toString(), what, get)).gamertag;
  }
  const gamertag = body && JSON.parse(body).gamertag;
  if (!gamertag) throw new Error(`${what} not found`);
  return gamertag;
}

// playerDB looks up an Xbox account by gamertag or XUID. Gamertags start with a letter, so the two never collide.
// The XUID is a JSON string, so JSON.parse keeps its precision.
async function playerDB(id: string, what: string, get: Fetch): Promise<{ gamertag: string; xuid: bigint }> {
  // A 429 carries "Xbox Live API rate limit exceeded." in the message.
  const body = await getText(`${PLAYERDB}/${encodeURIComponent(id)}`, `${what}: playerdb`, get);
  const p = body ? JSON.parse(body).data?.player : undefined;
  if (!/^\d{1,20}$/.test(p?.id ?? "") || BigInt(p.id) === 0n || BigInt(p.id) > UINT64_MAX || !p.username) {
    throw new Error(`${what} not found`);
  }
  return { gamertag: p.username, xuid: BigInt(p.id) };
}

// javaProfile fetches a Mojang profile; both endpoints return {"id", "name"}.
async function javaProfile(url: string, what: string, get: Fetch): Promise<Line[]> {
  const body = await getText(url, what, get);
  const res = body ? JSON.parse(body) : {};
  if (res.id?.length !== 32 || !res.name) throw new Error(`${what} not found`);
  return [
    ["Name", res.name],
    ["UUID", dashed(res.id)],
  ];
}

// floodgateUUID matches Floodgate's `new UUID(0, xuid)`.
export function floodgateUUID(xuid: bigint): string {
  return dashed(ZERO16 + xuid.toString(16).padStart(16, "0"));
}

// parseFloodgateUUID is the inverse of floodgateUUID.
export function parseFloodgateUUID(uuid: string): bigint {
  const h = uuid.replaceAll("-", "");
  if (!/^0{16}[0-9a-fA-F]{16}$/.test(h)) throw new Error(`invalid floodgate uuid ${q(uuid)}`);
  return BigInt("0x" + h.slice(16));
}

function dashed(h: string): string {
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20, 32)}`;
}

const q = (s: string) => JSON.stringify(s);

// Plain field instead of a parameter property: `node --test` only strips erasable TypeScript syntax.
class HTTPError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.status = status;
  }
}

// getText returns the body of a 200 response, or "" for Mojang's not-found 204/404; callers detect the empty value.
async function getText(url: string, what: string, get: Fetch): Promise<string> {
  let resp: Response;
  try {
    resp = await get(url);
  } catch (e) {
    throw new Error(`${what}: ${(e as Error).message}`);
  }
  if (resp.status === 204 || resp.status === 404) return "";
  const body = await resp.text();
  if (resp.status !== 200) {
    // GeyserMC and PlayerDB use "message" (GeyserMC: 503 when the player is not cached), Mojang uses "errorMessage".
    let e: { message?: string; errorMessage?: string } = {};
    try {
      e = JSON.parse(body);
    } catch {} // best effort: the status code alone is still reported
    throw new HTTPError(`${what}: HTTP ${resp.status} ${e.message ?? ""}${e.errorMessage ?? ""}`.trimEnd(), resp.status);
  }
  return body;
}
