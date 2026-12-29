package nauth

import (
	"net/http"
	"time"
)

type AuthenticationClientOptions struct {
	Host                    string
	Tenant                  string
	Secret                  string
	AppId                   string
	AppSecret               string
	RedirectUri             string
	TokenEndPointAuthMethod string
	Issuer                  string
	UserContext             map[string]interface{}
	Timeout                 time.Duration
	DisableKeepAlives       bool
	DisableHTTP2            bool
	HTTPClient              *http.Client
}

type AuthUrlResult struct {
	Url   string
	State string
	Nonce string
}
