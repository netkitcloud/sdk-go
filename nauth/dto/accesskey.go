package dto

import (
	"github.com/netkitcloud/sdk-go/common"
)

type AccessKey struct {
	AppID     string `json:"appid,omitempty"`
	UID       string `json:"uid,omitempty"`
	AccessKey string `json:"access_key,omitempty"`
	Secret    string `json:"access_secret,omitempty"`
	Comment   string `json:"comment,omitempty"`
	UpdatedAt string `json:"updatedat,omitempty"`
	CreatedAt string `json:"createdat,omitempty"`
}

type AddAccessKeyDto struct {
	Comment string `json:"comment,omitempty"`
}

type UpdateAccessKeyDto struct {
	AccessKey string `json:"access_key,omitempty"`
	Comment   string `json:"comment,omitempty"`
}

type ResetAccessSecretDto struct {
	Data string `json:"data,omitempty"`
	common.BaseResponse
}

type AccessKeyResponseDto struct {
	common.BaseResponse
	Data AccessKey `json:"data,omitempty"`
}

type ListAccessKeyDto struct {
	common.BaseResponse
	Data []AccessKey `json:"data,omitempty"`
}
