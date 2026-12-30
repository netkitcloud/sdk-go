package nauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/netkitcloud/sdk-go/nauth/dto"
)

var ErrInvalidTokenResponse = errors.New("nauth: invalid token response")

type OAuthAuthorizeURLParams struct {
	BaseURL       string
	RedirectURI   string
	Scope         string
	State         string
	CodeChallenge string
}

type tokenWireResponse struct {
	Status       *bool  `json:"status"`
	Code         *int   `json:"code"`
	Message      string `json:"message"`
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    uint64 `json:"expires_in"`
	TokenType    string `json:"token_type"`
}

func (c *AuthenticationClient) GetOAuthLoginUrl(params OAuthAuthorizeURLParams) (string, error) {
	if strings.TrimSpace(params.State) == "" {
		return "", errors.New("state is required")
	}

	var baseURL string
	if params.BaseURL == "" {
		baseURL = strings.TrimSpace(c.options.Host)
	} else {
		baseURL = strings.TrimSpace(params.BaseURL)
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery {
		return "", errors.New("invalid authorize BaseURL")
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	if params.BaseURL == "" {
		cleanPath = strings.TrimSuffix(cleanPath, "/api")
	} else if strings.HasSuffix(cleanPath, "/api") {
		return "", errors.New("explicit BaseURL must not end with /api")
	}

	redirectURI := params.RedirectURI
	if redirectURI == "" {
		redirectURI = c.options.RedirectUri
	}
	ru, err := url.Parse(redirectURI)
	if err != nil || redirectURI == "" || ru.User != nil || ru.Fragment != "" || ru.RawQuery != "" || ru.ForceQuery {
		return "", errors.New("invalid redirect_uri")
	}

	scope := params.Scope
	if scope == "" {
		scope = "openid profile"
	}

	if params.CodeChallenge != "" && !isValidS256Challenge(params.CodeChallenge) {
		return "", errors.New("invalid S256 code_challenge")
	}

	u.Path = cleanPath + "/oauth/" + c.options.Tenant + "/authorize"
	u.RawPath = ""
	q := u.Query()
	q.Set("client_id", c.options.AppId)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", scope)
	q.Set("state", params.State)
	if params.CodeChallenge != "" {
		q.Set("code_challenge", params.CodeChallenge)
		q.Set("code_challenge_method", "S256")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func isValidS256Challenge(s string) bool {
	if len(s) != 43 {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		ok := (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
		if !ok {
			return false
		}
	}
	return true
}

func (c *AuthenticationClient) GetAccessTokenByCode(code, codeVerifier string) (*dto.OIDCTokenResponse, error) {
	if code == "" || strings.TrimSpace(code) != code {
		return nil, errors.New("code is required and must not have surrounding whitespace")
	}
	if err := validateCodeVerifier(codeVerifier); err != nil {
		return nil, err
	}
	if c.options == nil || c.options.AppId == "" || c.options.Tenant == "" || c.httpClient == nil {
		return nil, errors.New("client options incomplete")
	}

	reqBody := struct {
		GrantType    string `json:"grant_type"`
		Code         string `json:"code"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		CodeVerifier string `json:"code_verifier"`
	}{
		GrantType:    "authorization_code",
		Code:         code,
		ClientID:     c.options.AppId,
		ClientSecret: c.options.AppSecret,
		CodeVerifier: codeVerifier,
	}
	data, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	target := joinURL(c.options.Host, "/oauth/"+url.PathEscape(c.options.Tenant)+"/token")
	req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("x-nauth-tenant", c.options.Tenant)
	req.Header.Set("x-nauth-app", c.options.AppId)
	for k, v := range commonHeaders {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	statusCode := resp.StatusCode
	requestID := resp.Header.Get("x-request-id")
	body, err := readHTTPResponse(resp)
	if err != nil {
		return nil, err
	}

	var p tokenWireResponse
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("%w: malformed JSON", ErrInvalidTokenResponse)
	}
	if (p.Status != nil && !*p.Status) || (p.Code != nil && *p.Code != 0) {
		codeVal := 0
		if p.Code != nil {
			codeVal = *p.Code
		}
		msg := p.Message
		if msg == "" {
			msg = http.StatusText(statusCode)
		}
		return nil, &HTTPError{StatusCode: statusCode, Code: codeVal, Message: msg, RequestID: requestID, Body: body}
	}
	if strings.TrimSpace(p.AccessToken) == "" {
		return nil, fmt.Errorf("%w: empty access_token", ErrInvalidTokenResponse)
	}

	return &dto.OIDCTokenResponse{
		AccessToken:  p.AccessToken,
		IDToken:      p.IDToken,
		RefreshToken: p.RefreshToken,
		ExpiresIn:    p.ExpiresIn,
		TokenType:    p.TokenType,
	}, nil
}

func (c *AuthenticationClient) Verify(token string) bool {
	ctx := context.Background()
	provider, err := oidc.NewProvider(ctx, fmt.Sprintf(c.options.Host+"/oauth/%s", c.options.Tenant))
	if err != nil {
		fmt.Println(err)
		return false
	}

	verifier := provider.Verifier(&oidc.Config{
		ClientID:          c.options.AppId,
		SkipIssuerCheck:   false,
		SkipClientIDCheck: false,
		SkipExpiryCheck:   false,
	})
	_, err = verifier.Verify(ctx, token)
	if err != nil {
		fmt.Println(err)
		return false
	}

	return true
}
