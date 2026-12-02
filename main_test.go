package main

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestUUIDFormat(t *testing.T) {
	if got, want := floodgateUUID(2535428654845283), "00000000-0000-0000-0009-01f57c534d63"; got != want {
		t.Errorf("floodgateUUID = %s, want %s", got, want)
	}
	if got, err := parseFloodgateUUID("00000000-0000-0000-0009-01f57c534d63"); err != nil || got != 2535428654845283 {
		t.Errorf("parseFloodgateUUID = %d, %v", got, err)
	}
	if _, err := parseFloodgateUUID("069a79f4-44e9-4726-a5be-fca90e38aaf5"); err == nil {
		t.Error("parseFloodgateUUID accepted a non-floodgate uuid")
	}
	for _, s := range []string{"2535414915229641", "901f2496167c9", "901F2496167C9", "0x901f2496167c9", "00000000-0000-0000-0009-01f2496167c9", "0000000000000000000901f2496167c9"} {
		if got, err := parseXUID(s); err != nil || got != 2535414915229641 {
			t.Errorf("parseXUID(%s) = %d, %v", s, got, err)
		}
	}
	if got, want := bedrockInfo("Dream", 2535414915229641), "Gamertag: Dream\nXUID(DEC): 2535414915229641\nXUID(HEX): 901f2496167c9\nFloodgate UUID: 00000000-0000-0000-0009-01f2496167c9"; got != want {
		t.Errorf("bedrockInfo = %q, want %q", got, want)
	}
	for s, want := range map[string]bool{
		"069a79f4-44e9-4726-a5be-fca90e38aaf5": true,
		"069A79F444E94726A5BEFCA90E38AAF5":     true,
		"00000000-0000-0000-0009-01f2496167c9": false, // floodgate
		"901f2496167c9":                        false, // hex xuid
		"2535414915229641":                     false, // dec xuid
	} {
		if _, got := javaUUID(s); got != want {
			t.Errorf("javaUUID(%s) = %v, want %v", s, got, want)
		}
	}
	if got, want := dashed("069a79f444e94726a5befca90e38aaf5"), "069a79f4-44e9-4726-a5be-fca90e38aaf5"; got != want {
		t.Errorf("dashed = %s, want %s", got, want)
	}
}

func TestColorize(t *testing.T) {
	if got, want := colorize("Name: Notch\nUUID: 069a79f4"), "\x1b[38;2;118;154;79mName:\x1b[0m \x1b[1m\x1b[38;2;158;206;106mNotch\x1b[0m\n\x1b[38;2;140;115;185mUUID:\x1b[0m \x1b[1m\x1b[38;2;187;154;247m069a79f4\x1b[0m"; got != want {
		t.Errorf("colorize = %q, want %q", got, want)
	}
}

// fakeTransport answers each request by "host/path" with "<status> <body>" so lookups run without the network.
type fakeTransport map[string]string

func (f fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if got := req.Header.Get("User-Agent"); got != userAgent {
		return nil, fmt.Errorf("User-Agent = %q", got)
	}
	status, body, _ := strings.Cut(f[req.URL.Host+req.URL.EscapedPath()], " ")
	code, err := strconv.Atoi(status)
	if err != nil {
		code = http.StatusNotFound
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: req}, nil
}

func TestPlayerDBFallback(t *testing.T) {
	notCachedBody := `503 {"message":"Unable to find user in our cache"}`
	player := `200 {"code":"player.found","data":{"player":{"id":"2535400000000001","username":"nonon1581"}}}`
	f := fakeTransport{
		"api.geysermc.org/v2/xbox/xuid/nonon1581":            notCachedBody,
		"api.geysermc.org/v2/xbox/gamertag/2535400000000001": notCachedBody,
		"playerdb.co/api/player/xbox/nonon1581":              player,
		"playerdb.co/api/player/xbox/2535400000000001":       player,
		"api.geysermc.org/v2/xbox/xuid/busy":                 notCachedBody,
		"playerdb.co/api/player/xbox/busy":                   `429 {"message":"Xbox Live API rate limit exceeded.","code":"xbox.rate_limited"}`,
		"api.geysermc.org/v2/xbox/xuid/nobody":               notCachedBody,
	}
	orig := client.Transport
	client.Transport = f
	t.Cleanup(func() { client.Transport = orig })

	want := bedrockInfo("nonon1581", 2535400000000001)
	for _, args := range [][2]string{{"bedrock", "nonon1581"}, {"reverse", "2535400000000001"}} {
		if got, err := run(args[0], args[1]); err != nil || got != want {
			t.Errorf("run(%s, %s) = %q, %v, want %q", args[0], args[1], got, err, want)
		}
	}
	for gamertag, want := range map[string]string{
		"busy":   `bedrock player "busy": playerdb: HTTP 429 Xbox Live API rate limit exceeded.`,
		"nobody": `bedrock player "nobody" not found`, // PlayerDB 404
	} {
		if _, err := run("bedrock", gamertag); err == nil || err.Error() != want {
			t.Errorf("run(bedrock, %s) err = %v, want %s", gamertag, err, want)
		}
	}
}
