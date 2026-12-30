package nauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestOAuthClient(t *testing.T, host string, httpClient *http.Client) *AuthenticationClient {
	t.Helper()
	c, err := NewClient(&AuthenticationClientOptions{
		Host: host, Tenant: "test-tenant", AppId: "app-test-1", AppSecret: "secret-app-test",
		RedirectUri: "https://console.example.test/oauth/callback",
		Timeout:     2 * time.Second, HTTPClient: httpClient,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGetOAuthLoginUrl_ExplicitBaseAndEncoding(t *testing.T) {
	c := newTestOAuthClient(t, "https://api.example.test/api", nil)
	u, err := c.GetOAuthLoginUrl(OAuthAuthorizeURLParams{
		BaseURL: "https://nauth.example.test", RedirectURI: "https://console.example.test/oauth/callback",
		State: "a b+c/d", CodeChallenge: rfc7636Challenge,
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "https" || parsed.Host != "nauth.example.test" || parsed.Path != "/oauth/test-tenant/authorize" {
		t.Fatalf("unexpected scheme/host/path: %s", u)
	}
	q, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		t.Fatal(err)
	}
	if q.Get("client_id") != "app-test-1" || q.Get("redirect_uri") != "https://console.example.test/oauth/callback" ||
		q.Get("response_type") != "code" || q.Get("scope") != "openid profile" ||
		q.Get("state") != "a b+c/d" || q.Get("code_challenge") != rfc7636Challenge || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected query values: %+v", q)
	}
	if _, exists := q["appid"]; exists {
		t.Fatal("legacy wrong param name 'appid' must not appear")
	}
	if !strings.Contains(parsed.RawQuery, "scope=openid+profile") {
		t.Fatalf("expected standard query escape scope=openid+profile, got %s", parsed.RawQuery)
	}
}

func TestGetOAuthLoginUrl_OptionalPKCEAndFallbacks(t *testing.T) {
	// BaseURL empty, Host has /api suffix -> fallback strips trailing /api
	c := newTestOAuthClient(t, "https://nauth.example.test/api", nil)
	u, err := c.GetOAuthLoginUrl(OAuthAuthorizeURLParams{State: "abc", CodeChallenge: rfc7636Challenge})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(u)
	if parsed.Host != "nauth.example.test" || parsed.Path != "/oauth/test-tenant/authorize" {
		t.Fatalf("fallback BaseURL did not strip /api: %s", u)
	}
	q, _ := url.ParseQuery(parsed.RawQuery)
	if q.Get("code_challenge") != rfc7636Challenge || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("expected PKCE params: %+v", q)
	}
	// RedirectURI fell back to options.RedirectUri
	if q.Get("redirect_uri") != "https://console.example.test/oauth/callback" {
		t.Fatalf("expected options.RedirectUri fallback, got %q", q.Get("redirect_uri"))
	}

	// Host without /api stays unchanged
	c2 := newTestOAuthClient(t, "https://nauth.example.test", nil)
	u2, err := c2.GetOAuthLoginUrl(OAuthAuthorizeURLParams{State: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	parsed2, _ := url.Parse(u2)
	if parsed2.Path != "/oauth/test-tenant/authorize" {
		t.Fatalf("non-PKCE path wrong: %s", parsed2.Path)
	}
	q2, _ := url.ParseQuery(parsed2.RawQuery)
	if _, ok := q2["code_challenge"]; ok {
		t.Fatal("code_challenge must be omitted when CodeChallenge empty")
	}
	if _, ok := q2["code_challenge_method"]; ok {
		t.Fatal("code_challenge_method must be omitted when CodeChallenge empty")
	}

	// Non-/api path prefix preserved
	u3, err := c.GetOAuthLoginUrl(OAuthAuthorizeURLParams{BaseURL: "https://nauth.example.test/prefix", RedirectURI: "https://console.example.test/cb", State: "s"})
	if err != nil {
		t.Fatal(err)
	}
	parsed3, _ := url.Parse(u3)
	if parsed3.Path != "/prefix/oauth/test-tenant/authorize" {
		t.Fatalf("prefix path = %q", parsed3.Path)
	}

	// BaseURL explicit with /api must error
	if _, err := c.GetOAuthLoginUrl(OAuthAuthorizeURLParams{BaseURL: "https://nauth.example.test/api", RedirectURI: "https://console.example.test/cb", State: "s"}); err == nil {
		t.Fatal("explicit BaseURL ending in /api must return error")
	}

	// Other invalid inputs
	badParams := []OAuthAuthorizeURLParams{
		{BaseURL: "https://nauth.example.test", RedirectURI: "https://console.example.test/cb", State: ""},
		{BaseURL: "https://nauth.example.test", RedirectURI: "https://console.example.test/cb", State: "   "},
		{BaseURL: "https://nauth.example.test", RedirectURI: "https://console.example.test/cb", State: "s", CodeChallenge: "short"},
		{BaseURL: "https://nauth.example.test", RedirectURI: "https://console.example.test/cb", State: "s", CodeChallenge: strings.Repeat("!", 43)},
		{BaseURL: "ftp://nauth.example.test", RedirectURI: "https://console.example.test/cb", State: "s"},
		{BaseURL: "https://nauth.example.test/#frag", RedirectURI: "https://console.example.test/cb", State: "s"},
		{BaseURL: "https://nauth.example.test/?x=1", RedirectURI: "https://console.example.test/cb", State: "s"},
		{BaseURL: "https://nauth.example.test", RedirectURI: "https://console.example.test/cb?a=1", State: "s"},
		{BaseURL: "https://nauth.example.test", RedirectURI: "https://console.example.test/cb#f", State: "s"},
		{BaseURL: "https://nauth.example.test", RedirectURI: "://bad-url", State: "s"},
	}
	for i, bp := range badParams {
		if _, err := c.GetOAuthLoginUrl(bp); err == nil {
			t.Fatalf("case %d expected error for %+v", i, bp)
		}
	}
	// Empty RedirectURI when options also empty
	cNoRedir := newTestOAuthClient(t, "https://nauth.example.test/api", nil)
	cNoRedir.options.RedirectUri = ""
	if _, err := cNoRedir.GetOAuthLoginUrl(OAuthAuthorizeURLParams{State: "s"}); err == nil {
		t.Fatal("empty redirect_uri everywhere must error")
	}
}

func TestGetAccessTokenByCode_RequestAndResponses(t *testing.T) {
	var hits atomic.Int32
	var redirectTargetHits atomic.Int32
	validVerifier, err := GenerateCodeVerifier()
	if err != nil {
		t.Fatal(err)
	}

	mode := "success"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect-target" {
			redirectTargetHits.Add(1)
			w.WriteHeader(200)
			_, _ = io.WriteString(w, `{"access_token":"redirected"}`)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "success":
			_, _ = io.WriteString(w, `{"access_token":"at-success","id_token":"idt-1","token_type":"Bearer","expires_in":3600}`)
		case "err20123":
			_, _ = io.WriteString(w, `{"status":false,"code":20123,"message":"code expired or invalid"}`)
		case "errCodeZeroEnvelope":
			_, _ = io.WriteString(w, `{"status":false,"code":0,"message":"weird"}`)
		case "errNoCodeEnvelope":
			_, _ = io.WriteString(w, `{"status":false,"message":"no code"}`)
		case "emptyTok":
			_, _ = io.WriteString(w, `{"status":true,"code":0,"access_token":"   "}`)
		case "emptyObj":
			_, _ = io.WriteString(w, `{}`)
		case "nonJSON200":
			_, _ = io.WriteString(w, `not-json`)
		case "html502":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `<html>bad gateway</html>`)
		case "redirect":
			w.Header().Set("Location", "/redirect-target")
			w.WriteHeader(http.StatusTemporaryRedirect)
		case "json400":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"status":false,"code":10103,"message":"bad param"}`)
		default:
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()

	for _, hostSuffix := range []string{"", "/api"} {
		t.Run("hostSuffix="+hostSuffix, func(t *testing.T) {
			c := newTestOAuthClient(t, srv.URL+hostSuffix, nil)
			_ = c.SetToken("shared-should-not-leak")
			mode = "success"
			before := hits.Load()
			tok, err := c.GetAccessTokenByCode("OUcode123", validVerifier)
			if err != nil || tok == nil || tok.AccessToken != "at-success" || tok.IDToken != "idt-1" || tok.TokenType != "Bearer" || tok.ExpiresIn != 3600 {
				t.Fatalf("success case got (%+v, %v)", tok, err)
			}
			if hits.Load()-before != 1 {
				t.Fatalf("expected exactly 1 token call, got %d", hits.Load()-before)
			}
			if c.AccessToken != "shared-should-not-leak" {
				t.Fatalf("shared AccessToken mutated: %q", c.AccessToken)
			}
		})
	}

	// Dedicated strict request-capture server for header/body/method assertions
	strictSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/api/oauth/test-tenant/token" {
			t.Errorf("unexpected method/path: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("x-nauth-app") != "app-test-1" || r.Header.Get("x-nauth-tenant") != "test-tenant" {
			t.Errorf("missing or wrong x-nauth headers: app=%q tenant=%q", r.Header.Get("x-nauth-app"), r.Header.Get("x-nauth-tenant"))
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("Authorization header must not be set, got %q", r.Header.Get("Authorization"))
		}
		if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("expected JSON content type, got %q", r.Header.Get("Content-Type"))
		}
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			t.Errorf("invalid JSON body: %s", raw)
		}
		for _, k := range []string{"grant_type", "code", "client_id", "client_secret", "code_verifier"} {
			if _, ok := m[k]; !ok {
				t.Errorf("missing body field %q in %s", k, raw)
			}
		}
		if m["grant_type"] != "authorization_code" || m["code"] != "OUabc" || m["client_id"] != "app-test-1" ||
			m["client_secret"] != "secret-app-test" || m["code_verifier"] != validVerifier {
			t.Errorf("body values mismatch: %s", raw)
		}
		if _, ok := m["signature"]; ok {
			t.Errorf("legacy signature field must not exist")
		}
		if _, ok := m["appid"]; ok {
			t.Errorf("legacy appid field must not exist")
		}
		_, _ = io.WriteString(w, `{"access_token":"ok-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer strictSrv.Close()
	cStrict := newTestOAuthClient(t, strictSrv.URL+"/api", nil)
	_ = cStrict.SetToken("leak-me")
	if _, err := cStrict.GetAccessTokenByCode("OUabc", validVerifier); err != nil {
		t.Fatal(err)
	}

	// Error cases on default client
	cDef := newTestOAuthClient(t, srv.URL, nil)
	for _, tc := range []struct {
		mode       string
		wantCode   int
		wantIsErrI bool
		wantHTTP   int
	}{
		{"err20123", 20123, false, 200},
		{"errCodeZeroEnvelope", 0, false, 200},
		{"errNoCodeEnvelope", 0, false, 200},
		{"emptyTok", -1, true, 0},
		{"emptyObj", -1, true, 0},
		{"nonJSON200", -1, true, 0},
		{"html502", 0, false, 502},
		{"redirect", 0, false, 307},
		{"json400", 10103, false, 400},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			mode = tc.mode
			beforeHits := hits.Load()
			beforeRedir := redirectTargetHits.Load()
			tok, err := cDef.GetAccessTokenByCode("OUabc", validVerifier)
			if err == nil || tok != nil {
				t.Fatalf("expected failure, got (%+v, %v)", tok, err)
			}
			if tc.wantIsErrI {
				if !errors.Is(err, ErrInvalidTokenResponse) {
					t.Fatalf("expected errors.Is(err, ErrInvalidTokenResponse), got %T %v", err, err)
				}
			} else {
				var he *HTTPError
				if !errors.As(err, &he) {
					t.Fatalf("expected *HTTPError, got %T (%v)", err, err)
				}
				if he.Code != tc.wantCode || he.StatusCode != tc.wantHTTP {
					t.Fatalf("HTTPError got (Status=%d, Code=%d), want (%d, %d)", he.StatusCode, he.Code, tc.wantHTTP, tc.wantCode)
				}
			}
			if hits.Load()-beforeHits != 1 {
				t.Fatalf("token endpoint must be called exactly once, got %d", hits.Load()-beforeHits)
			}
			if redirectTargetHits.Load() != beforeRedir {
				t.Fatal("redirect was followed!")
			}
		})
	}

	// Local pre-validation must not call upstream
	beforeLocal := hits.Load()
	for _, pair := range [][2]string{{"", validVerifier}, {"  ", validVerifier}, {"OUabc", "short"}} {
		if _, err := cDef.GetAccessTokenByCode(pair[0], pair[1]); err == nil {
			t.Fatal("local invalid input must error")
		}
	}
	if hits.Load() != beforeLocal {
		t.Fatalf("local invalid inputs reached upstream %d times", hits.Load()-beforeLocal)
	}
}

func TestGetAccessTokenByCode_Concurrency(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "tok-for-" + fmt.Sprint(m["code"]), "token_type": "Bearer", "expires_in": 3600,
		})
	}))
	defer srv.Close()
	c := newTestOAuthClient(t, srv.URL, nil)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code := fmt.Sprintf("code-%d", i)
			v := strings.Repeat("a", 40) + fmt.Sprintf("%03d", i)
			for j := 0; j < 5; j++ {
				tok, err := c.GetAccessTokenByCode(code, v)
				if err != nil || tok == nil || tok.AccessToken != "tok-for-"+code {
					t.Errorf("concurrent mismatch for %s: (%+v, %v)", code, tok, err)
					return
				}
				if _, err := c.GetOAuthLoginUrl(OAuthAuthorizeURLParams{State: fmt.Sprintf("s-%d-%d", i, j), CodeChallenge: rfc7636Challenge}); err != nil {
					t.Errorf("concurrent URL build failed: %v", err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}
