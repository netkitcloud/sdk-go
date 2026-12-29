package nauth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/netkitcloud/sdk-go/common"
	"github.com/netkitcloud/sdk-go/nauth/dto"
)

type AppClientOptions struct {
	Host              string
	Tenant            string
	AppId             string
	AppSecret         string
	Timeout           time.Duration
	DisableKeepAlives bool
	DisableHTTP2      bool
	HTTPClient        *http.Client
}

type AppClient struct {
	host       string
	tenant     string
	appID      string
	appSecret  string
	httpClient *http.Client
}

func NewAppClient(options AppClientOptions) (*AppClient, error) {
	if options.Host == "" {
		return nil, errors.New("Host is required")
	}
	if options.Tenant == "" {
		return nil, errors.New("Tenant is required")
	}
	if options.AppId == "" {
		return nil, errors.New("AppId is required")
	}
	if options.AppSecret == "" {
		return nil, errors.New("AppSecret is required")
	}
	return &AppClient{
		host: options.Host, tenant: options.Tenant, appID: options.AppId, appSecret: options.AppSecret,
		httpClient: buildHTTPClient(options.Timeout, options.DisableKeepAlives, options.DisableHTTP2, options.HTTPClient),
	}, nil
}

func (c *AppClient) GetAppAccessKey(accessKey string) (*dto.AccessKey, error) {
	if accessKey == "" {
		return nil, errors.New("accessKey cannot be empty")
	}
	var result dto.AccessKey
	if err := c.doGet("/app/accesskey/"+url.PathEscape(accessKey), &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *AppClient) GetAppUserById(uid string) (*dto.AppDomainUser, error) {
	if uid == "" {
		return nil, errors.New("uid cannot be empty")
	}
	var result dto.AppDomainUser
	if err := c.doGet("/app/users/"+url.PathEscape(uid), &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *AppClient) doGet(path string, out interface{}) error {
	req, err := http.NewRequest(http.MethodGet, joinURL(c.host, path), nil)
	if err != nil {
		return err
	}
	req.Header.Set("x-nauth-tenant", c.tenant)
	req.Header.Set("x-nauth-app", c.appID)
	for key, value := range commonHeaders {
		req.Header.Set(key, value)
	}
	req.Header.Set("x-nauth-request-from", "sdk-go")
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return err
	}
	nonce := hex.EncodeToString(nonceBytes)
	req.Header.Set("x-n-ts", ts)
	req.Header.Set("x-n-nonce", nonce)
	req.Header.Set("x-n-signature", common.SignatureRequestGet(req, req.URL.Query(), []byte(c.appSecret)))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	requestID := resp.Header.Get("x-request-id")
	statusCode := resp.StatusCode
	body, err := readHTTPResponse(resp)
	if err != nil {
		return err
	}
	if err := parseBusinessResponse(body, statusCode, requestID, out); err != nil {
		return err
	}
	return nil
}

func (c *AppClient) String() string {
	return fmt.Sprintf("AppClient{%s}", strings.TrimRight(c.host, "/"))
}
