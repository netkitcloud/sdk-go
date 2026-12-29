package nauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netkitcloud/sdk-go/common"
	"github.com/netkitcloud/sdk-go/nauth/dto"
)

func TestAppClientRequestsAndDecodes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/app/users/u%2F1" && r.URL.Path != "/api/app/users/u/1" {
			t.Errorf("path = %q", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusBadRequest)
			return
		}
		for _, name := range []string{"x-nauth-tenant", "x-nauth-app", "x-nauth-request-from", "x-nauth-sdk-version", "x-n-ts", "x-n-nonce", "x-n-signature"} {
			if r.Header.Get(name) == "" {
				t.Errorf("missing %s", name)
			}
		}
		if len(r.Header.Get("x-n-nonce")) != 32 {
			t.Errorf("nonce length = %d", len(r.Header.Get("x-n-nonce")))
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"status":true,"code":0,"data":{"uid":"u/1","username":"alice","app_permitted":true}}`)
	}))
	defer server.Close()
	client, err := NewAppClient(AppClientOptions{Host: server.URL + "/api", Tenant: "tenant", AppId: "app", AppSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	user, err := client.GetAppUserById("u/1")
	if err != nil {
		t.Fatal(err)
	}
	if user.UID != "u/1" || !user.AppPermitted {
		t.Fatalf("unexpected user %#v", user)
	}
}

func TestAppClientBusinessErrorAndHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-request-id", "req-1")
		if strings.Contains(r.URL.Path, "accesskey") {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"status":false,"code":20132,"message":"missing"}`)
			return
		}
		io.WriteString(w, `{"status":false,"code":10002,"message":"missing user"}`)
	}))
	defer server.Close()
	client, _ := NewAppClient(AppClientOptions{Host: server.URL, Tenant: "t", AppId: "a", AppSecret: "s"})
	_, err := client.GetAppAccessKey("missing")
	httpErr, ok := err.(*HTTPError)
	if !ok || httpErr.StatusCode != http.StatusNotFound || httpErr.Code != 20132 || httpErr.RequestID != "req-1" {
		t.Fatalf("unexpected HTTPError %#v", err)
	}
	_, err = client.GetAppUserById("missing")
	httpErr, ok = err.(*HTTPError)
	if !ok || httpErr.Code != 10002 || httpErr.StatusCode != http.StatusOK {
		t.Fatalf("unexpected business error %#v", err)
	}
}

func TestBuildHTTPClientOptions(t *testing.T) {
	defaultClient := buildHTTPClient(0, false, false, nil)
	if defaultClient.Timeout != 5*time.Second {
		t.Fatalf("default timeout = %s", defaultClient.Timeout)
	}
	if err := defaultClient.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Fatalf("redirect error = %v", err)
	}
	client := buildHTTPClient(2*time.Second, true, true, nil)
	if client.Timeout != 2*time.Second || client.CheckRedirect == nil {
		t.Fatal("client options not applied")
	}
	transport := client.Transport.(*http.Transport)
	if !transport.DisableKeepAlives || transport.ForceAttemptHTTP2 || len(transport.TLSNextProto) != 0 {
		t.Fatal("transport options not applied")
	}
}

func TestSignatureGoldenVector(t *testing.T) {
	for _, test := range []struct {
		name, path, wantPath string
	}{
		{name: "with api slash", path: "/api/app/users/a%2Fb", wantPath: "/app/users/a/b"},
		{name: "without api slash", path: "/app/users/a%2Fb", wantPath: "/app/users/a/b"},
		{name: "non prefix api", path: "/app/api/users/a%2Fb", wantPath: "/app/api/users/a/b"},
		{name: "space", path: "/app/users/space%20value", wantPath: "/app/users/space value"},
		{name: "unicode", path: "/app/users/%E7%94%A8%E6%88%B7", wantPath: "/app/users/用户"},
	} {
		t.Run(test.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "https://nauth.example"+test.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("x-n-ts", "1735689600")
			req.Header.Set("x-n-nonce", "00112233445566778899aabbccddeeff")
			got := common.SignatureRequestGet(req, req.URL.Query(), []byte("secret-key"))
			message := strings.Join([]string{test.wantPath, "x-n-ts=1735689600", "x-n-nonce=00112233445566778899aabbccddeeff"}, "&")
			h := hmac.New(sha256.New, []byte("secret-key"))
			h.Write([]byte(message))
			want := hex.EncodeToString(h.Sum(nil))
			if got != want {
				t.Fatalf("signature = %s, want %s", got, want)
			}
		})
	}
}

func TestGetUserByTokenDoesNotMutateSharedState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"status":true,"code":0,"data":{"uid":"`+token+`"}}`)
	}))
	defer server.Close()
	client, err := NewClient(&AuthenticationClientOptions{Host: server.URL, Tenant: "tenant", AppId: "app", AppSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	client.AccessToken = "original"
	client.ClientUser = &dto.User{UID: "original"}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		token := "token-" + strconv.Itoa(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			user, callErr := client.GetUserByToken(token)
			if callErr != nil || user.UID != token {
				t.Errorf("token=%s user=%#v err=%v", token, user, callErr)
			}
		}()
	}
	wg.Wait()
	if client.AccessToken != "original" || client.ClientUser == nil || client.ClientUser.UID != "original" {
		t.Fatalf("shared state changed: token=%q user=%#v", client.AccessToken, client.ClientUser)
	}
}
