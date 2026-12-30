package nauth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"net/http"
	"net/url"

	"github.com/go-playground/validator/v10"
	"github.com/netkitcloud/sdk-go/nauth/dto"

	"github.com/valyala/fastjson"
)

type AuthenticationClient struct {
	AccessToken string
	ClientUser  *dto.User
	UserContext map[string]interface{}
	options     *AuthenticationClientOptions
	validate    *validator.Validate
	httpClient  *http.Client
}

const (
	ClientSecretPost  = "client_secret_post"
	ClientSecretBasic = "client_secret_basic"
	None              = "none"
	CurrentUserToken  = "UserToken"
)

func NewClient(options *AuthenticationClientOptions) (*AuthenticationClient, error) {
	if options.Host == "" {
		options.Host = CoreAuthApiHost
	}

	if options.AppId == "" {
		return nil, errors.New("AppId is required")
	}

	if options.Tenant == "" {
		return nil, errors.New("TenantId is required")
	}

	if options.AppSecret == "" {
		return nil, errors.New("AppSecret is required")
	}

	validate := validator.New()
	return &AuthenticationClient{
		options:     options,
		UserContext: options.UserContext,
		validate:    validate,
		httpClient:  buildHTTPClient(options.Timeout, options.DisableKeepAlives, options.DisableHTTP2, options.HTTPClient),
	}, nil
}

func (c *AuthenticationClient) SetToken(token string) error {
	if token == "" {
		return errors.New("token cannot be empty")
	}
	c.AccessToken = token
	return nil
}

func (c *AuthenticationClient) SetCurrentUser(user *dto.User) (*dto.User, error) {
	c.ClientUser = user
	if len(user.AccessToken) > 0 {
		c.SetToken(user.AccessToken)
	}
	return user, nil
}

func (c *AuthenticationClient) responseGetUser(b []byte) (*dto.User, error) {
	resultUser, err := c.parseUser(b)
	if err != nil {
		return nil, err
	}
	c.SetCurrentUser(resultUser)
	return resultUser, nil
}

func (c *AuthenticationClient) parseUser(b []byte) (*dto.User, error) {
	var p fastjson.Parser
	v, err := p.Parse(string(b))
	if err != nil {
		return nil, err
	}

	if !v.GetBool("status") {
		msg := v.GetStringBytes("message")
		n := len(b)
		if n > maxHTTPErrorBody {
			n = maxHTTPErrorBody
		}
		return nil, &HTTPError{StatusCode: http.StatusOK, Code: v.GetInt("code"), Message: string(msg), Body: append([]byte(nil), b[:n]...)}
	}

	byteUser := v.GetObject("data").MarshalTo(nil)
	resultUser := dto.User{}
	err = json.Unmarshal(byteUser, &resultUser)
	if err != nil {
		return nil, err
	}

	return &resultUser, nil
}

func (c *AuthenticationClient) responseError(body []byte) error {
	var p fastjson.Parser
	v, err := p.Parse(string(body))
	if err != nil {
		return err
	}

	if !v.GetBool("status") {
		msg := v.GetStringBytes("message")
		return errors.New(string(msg))
	}

	return nil
}

func (c *AuthenticationClient) SendHttpRequest(requestUrl string, method string, reqDto interface{}) ([]byte, error) {
	data, _ := json.Marshal(&reqDto)

	req, err := http.NewRequest(method, c.options.Host+requestUrl, nil)
	if err != nil {
		return nil, err
	}

	if method != http.MethodGet {
		req.Header.Add("Content-Type", "application/json;charset=UTF-8")
	}

	if len(c.options.Tenant) > 0 {
		req.Header.Add("x-nauth-tenant", c.options.Tenant)
	}
	if len(c.options.AppId) > 0 {
		req.Header.Add("x-nauth-app", c.options.AppId)
	}

	if len(c.AccessToken) > 0 {
		req.Header.Add("Authorization", "Bearer "+c.AccessToken)
	}

	for key, value := range commonHeaders {
		req.Header.Add(key, value)
	}

	if method != http.MethodGet && reqDto != nil {
		reqData, err := json.Marshal(reqDto)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(reqData))
	} else if method == http.MethodGet || reqDto == nil {
		variables := make(map[string]interface{})
		json.Unmarshal(data, &variables)

		querys := url.Values{}
		if len(variables) > 0 {
			for key, value := range variables {
				querys.Set(key, fmt.Sprintf("%v", value))
			}
			req.URL.RawQuery = querys.Encode()
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	return readHTTPResponse(resp)
}

func (c *AuthenticationClient) SendHttpRequestWithToken(token, requestURL, method string, reqDto interface{}) ([]byte, error) {
	return c.sendHttpRequest(token, requestURL, method, reqDto)
}

func (c *AuthenticationClient) sendHttpRequest(token, requestURL, method string, reqDto interface{}) ([]byte, error) {
	data, _ := json.Marshal(&reqDto)
	req, err := http.NewRequest(method, joinURL(c.options.Host, requestURL), nil)
	if err != nil {
		return nil, err
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	}
	req.Header.Set("x-nauth-tenant", c.options.Tenant)
	req.Header.Set("x-nauth-app", c.options.AppId)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for key, value := range commonHeaders {
		req.Header.Set(key, value)
	}
	if method != http.MethodGet && reqDto != nil {
		data, err := json.Marshal(reqDto)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(data))
	} else if reqDto != nil {
		var variables map[string]interface{}
		if json.Unmarshal(data, &variables) == nil {
			q := req.URL.Query()
			for key, value := range variables {
				q.Set(key, fmt.Sprint(value))
			}
			req.URL.RawQuery = q.Encode()
		}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	return readHTTPResponse(resp)
}

// TO USE: cli.NewClientWithToken(token).AddAccessKey
// 根据token新建一个客户端示例
func (c *AuthenticationClient) NewClientWithToken(token string) *AuthenticationClient {
	if token == "" {
		return nil
	}
	options := *c.options
	newClinet, err := NewClient(&options)
	if err != nil {
		return nil
	}
	err = newClinet.SetToken(token)
	if err != nil {
		return nil
	}
	return newClinet
}
