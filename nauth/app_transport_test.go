package nauth

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type trackingBody struct {
	*strings.Reader
	closed bool
}

func (b *trackingBody) Close() error {
	b.closed = true
	return nil
}

type trackingTransport struct{ body *trackingBody }

func (t *trackingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusBadGateway, Header: make(http.Header), Body: t.body}, nil
}

func TestReadHTTPResponseClosesAndTruncatesErrorBody(t *testing.T) {
	body := &trackingBody{Reader: strings.NewReader(strings.Repeat("x", maxHTTPErrorBody+100))}
	resp := &http.Response{StatusCode: http.StatusBadGateway, Header: make(http.Header), Body: body}
	_, err := readHTTPResponse(resp)
	httpErr, ok := err.(*HTTPError)
	if !ok || len(httpErr.Body) != maxHTTPErrorBody || !body.closed {
		t.Fatalf("error=%#v closed=%v body=%d", err, body.closed, len(httpErr.Body))
	}
}

func TestReadHTTPResponseClosesAllResponseBranches(t *testing.T) {
	for _, test := range []struct {
		name    string
		code    int
		body    string
		wantErr bool
	}{
		{name: "non-2xx json", code: http.StatusBadRequest, body: `{"code":9,"message":"bad"}`, wantErr: true},
		{name: "non-2xx non-json", code: http.StatusBadGateway, body: "<html>bad</html>", wantErr: true},
		{name: "2xx success", code: http.StatusOK, body: `{"status":true}`, wantErr: false},
		{name: "2xx business", code: http.StatusOK, body: `{"status":false,"code":7}`, wantErr: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := &trackingBody{Reader: strings.NewReader(test.body)}
			resp := &http.Response{StatusCode: test.code, Header: make(http.Header), Body: body}
			_, err := readHTTPResponse(resp)
			if (err != nil) != test.wantErr || !body.closed {
				t.Fatalf("err=%v closed=%v", err, body.closed)
			}
		})
	}
}

func TestBuildHTTPClientTLSVerificationAndInjectedClient(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	defer server.Close()
	defaultClient := buildHTTPClient(0, false, false, nil)
	if _, err := defaultClient.Get(server.URL); err == nil {
		t.Fatal("default client accepted self-signed certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	injected := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	if got, err := injected.Get(server.URL); err != nil {
		t.Fatal(err)
	} else {
		got.Body.Close()
	}
	if buildHTTPClient(time.Second, true, true, injected) != injected {
		t.Fatal("injected HTTPClient was replaced")
	}
}

var _ io.ReadCloser = (*trackingBody)(nil)
var _ http.RoundTripper = (*trackingTransport)(nil)
