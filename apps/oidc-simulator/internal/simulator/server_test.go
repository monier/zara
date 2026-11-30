package simulator

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*httptest.Server, Config) {
	t.Helper()
	cfg := Config{Port: 8080, Issuer: "http://issuer.test", BrowserURL: "http://browser.test",
		Clients: map[string]string{"confidential": "s3cret", "public": ""}}
	sim, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(sim.Handler())
	t.Cleanup(srv.Close)
	return srv, cfg
}

func noRedirect() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func authForm(clientID, verifier string) url.Values {
	sum := sha256.Sum256([]byte(verifier))
	return url.Values{
		"client_id": {clientID}, "redirect_uri": {"http://app.test/callback"}, "state": {"st"}, "nonce": {"nc"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"response_type": {"code"}, "scope": {"openid email"},
	}
}

func issueCode(t *testing.T, srv *httptest.Server, form url.Values) string {
	t.Helper()
	resp, err := noRedirect().PostForm(srv.URL+"/authorize", form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("authorize answered %d: %s", resp.StatusCode, body)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if loc.Query().Get("state") != "st" {
		t.Fatalf("state not echoed: %s", loc)
	}
	return loc.Query().Get("code")
}

func redeem(t *testing.T, srv *httptest.Server, values url.Values, basic [2]string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/token", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basic[0] != "" {
		req.SetBasicAuth(basic[0], basic[1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp, body
}

func claims(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWS: %s", token)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func TestDiscoveryPointsBrowserAndServerAtTheirOwnURLs(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, err := http.Get(srv.URL + "/.well-known/openid-configuration")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var doc map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&doc)
	if doc["issuer"] != "http://issuer.test" || doc["authorization_endpoint"] != "http://browser.test/authorize" ||
		doc["token_endpoint"] != "http://issuer.test/token" || doc["jwks_uri"] != "http://issuer.test/jwks" {
		t.Fatalf("unexpected discovery: %v", doc)
	}
}

func TestCodeIsRedeemedOnceWithPKCEAndClientSecret(t *testing.T) {
	srv, _ := newTestServer(t)
	form := authForm("confidential", "the-verifier")
	form.Set("subject", "sub-1")
	form.Set("email", "sso.user@example.test")
	code := issueCode(t, srv, form)
	values := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {"http://app.test/callback"}, "code_verifier": {"the-verifier"}}

	resp, body := redeem(t, srv, values, [2]string{"confidential", "s3cret"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token answered %d: %v", resp.StatusCode, body)
	}
	c := claims(t, body["id_token"].(string))
	if c["sub"] != "sub-1" || c["aud"] != "confidential" || c["nonce"] != "nc" || c["iss"] != "http://issuer.test" {
		t.Fatalf("unexpected claims: %v", c)
	}
	if resp, _ := redeem(t, srv, values, [2]string{"confidential", "s3cret"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a second redemption answered %d", resp.StatusCode)
	}
}

func TestTokenRefusesAWrongSecretOrVerifier(t *testing.T) {
	srv, _ := newTestServer(t)
	code := issueCode(t, srv, mergeForm(authForm("confidential", "v1"), "preset", "sim-sso-user"))
	values := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {"http://app.test/callback"}, "code_verifier": {"v1"}}
	if resp, _ := redeem(t, srv, values, [2]string{"confidential", "wrong"}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong secret answered %d", resp.StatusCode)
	}
	code = issueCode(t, srv, mergeForm(authForm("public", "v2"), "preset", "sim-sso-user"))
	values = url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {"http://app.test/callback"}, "code_verifier": {"not-v2"}, "client_id": {"public"}}
	if resp, _ := redeem(t, srv, values, [2]string{}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong verifier answered %d", resp.StatusCode)
	}
}

func TestBehavioursBreakTheTokenOnPurpose(t *testing.T) {
	srv, _ := newTestServer(t)
	for _, tc := range []struct {
		behaviour Behaviour
		check     func(map[string]any) bool
	}{
		{BehaviourWrongNonce, func(c map[string]any) bool { return c["nonce"] != "nc" }},
		{BehaviourWrongAudience, func(c map[string]any) bool { return c["aud"] != "public" }},
		{BehaviourOtherIssuer, func(c map[string]any) bool { return c["iss"] != "http://issuer.test" }},
		{BehaviourExpired, func(c map[string]any) bool { return c["exp"].(float64) < c["iat"].(float64)+7200 }},
	} {
		form := mergeForm(authForm("public", "v"), "preset", "sim-sso-user")
		form.Set("behaviour", string(tc.behaviour))
		code := issueCode(t, srv, form)
		values := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {"http://app.test/callback"}, "code_verifier": {"v"}, "client_id": {"public"}}
		_, body := redeem(t, srv, values, [2]string{})
		if !tc.check(claims(t, body["id_token"].(string))) {
			t.Errorf("%s: token not altered", tc.behaviour)
		}
	}
}

func TestAuthorizePageRefusesUnknownClientsAndMissingPKCE(t *testing.T) {
	srv, _ := newTestServer(t)
	form := authForm("unknown", "v")
	if resp, _ := http.Get(srv.URL + "/authorize?" + form.Encode()); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown client answered %d", resp.StatusCode)
	}
	form = authForm("public", "v")
	form.Del("code_challenge")
	if resp, _ := http.Get(srv.URL + "/authorize?" + form.Encode()); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing challenge answered %d", resp.StatusCode)
	}
	resp, err := http.Get(srv.URL + "/authorize?" + authForm("public", "v").Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "<title>OIDC simulator</title>") {
		t.Fatalf("page answered %d", resp.StatusCode)
	}
}

func TestCancelSendsAccessDenied(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, err := noRedirect().PostForm(srv.URL+"/authorize", mergeForm(authForm("public", "v"), "cancel", "1"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if loc.Query().Get("error") != "access_denied" || loc.Query().Get("state") != "st" {
		t.Fatalf("unexpected redirect %s", loc)
	}
}

func TestLoadConfigReadsClients(t *testing.T) {
	env := map[string]string{"SIMULATOR_ISSUER": "http://oidc-simulator:8080/", "SIMULATOR_CLIENTS": "a:x, b"}
	cfg, err := LoadConfig(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Issuer != "http://oidc-simulator:8080" || cfg.BrowserURL != cfg.Issuer || cfg.Clients["a"] != "x" || cfg.Clients["b"] != "" {
		t.Fatalf("unexpected config %+v", cfg)
	}
}

func mergeForm(v url.Values, key, value string) url.Values {
	v.Set(key, value)
	return v
}
