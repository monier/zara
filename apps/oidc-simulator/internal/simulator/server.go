package simulator

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// CodeLifetime is how long an authorisation code can be redeemed.
const CodeLifetime = 2 * time.Minute

// Identity is a placeholder person the authorisation page offers.
type Identity struct {
	Subject string
	Email   string
}

// Identities are the preset placeholder identities. A test types its own subject and email for an
// identity no other test uses.
var Identities = []Identity{
	{Subject: "sim-sso-user", Email: "sso.user@example.test"},
	{Subject: "sim-sso-other", Email: "sso.other@example.test"},
}

// grant is an issued authorisation code's binding.
type grant struct {
	ClientID      string
	RedirectURI   string
	Nonce         string
	CodeChallenge string
	Subject       string
	Email         string
	Behaviour     Behaviour
	Expires       time.Time
}

// Server is the simulator's HTTP surface. Codes live in memory: the simulator is one dev-only
// process, and a code is redeemed within seconds.
type Server struct {
	cfg    Config
	signer *signer
	now    func() time.Time

	mu    sync.Mutex
	codes map[string]grant
}

// New returns a simulator with a fresh signing key.
func New(cfg Config) (*Server, error) {
	s, err := newSigner()
	if err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, signer: s, now: time.Now, codes: map[string]grant{}}, nil
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /.well-known/openid-configuration", s.discovery)
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.signer.jwks())
	})
	mux.HandleFunc("GET /authorize", s.authorizePage)
	mux.HandleFunc("POST /authorize", s.authorize)
	mux.HandleFunc("POST /token", s.token)
	return headers(mux)
}

// headers marks every answer as not cacheable and keeps the page out of frames and indexes.
func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action *; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                s.cfg.Issuer,
		"authorization_endpoint":                s.cfg.BrowserURL + "/authorize",
		"token_endpoint":                        s.cfg.Issuer + "/token",
		"jwks_uri":                              s.cfg.Issuer + "/jwks",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
		"scopes_supported":                      []string{"openid", "email"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post", "none"},
	})
}

// authRequest is the part of an authorisation request the simulator binds to a code.
type authRequest struct {
	ClientID, RedirectURI, State, Nonce, CodeChallenge string
}

var authFields = []string{"client_id", "redirect_uri", "state", "nonce", "code_challenge", "code_challenge_method", "response_type", "scope"}

// readAuthRequest validates the parameters of an authorisation request (query or form).
func (s *Server) readAuthRequest(values url.Values) (authRequest, string) {
	req := authRequest{
		ClientID: values.Get("client_id"), RedirectURI: values.Get("redirect_uri"), State: values.Get("state"),
		Nonce: values.Get("nonce"), CodeChallenge: values.Get("code_challenge"),
	}
	if _, ok := s.cfg.Clients[req.ClientID]; !ok {
		return req, "Unknown client_id."
	}
	redirect, err := url.Parse(req.RedirectURI)
	if err != nil || (redirect.Scheme != "http" && redirect.Scheme != "https") || redirect.Host == "" {
		return req, "redirect_uri must be an absolute http(s) URL."
	}
	if values.Get("response_type") != "code" || !strings.Contains(" "+values.Get("scope")+" ", " openid ") {
		return req, "Only response_type=code with the openid scope is supported."
	}
	if req.State == "" || req.Nonce == "" || req.CodeChallenge == "" || values.Get("code_challenge_method") != "S256" {
		return req, "state, nonce and an S256 code_challenge are required."
	}
	return req, ""
}

var page = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>OIDC simulator</title>
</head>
<body>
<main>
<h1>OIDC simulator</h1>
<p>Development and testing only. Choose who signs in.</p>
<form method="post" action="/authorize">
{{range .Hidden}}<input type="hidden" name="{{.Name}}" value="{{.Value}}">
{{end}}<fieldset>
<legend>Preset identities</legend>
<ul>
{{range .Identities}}<li><button type="submit" name="preset" value="{{.Subject}}">Sign in as {{.Email}}</button></li>
{{end}}</ul>
</fieldset>
<fieldset>
<legend>Another identity</legend>
<p><label for="subject">Subject</label> <input id="subject" name="subject" autocomplete="off"></p>
<p><label for="email">Email</label> <input id="email" name="email" type="email" autocomplete="off"></p>
<p><button type="submit" name="preset" value="">Sign in as this identity</button></p>
</fieldset>
<p><label for="behaviour">Token</label> <select id="behaviour" name="behaviour">
{{range .Behaviours}}<option value="{{.Value}}">{{.Label}}</option>
{{end}}</select></p>
<p><button type="submit" name="cancel" value="1">Cancel</button></p>
</form>
</main>
</body>
</html>
`))

type hidden struct{ Name, Value string }

func (s *Server) authorizePage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if _, problem := s.readAuthRequest(query); problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	var fields []hidden
	for _, name := range authFields {
		fields = append(fields, hidden{Name: name, Value: query.Get(name)})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, map[string]any{"Hidden": fields, "Identities": Identities, "Behaviours": Behaviours})
}

// authorize issues a code for the chosen identity and sends the browser back to the client.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Malformed form.", http.StatusBadRequest)
		return
	}
	req, problem := s.readAuthRequest(r.PostForm)
	if problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	back := func(params url.Values) {
		params.Set("state", req.State)
		target := req.RedirectURI
		if strings.Contains(target, "?") {
			target += "&" + params.Encode()
		} else {
			target += "?" + params.Encode()
		}
		// nosemgrep: go.lang.security.injection.open-redirect.open-redirect -- an identity provider redirects to the client's redirect_uri by design; this dev/e2e-only simulator (never deployed, see _guard-simulator) requires a configured client id and an absolute http(s) URL, and the token endpoint re-checks the same redirect_uri
		http.Redirect(w, r, target, http.StatusFound)
	}
	if r.PostForm.Get("cancel") != "" {
		back(url.Values{"error": {"access_denied"}})
		return
	}
	identity := Identity{Subject: strings.TrimSpace(r.PostForm.Get("subject")), Email: strings.TrimSpace(r.PostForm.Get("email"))}
	if preset := r.PostForm.Get("preset"); preset != "" {
		identity = Identity{}
		for _, candidate := range Identities {
			if candidate.Subject == preset {
				identity = candidate
			}
		}
	}
	if identity.Subject == "" {
		http.Error(w, "Choose an identity: a preset, or a subject.", http.StatusBadRequest)
		return
	}
	behaviour := BehaviourValid
	if value := r.PostForm.Get("behaviour"); value != "" {
		b, ok := knownBehaviour(value)
		if !ok {
			http.Error(w, "Unknown token behaviour.", http.StatusBadRequest)
			return
		}
		behaviour = b
	}
	code := b64(randomBytes(32))
	s.mu.Lock()
	s.dropExpired()
	s.codes[code] = grant{
		ClientID: req.ClientID, RedirectURI: req.RedirectURI, Nonce: req.Nonce, CodeChallenge: req.CodeChallenge,
		Subject: identity.Subject, Email: identity.Email, Behaviour: behaviour, Expires: s.now().Add(CodeLifetime),
	}
	s.mu.Unlock()
	back(url.Values{"code": {code}})
}

func (s *Server) dropExpired() {
	now := s.now()
	for code, g := range s.codes {
		if now.After(g.Expires) {
			delete(s.codes, code)
		}
	}
}

// token redeems a code once: the client authenticates (basic or form secret, or none for a public
// client), the redirect URI matches, and the PKCE verifier hashes to the challenge.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		tokenError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	form := r.PostForm
	if form.Get("grant_type") != "authorization_code" {
		tokenError(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	clientID, secret, basic := r.BasicAuth()
	if basic {
		clientID, _ = url.QueryUnescape(clientID)
		secret, _ = url.QueryUnescape(secret)
	} else {
		clientID, secret = form.Get("client_id"), form.Get("client_secret")
	}
	registered, ok := s.cfg.Clients[clientID]
	if !ok || subtle.ConstantTimeCompare([]byte(registered), []byte(secret)) != 1 {
		tokenError(w, http.StatusUnauthorized, "invalid_client")
		return
	}

	code := form.Get("code")
	s.mu.Lock()
	g, found := s.codes[code]
	delete(s.codes, code)
	s.mu.Unlock()
	verifier := sha256.Sum256([]byte(form.Get("code_verifier")))
	if !found || s.now().After(g.Expires) || g.ClientID != clientID || g.RedirectURI != form.Get("redirect_uri") ||
		subtle.ConstantTimeCompare([]byte(b64(verifier[:])), []byte(g.CodeChallenge)) != 1 {
		tokenError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	idToken, err := s.signer.idToken(s.cfg.Issuer, g, s.now())
	if err != nil {
		tokenError(w, http.StatusInternalServerError, "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": b64(randomBytes(24)),
		"token_type":   "Bearer",
		"expires_in":   300,
		"id_token":     idToken,
	})
}

func tokenError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}
