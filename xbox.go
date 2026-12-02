package main

// Xbox Live fallback for players the GeyserMC Global API has not cached.
// Auth chain: Microsoft OAuth (device code at login, refresh token afterwards) -> Xbox user token -> XSTS token.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const (
	msAuthority = "https://login.microsoftonline.com/consumers/oauth2/v2.0"
	msScope     = "XboxLive.signin offline_access"
)

// session is what `mxs login` stores. Microsoft rotates the refresh token on every use.
type session struct {
	ClientID     string `json:"client_id"`
	RefreshToken string `json:"refresh_token"`
}

type msToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

func sessionPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mxs", "session.json"), nil
}

// loadSession returns nil without error when `mxs login` has not been run.
func loadSession() (*session, error) {
	path, err := sessionPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s session
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &s, nil
}

// saveSession writes the refresh token readable by the owner only.
func saveSession(s *session) (string, error) {
	path, err := sessionPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, b, 0o600)
}

// login runs the OAuth device code flow and stores the resulting session.
func login(clientID string) (string, error) {
	if clientID == "" {
		return "", errors.New("set MXS_CLIENT_ID to the client ID of an Azure app that allows personal Microsoft accounts and public client flows")
	}
	var dc struct {
		DeviceCode string `json:"device_code"`
		Message    string `json:"message"`
		Interval   int    `json:"interval"`
		ExpiresIn  int    `json:"expires_in"`
	}
	if err := postForm(msAuthority+"/devicecode", url.Values{"client_id": {clientID}, "scope": {msScope}}, &dc); err != nil {
		return "", fmt.Errorf("login: %w", err)
	}
	fmt.Fprintln(os.Stderr, dc.Message)
	interval := max(time.Duration(dc.Interval)*time.Second, time.Second)
	for deadline := time.Now().Add(time.Duration(dc.ExpiresIn) * time.Second); time.Now().Before(deadline); {
		time.Sleep(interval)
		var tok msToken
		err := postForm(msAuthority+"/token", url.Values{
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"client_id":   {clientID},
			"device_code": {dc.DeviceCode},
		}, &tok)
		var he *httpError
		if errors.As(err, &he) && he.Code == "authorization_pending" {
			continue
		}
		if errors.As(err, &he) && he.Code == "slow_down" {
			interval += 5 * time.Second
			continue
		}
		if err != nil {
			return "", fmt.Errorf("login: %w", err)
		}
		// Fail now rather than at the first lookup if the account has no Xbox profile.
		if _, err := xstsAuth(tok.AccessToken); err != nil {
			return "", fmt.Errorf("login: xbox live: %w", err)
		}
		path, err := saveSession(&session{ClientID: clientID, RefreshToken: tok.RefreshToken})
		if err != nil {
			return "", fmt.Errorf("login: %w", err)
		}
		return "Logged in to Xbox Live. Session saved to " + path, nil
	}
	return "", errors.New("login: device code expired")
}

// xboxAuth refreshes the stored session and returns an Xbox Live Authorization header.
func xboxAuth(s *session) (string, error) {
	var tok msToken
	err := postForm(msAuthority+"/token", url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {s.ClientID},
		"refresh_token": {s.RefreshToken},
		"scope":         {msScope},
	}, &tok)
	if err != nil {
		return "", fmt.Errorf("refresh session (run `mxs login` again): %w", err)
	}
	if tok.RefreshToken != "" {
		s.RefreshToken = tok.RefreshToken
		if _, err := saveSession(s); err != nil {
			return "", err
		}
	}
	return xstsAuth(tok.AccessToken)
}

// xstsAuth exchanges a Microsoft access token for an Xbox Live Authorization header.
func xstsAuth(accessToken string) (string, error) {
	var user struct {
		Token string `json:"Token"`
	}
	err := postJSON("https://user.auth.xboxlive.com/user/authenticate", map[string]any{
		"Properties":   map[string]any{"AuthMethod": "RPS", "SiteName": "user.auth.xboxlive.com", "RpsTicket": "d=" + accessToken},
		"RelyingParty": "http://auth.xboxlive.com",
		"TokenType":    "JWT",
	}, &user)
	if err != nil {
		return "", fmt.Errorf("user token: %w", err)
	}
	var xsts struct {
		Token         string `json:"Token"`
		DisplayClaims struct {
			Xui []struct {
				Uhs string `json:"uhs"`
			} `json:"xui"`
		} `json:"DisplayClaims"`
	}
	err = postJSON("https://xsts.auth.xboxlive.com/xsts/authorize", map[string]any{
		"Properties":   map[string]any{"SandboxId": "RETAIL", "UserTokens": []string{user.Token}},
		"RelyingParty": "http://xboxlive.com",
		"TokenType":    "JWT",
	}, &xsts)
	if err != nil {
		return "", fmt.Errorf("xsts token: %w", err)
	}
	if len(xsts.DisplayClaims.Xui) == 0 || xsts.Token == "" {
		return "", errors.New("xsts token: empty response")
	}
	return "XBL3.0 x=" + xsts.DisplayClaims.Xui[0].Uhs + ";" + xsts.Token, nil
}

// xboxFallback resolves user ("gt(<escaped gamertag>)" or "xuid(<xuid>)") through the Xbox Live profile API.
func xboxFallback(user, what string) (string, uint64, error) {
	s, err := loadSession()
	if err != nil {
		return "", 0, err
	}
	if s == nil {
		return "", 0, fmt.Errorf("%s not in GeyserMC cache (they must join a Geyser server first); run `mxs login` to look it up via Xbox Live", what)
	}
	auth, err := xboxAuth(s)
	if err != nil {
		return "", 0, fmt.Errorf("%s: xbox live: %w", what, err)
	}
	req, err := http.NewRequest(http.MethodGet, "https://profile.xboxlive.com/users/"+user+"/profile/settings?settings=Gamertag", nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("x-xbl-contract-version", "2")
	req.Header.Set("Accept", "application/json")
	var res struct {
		ProfileUsers []struct {
			ID       string `json:"id"`
			Settings []struct {
				ID    string `json:"id"`
				Value string `json:"value"`
			} `json:"settings"`
		} `json:"profileUsers"`
	}
	if err := doJSON(req, &res); err != nil {
		return "", 0, fmt.Errorf("%s: xbox live: %w", what, err)
	}
	if len(res.ProfileUsers) == 0 {
		return "", 0, fmt.Errorf("%s not found", what)
	}
	p := res.ProfileUsers[0]
	xuid, err := strconv.ParseUint(p.ID, 10, 64)
	if err != nil || xuid == 0 {
		return "", 0, fmt.Errorf("%s not found", what)
	}
	for _, st := range p.Settings {
		if st.ID == "Gamertag" && st.Value != "" {
			return st.Value, xuid, nil
		}
	}
	return "", 0, fmt.Errorf("%s not found", what)
}
