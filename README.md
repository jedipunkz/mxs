# mxs

A CLI to look up Minecraft player IDs: Bedrock XUID, Java UUID, and Floodgate UUID.

Web version: https://mxs-roan.vercel.app/

## Install

```sh
go install github.com/jedipunkz/mxs@latest
```

Or build from source:

```sh
make build   # produces ./mxs
```

## Usage

```
mxs bedrock <gamertag>                                       Bedrock player info
mxs java <account name>                                      Java player info
mxs reverse <xuid | hex xuid | java uuid | floodgate uuid>   Bedrock or Java player info
mxs login                                                    Sign in to Xbox Live for players GeyserMC has not cached
```

`reverse` detects the ID type: a UUID starting with `00000000-0000-0000-` is a Floodgate UUID, any other UUID is a Java UUID, and anything else is a decimal or hex XUID (a digits-only hex XUID needs the `0x` prefix).

```console
$ mxs bedrock Dream
Gamertag: Dream
XUID(DEC): 2535414915229641
XUID(HEX): 901f2496167c9
Floodgate UUID: 00000000-0000-0000-0009-01f2496167c9
$ mxs reverse 00000000-0000-0000-0009-01f2496167c9
Gamertag: Dream
XUID(DEC): 2535414915229641
XUID(HEX): 901f2496167c9
Floodgate UUID: 00000000-0000-0000-0009-01f2496167c9
$ mxs java Notch
Name: Notch
UUID: 069a79f4-44e9-4726-a5be-fca90e38aaf5
$ mxs reverse 069a79f4-44e9-4726-a5be-fca90e38aaf5
Name: Notch
UUID: 069a79f4-44e9-4726-a5be-fca90e38aaf5
```

## Data sources

| Edition | API |
|---|---|
| Java | [Mojang API](https://api.mojang.com) / session server |
| Bedrock | [GeyserMC Global API](https://api.geysermc.org/v2/docs), then Xbox Live for players GeyserMC has not cached |

## Xbox Live fallback

The GeyserMC Global API only knows players who have joined a Geyser server at least once. For other players, mxs asks the Xbox Live profile API, which needs a signed-in Microsoft account with an Xbox profile.

1. Register an app in [Microsoft Entra ID](https://entra.microsoft.com/) (App registrations): supported account types "Personal Microsoft accounts", and enable "Allow public client flows" under Authentication. No secret is needed.
2. Sign in with the device code flow:

   ```sh
   MXS_CLIENT_ID=<application (client) id> mxs login
   ```

The session (client ID and refresh token) is saved to `<user config dir>/mxs/session.json` (`~/.config/mxs/session.json` on Linux) with mode `0600`. Microsoft rotates the refresh token on every lookup and mxs saves the new one. Delete the file to sign out; run `mxs login` again if the token expires.

Without a session, a cache miss is reported as ``bedrock player "<gamertag>" not in GeyserMC cache (they must join a Geyser server first); run `mxs login` to look it up via Xbox Live``.

### Web version

`web/api/xbox.ts` is a Vercel Function that does the same lookup. It reads two environment variables:

| Variable | Value |
|---|---|
| `XBOX_CLIENT_ID` | the app's client ID from step 1 |
| `XBOX_REFRESH_TOKEN` | `refresh_token` from a dedicated session: `XDG_CONFIG_HOME=$(mktemp -d) MXS_CLIENT_ID=... mxs login`, then copy it from that directory's `mxs/session.json` |

If they are unset, the web version reports the GeyserMC cache miss. The function cannot persist the rotated refresh token, so replace `XBOX_REFRESH_TOKEN` before it expires (Microsoft refresh tokens are valid for up to 90 days). `astro dev` does not serve the function; use `vercel dev` to try it locally.

The endpoint is public like the page. Add a rate limit so it cannot be used to exhaust the Xbox Live account's quota, for example:

```sh
vercel firewall rules add "Rate limit /api/xbox" \
  --condition '{"type":"path","op":"pre","value":"/api/xbox"}' \
  --action rate_limit --rate-limit-window 60 --rate-limit-requests 30 \
  --rate-limit-keys ip --rate-limit-action log --yes
```

Start with `--rate-limit-action log`, check the Firewall dashboard, then switch to `rate_limit` and publish with `vercel firewall publish`.

## Notes

- A Floodgate UUID is derived from the XUID as `new UUID(0, xuid)`, so it always starts with `00000000-0000-0000-`. Players with linked Java accounts appear on Floodgate servers with their Java UUID instead; use `mxs reverse` for those.
- Output is colored with the Tokyo Night palette (each field in its own color, a darker shade for the label and bold for the value, red `mxs:` error prefix; requires a truecolor terminal) only when writing to a terminal. Set `NO_COLOR=1` or `TERM=dumb` to disable it.

## Development

```sh
make test    # go vet + go test
make clean
```

## License

[MIT](LICENSE)
