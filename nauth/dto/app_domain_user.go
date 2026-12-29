package dto

type AppDomainUser struct {
	UID           string `json:"uid"`
	Username      string `json:"username"`
	Nickname      string `json:"nickname"`
	Phone         string `json:"phone,omitempty"`
	IsSuper       bool   `json:"is_super"`
	AccountStatus int    `json:"account_status"`
	AppPermitted  bool   `json:"app_permitted"`
}
