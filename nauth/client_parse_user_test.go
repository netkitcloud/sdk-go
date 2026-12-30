package nauth

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestParseUser_StatusFalseReturnsHTTPError(t *testing.T) {
	mode := "err200-10004"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "err200-10004":
			_, _ = io.WriteString(w, `{"status":false,"code":10004,"message":"token invalid"}`)
		case "err200-10010":
			_, _ = io.WriteString(w, `{"status":false,"code":10010,"message":"token invalid 2"}`)
		case "err200-nocode":
			_, _ = io.WriteString(w, `{"status":false,"message":"no numeric code"}`)
		case "err403":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"status":false,"code":10009,"message":"sig fallback"}`)
		case "badjson200":
			_, _ = io.WriteString(w, `not-json`)
		case "ok":
			_, _ = io.WriteString(w, `{"status":true,"code":0,"data":{"uid":"u-1","issuper":true,"account_status":1}}`)
		}
	}))
	defer srv.Close()

	c, err := NewClient(&AuthenticationClientOptions{
		Host: srv.URL, Tenant: "t1", AppId: "a1", AppSecret: "s1", HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetToken("header-token-for-GetUser")

	// GetUserByToken (non-2xx path)
	mode = "err403"
	_, err = c.GetUserByToken("any-token")
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != 403 || he.Code != 10009 {
		t.Fatalf("403 case got %T (%+v)", err, he)
	}

	// HTTP 200 status:false paths
	for _, tc := range []struct {
		m        string
		wantCode int
	}{
		{"err200-10004", 10004}, {"err200-10010", 10010}, {"err200-nocode", 0},
	} {
		mode = tc.m
		u, err := c.GetUserByToken("any-token")
		he = nil
		if u != nil || !errors.As(err, &he) || he.StatusCode != 200 || he.Code != tc.wantCode {
			t.Fatalf("mode %s expected *HTTPError (200, %d), got (user=%v, err=%T %v, code=%d)", tc.m, tc.wantCode, u, err, err, func() int {
				if he != nil {
					return he.Code
				}
				return -1
			}())
		}
		if err.Error() == "" {
			t.Fatal("error message must remain non-empty")
		}
		// GetUser path via parseUser (serial)
		if _, err := c.GetUser(); err == nil {
			t.Fatalf("GetUser should also fail on %s", tc.m)
		} else {
			he = nil
			if !errors.As(err, &he) || he.StatusCode != 200 || he.Code != tc.wantCode {
				t.Fatalf("GetUser mode %s expected *HTTPError code=%d, got %v", tc.m, tc.wantCode, err)
			}
		}
	}

	// Non-JSON 200 body -> non-*HTTPError parse error
	mode = "badjson200"
	if _, err := c.GetUserByToken("any-token"); err == nil {
		t.Fatal("non-json body must error")
	} else {
		var h *HTTPError
		if errors.As(err, &h) {
			t.Fatal("fastjson parse error should not be wrapped as *HTTPError")
		}
	}

	// Success GetUserByToken
	mode = "ok"
	u, err := c.GetUserByToken("token-abc")
	if err != nil || u == nil || u.UID != "u-1" || !u.IsSuper {
		t.Fatalf("success got (%+v, %v)", u, err)
	}
}

func TestGetUserByToken_ConcurrentNoRace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"status":true,"code":0,"data":{"uid":"uid-for-`+token+`","issuper":true}}`)
	}))
	defer srv.Close()
	c, err := NewClient(&AuthenticationClientOptions{
		Host: srv.URL, Tenant: "t1", AppId: "a1", AppSecret: "s1", HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tok := "tok" + string(rune('a'+i%26)) + string(rune('0'+i%10))
			for j := 0; j < 4; j++ {
				u, err := c.GetUserByToken(tok)
				if err != nil || u == nil || u.UID != "uid-for-Bearer "+tok {
					t.Errorf("concurrent token mismatch: tok=%s got %+v err=%v", tok, u, err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}
