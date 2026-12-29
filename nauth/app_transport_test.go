package nauth

import (
	"io"
	"net/http"
	"strings"
	"testing"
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

var _ io.ReadCloser = (*trackingBody)(nil)
var _ http.RoundTripper = (*trackingTransport)(nil)
