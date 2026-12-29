package nauth

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxHTTPErrorBody = 4 * 1024

type HTTPError struct {
	StatusCode int
	Code       int
	Message    string
	RequestID  string
	Body       []byte
}

func (e *HTTPError) Error() string {
	if e.Message == "" {
		return http.StatusText(e.StatusCode)
	}
	return e.Message
}

func buildHTTPClient(timeout time.Duration, disableKeepAlives, disableHTTP2 bool, injected *http.Client) *http.Client {
	if injected != nil {
		return injected
	}
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	transport := &http.Transport{
		DisableKeepAlives: disableKeepAlives,
		TLSClientConfig:   &tls.Config{},
	}
	if disableHTTP2 {
		transport.ForceAttemptHTTP2 = false
		transport.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func readHTTPResponse(resp *http.Response) ([]byte, error) {
	body, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return body, nil
	}
	if len(body) > maxHTTPErrorBody {
		body = body[:maxHTTPErrorBody]
	}
	err := &HTTPError{
		StatusCode: resp.StatusCode,
		RequestID:  resp.Header.Get("x-request-id"),
		Body:       body,
	}
	var payload struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil {
		err.Code = payload.Code
		err.Message = payload.Message
	} else {
		err.Message = http.StatusText(resp.StatusCode)
	}
	return nil, err
}

func parseBusinessResponse(body []byte, statusCode int, requestID string, out interface{}) error {
	var payload struct {
		Status  bool            `json:"status"`
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return err
	}
	if !payload.Status || payload.Code != 0 {
		return &HTTPError{StatusCode: statusCode, Code: payload.Code, Message: payload.Message, RequestID: requestID, Body: append([]byte(nil), body...)}
	}
	if out == nil || len(payload.Data) == 0 || string(payload.Data) == "null" {
		return nil
	}
	return json.Unmarshal(payload.Data, out)
}

func joinURL(host, path string) string {
	return strings.TrimRight(host, "/") + "/" + strings.TrimLeft(path, "/")
}
