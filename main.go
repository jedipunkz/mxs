// mxs looks up Minecraft player IDs: Bedrock XUID, Java UUID, Floodgate UUID.
package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const usage = `usage:
  mxs bedrock <gamertag>                                       Bedrock player info
  mxs java <account name>                                      Java player info
  mxs reverse <xuid | hex xuid | java uuid | floodgate uuid>   Bedrock or Java player info
  mxs login                                                    Sign in to Xbox Live for players GeyserMC has not cached`

var client = &http.Client{Timeout: 10 * time.Second}

func main() {
	var out string
	var err error
	switch args := os.Args[1:]; {
	case len(args) == 1 && args[0] == "login":
		out, err = login(os.Getenv("MXS_CLIENT_ID"))
	case len(args) == 2:
		out, err = run(args[0], args[1])
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		prefix := "mxs:"
		if useColor(os.Stderr) {
			prefix = red + prefix + reset
		}
		fmt.Fprintln(os.Stderr, prefix, err)
		os.Exit(1)
	}
	if useColor(os.Stdout) {
		out = colorize(out)
	}
	fmt.Println(out)
}

// Tokyo Night palette as 24-bit truecolor escapes.
const (
	red   = "\x1b[38;2;247;118;142m" // #f7768e
	bold  = "\x1b[1m"
	reset = "\x1b[0m"
)

// labelColors gives each output field its own Tokyo Night color (RGB).
var labelColors = map[string][3]int{
	"Name":           {158, 206, 106}, // green #9ece6a
	"UUID":           {187, 154, 247}, // magenta #bb9af7
	"Gamertag":       {122, 162, 247}, // blue #7aa2f7
	"XUID(DEC)":      {255, 158, 100}, // orange #ff9e64
	"XUID(HEX)":      {224, 175, 104}, // yellow #e0af68
	"Floodgate UUID": {125, 207, 255}, // cyan #7dcfff
}

// fg returns a truecolor foreground escape for c scaled by pct percent.
func fg(c [3]int, pct int) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", c[0]*pct/100, c[1]*pct/100, c[2]*pct/100)
}

// useColor reports whether f is a terminal and color is not disabled via NO_COLOR or TERM=dumb.
func useColor(f *os.File) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// colorize renders each "Label: value" line with the label in a darker shade of its color and the value in bold.
func colorize(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		label, value, ok := strings.Cut(line, ": ")
		if c, known := labelColors[label]; ok && known {
			lines[i] = fg(c, 75) + label + ":" + reset + " " + bold + fg(c, 100) + value + reset
		}
	}
	return strings.Join(lines, "\n")
}

func run(cmd, arg string) (string, error) {
	switch cmd {
	case "bedrock":
		xuid, err := bedrockXUID(arg)
		if err != nil {
			return "", err
		}
		return bedrockInfo(arg, xuid), nil
	case "java":
		return javaProfile("https://api.mojang.com/users/profiles/minecraft/"+url.PathEscape(arg), fmt.Sprintf("java player %q", arg))
	case "reverse":
		if h, ok := javaUUID(arg); ok {
			return javaProfile("https://sessionserver.mojang.com/session/minecraft/profile/"+h, "java uuid "+arg)
		}
		xuid, err := parseXUID(arg)
		if err != nil {
			return "", err
		}
		gamertag, err := bedrockGamertag(xuid)
		if err != nil {
			return "", err
		}
		return bedrockInfo(gamertag, xuid), nil
	default:
		return "", fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}
}

// javaUUID returns the undashed hex of s if s is a UUID that is not a Floodgate UUID.
// A hex XUID is at most 16 digits, so it never reaches 32.
func javaUUID(s string) (string, bool) {
	h := strings.ToLower(strings.ReplaceAll(s, "-", ""))
	if _, err := hex.DecodeString(h); err != nil || len(h) != 32 || strings.HasPrefix(h, strings.Repeat("0", 16)) {
		return "", false
	}
	return h, true
}

func bedrockInfo(gamertag string, xuid uint64) string {
	return fmt.Sprintf("Gamertag: %s\nXUID(DEC): %d\nXUID(HEX): %x\nFloodgate UUID: %s", gamertag, xuid, xuid, floodgateUUID(xuid))
}

// parseXUID accepts a decimal XUID, a hex XUID, or a Floodgate UUID.
// ponytail: digits-only input is read as decimal; a digits-only hex XUID needs the 0x prefix.
func parseXUID(s string) (uint64, error) {
	if strings.Contains(s, "-") || len(s) == 32 {
		return parseFloodgateUUID(s)
	}
	h, prefixed := strings.CutPrefix(strings.ToLower(s), "0x")
	if !prefixed {
		if xuid, err := strconv.ParseUint(s, 10, 64); err == nil {
			return xuid, nil
		}
	}
	xuid, err := strconv.ParseUint(h, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid xuid %q", s)
	}
	return xuid, nil
}

// bedrockXUID asks the GeyserMC Global API, which only knows players who have joined a Geyser server,
// and falls back to Xbox Live for the rest.
func bedrockXUID(gamertag string) (uint64, error) {
	what := fmt.Sprintf("bedrock player %q", gamertag)
	var res struct {
		XUID uint64 `json:"xuid"`
	}
	err := getJSON("https://api.geysermc.org/v2/xbox/xuid/"+url.PathEscape(gamertag), &res)
	if notCached(err) {
		_, xuid, err := xboxFallback("gt("+url.PathEscape(gamertag)+")", what)
		return xuid, err
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	if res.XUID == 0 {
		return 0, fmt.Errorf("%s not found", what)
	}
	return res.XUID, nil
}

func bedrockGamertag(xuid uint64) (string, error) {
	what := fmt.Sprintf("bedrock xuid %d", xuid)
	var res struct {
		Gamertag string `json:"gamertag"`
	}
	err := getJSON("https://api.geysermc.org/v2/xbox/gamertag/"+strconv.FormatUint(xuid, 10), &res)
	if notCached(err) {
		gamertag, _, err := xboxFallback(fmt.Sprintf("xuid(%d)", xuid), what)
		return gamertag, err
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", what, err)
	}
	if res.Gamertag == "" {
		return "", fmt.Errorf("%s not found", what)
	}
	return res.Gamertag, nil
}

// javaProfile fetches a Mojang profile; both endpoints return {"id", "name"}.
func javaProfile(u, what string) (string, error) {
	var res struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := getJSON(u, &res); err != nil {
		return "", fmt.Errorf("%s: %w", what, err)
	}
	if len(res.ID) != 32 || res.Name == "" {
		return "", fmt.Errorf("%s not found", what)
	}
	return fmt.Sprintf("Name: %s\nUUID: %s", res.Name, dashed(res.ID)), nil
}

// floodgateUUID matches Floodgate's `new UUID(0, xuid)`.
func floodgateUUID(xuid uint64) string {
	return dashed(fmt.Sprintf("%016x%016x", 0, xuid))
}

// parseFloodgateUUID is the inverse of floodgateUUID.
func parseFloodgateUUID(uuid string) (uint64, error) {
	h := strings.ReplaceAll(uuid, "-", "")
	if len(h) != 32 || h[:16] != strings.Repeat("0", 16) {
		return 0, fmt.Errorf("invalid floodgate uuid %q", uuid)
	}
	xuid, err := strconv.ParseUint(h[16:], 16, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid floodgate uuid %q", uuid)
	}
	return xuid, nil
}

func dashed(h string) string {
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// httpError is a non-200 response. GeyserMC uses "message" (503 when the player is not cached),
// Mojang "errorMessage", Microsoft OAuth "error", and XSTS "XErr".
type httpError struct {
	Status       int    `json:"-"`
	Message      string `json:"message"`
	ErrorMessage string `json:"errorMessage"`
	Code         string `json:"error"`
	XErr         uint64 `json:"XErr"`
}

func (e *httpError) Error() string {
	parts := []string{fmt.Sprintf("HTTP %d", e.Status)}
	for _, p := range []string{e.Message, e.ErrorMessage, e.Code} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if e.XErr != 0 {
		parts = append(parts, fmt.Sprintf("XErr %d", e.XErr))
	}
	return strings.Join(parts, " ")
}

// notCached reports whether err is GeyserMC's 503 for a player missing from its cache.
func notCached(err error) bool {
	var he *httpError
	return errors.As(err, &he) && he.Status == http.StatusServiceUnavailable
}

func getJSON(u string, v any) error {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	return doJSON(req, v)
}

func postForm(u string, form url.Values, v any) error {
	req, err := http.NewRequest(http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return doJSON(req, v)
}

func postJSON(u string, body, v any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return doJSON(req, v)
}

func doJSON(req *http.Request, v any) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }() // read-only body: close error carries nothing actionable
	// Mojang and Xbox answer not-found with 204/404 and an empty or error body; callers detect the zero value.
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		e := &httpError{Status: resp.StatusCode}
		_ = json.NewDecoder(resp.Body).Decode(e) // best effort: the status code alone is still reported
		return e
	}
	return json.NewDecoder(resp.Body).Decode(v)
}
