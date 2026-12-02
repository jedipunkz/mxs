package main

import (
	"io"
	"net/http"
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

// fakeTransport answers each request by "METHOD host/path" so the fallback runs without the network.
type fakeTransport map[string]string

func (f fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	key := req.Method + " " + req.URL.Host + req.URL.EscapedPath()
	body, ok := f[key]
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	if strings.HasPrefix(body, "503 ") {
		status, body = http.StatusServiceUnavailable, strings.TrimPrefix(body, "503 ")
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: req}, nil
}

func TestXboxFallback(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	notCachedBody := `503 {"message":"Unable to find user in our cache"}`
	f := fakeTransport{
		"GET api.geysermc.org/v2/xbox/xuid/nonon1581":                            notCachedBody,
		"GET api.geysermc.org/v2/xbox/gamertag/2535400000000001":                 notCachedBody,
		"POST login.microsoftonline.com/consumers/oauth2/v2.0/token":             `{"access_token":"at","refresh_token":"rotated"}`,
		"POST user.auth.xboxlive.com/user/authenticate":                          `{"Token":"ut"}`,
		"POST xsts.auth.xboxlive.com/xsts/authorize":                             `{"Token":"xt","DisplayClaims":{"xui":[{"uhs":"123"}]}}`,
		"GET profile.xboxlive.com/users/gt(nonon1581)/profile/settings":          `{"profileUsers":[{"id":"2535400000000001","settings":[{"id":"Gamertag","value":"nonon1581"}]}]}`,
		"GET profile.xboxlive.com/users/xuid(2535400000000001)/profile/settings": `{"profileUsers":[{"id":"2535400000000001","settings":[{"id":"Gamertag","value":"nonon1581"}]}]}`,
	}
	orig := client.Transport
	client.Transport = f
	t.Cleanup(func() { client.Transport = orig })

	_, err := run("bedrock", "nonon1581")
	if want := `bedrock player "nonon1581" not in GeyserMC cache (they must join a Geyser server first); run ` + "`mxs login`" + ` to look it up via Xbox Live`; err == nil || err.Error() != want {
		t.Fatalf("without session: err = %v, want %s", err, want)
	}

	if _, err := saveSession(&session{ClientID: "cid", RefreshToken: "rt"}); err != nil {
		t.Fatal(err)
	}
	want := bedrockInfo("nonon1581", 2535400000000001)
	for _, args := range [][2]string{{"bedrock", "nonon1581"}, {"reverse", "2535400000000001"}} {
		if got, err := run(args[0], args[1]); err != nil || got != want {
			t.Errorf("run(%s, %s) = %q, %v, want %q", args[0], args[1], got, err, want)
		}
	}
	if s, err := loadSession(); err != nil || s.RefreshToken != "rotated" {
		t.Errorf("session after refresh = %+v, %v, want rotated refresh token", s, err)
	}

	delete(f, "GET profile.xboxlive.com/users/gt(nonon1581)/profile/settings") // 404
	if _, err := run("bedrock", "nonon1581"); err == nil || err.Error() != `bedrock player "nonon1581" not found` {
		t.Errorf("unknown gamertag: err = %v", err)
	}
}
