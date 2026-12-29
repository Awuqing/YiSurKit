// Package federation 处理外部身份交换和独立于 Cookie 的短期访问凭据。
package federation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Provider 的远端地址固定在代码中，用户输入无法指定请求目标。
type Provider struct {
	Name, ClientID, Secret, AgentID string
}

var ErrProvider = errors.New("第三方身份核验失败")

func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (p Provider) AuthorizationURL(callback, state, verifier string) (string, error) {
	q := url.Values{"redirect_uri": {callback}, "state": {state}, "client_id": {p.ClientID}, "response_type": {"code"}}
	var endpoint string
	switch p.Name {
	case "github", "feishu":
		q.Set("code_challenge", Challenge(verifier))
		q.Set("code_challenge_method", "S256")
		endpoint = "https://github.com/login/oauth/authorize"
		if p.Name == "feishu" {
			endpoint = "https://accounts.feishu.cn/open-apis/authen/v1/authorize"
		}
	case "dingtalk":
		endpoint = "https://login.dingtalk.com/oauth2/auth"
		q.Set("scope", "openid")
		q.Set("prompt", "consent")
	case "wecom":
		endpoint = "https://login.work.weixin.qq.com/wwlogin/sso/login"
		q = url.Values{"login_type": {"CorpApp"}, "appid": {p.ClientID}, "agentid": {p.AgentID}, "redirect_uri": {callback}, "state": {state}}
	default:
		return "", ErrProvider
	}
	return endpoint + "?" + q.Encode(), nil
}

// Exchange 仅返回应用范围内稳定的用户标识。不使用邮箱、手机号或昵称自动合并账号。
func (p Provider) Exchange(ctx context.Context, transport http.RoundTripper, code, callback, verifier string) (string, error) {
	if len(code) == 0 || len(code) > 2048 || p.ClientID == "" || p.Secret == "" {
		return "", ErrProvider
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request := func(endpoint string, body any, header, credential string, output any) error {
		method, media := http.MethodGet, ""
		var data io.Reader
		if body != nil {
			method = http.MethodPost
			if v, ok := body.(url.Values); ok {
				media = "application/x-www-form-urlencoded"
				data = strings.NewReader(v.Encode())
			} else {
				b, err := json.Marshal(body)
				if err != nil {
					return ErrProvider
				}
				media = "application/json"
				data = bytes.NewReader(b)
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, data)
		if err != nil {
			return ErrProvider
		}
		req.Header.Set("Accept", "application/json")
		if media != "" {
			req.Header.Set("Content-Type", media)
		}
		if header != "" {
			if credential == "" {
				return ErrProvider
			}
			if header == "Authorization" {
				credential = "Bearer " + credential
			}
			req.Header.Set(header, credential)
		}
		res, err := client.Do(req)
		if err != nil {
			return ErrProvider
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return ErrProvider
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
		if err != nil || len(b) > 1<<20 || json.Unmarshal(b, output) != nil {
			return ErrProvider
		}
		return nil
	}
	var subject string
	switch p.Name {
	case "github":
		var token struct {
			Access string `json:"access_token"`
			Error  string
		}
		var me struct{ ID int64 }
		args := url.Values{"client_id": {p.ClientID}, "client_secret": {p.Secret}, "code": {code}, "redirect_uri": {callback}, "code_verifier": {verifier}}
		if request("https://github.com/login/oauth/access_token", args, "", "", &token) != nil || token.Error != "" ||
			request("https://api.github.com/user", nil, "Authorization", token.Access, &me) != nil || me.ID <= 0 {
			return "", ErrProvider
		}
		subject = strconv.FormatInt(me.ID, 10)
	case "feishu":
		var token struct {
			Code   int
			Error  string
			Access string `json:"access_token"`
		}
		var me struct {
			Code int
			Data struct {
				OpenID string `json:"open_id"`
			}
		}
		args := map[string]string{"client_id": p.ClientID, "client_secret": p.Secret, "code": code, "redirect_uri": callback, "grant_type": "authorization_code", "code_verifier": verifier}
		if request("https://open.feishu.cn/open-apis/authen/v2/oauth/token", args, "", "", &token) != nil || token.Code != 0 || token.Error != "" ||
			request("https://open.feishu.cn/open-apis/authen/v1/user_info", nil, "Authorization", token.Access, &me) != nil || me.Code != 0 {
			return "", ErrProvider
		}
		subject = me.Data.OpenID
	case "dingtalk":
		var token struct{ AccessToken string }
		var me struct{ UnionID string }
		args := map[string]string{"clientId": p.ClientID, "clientSecret": p.Secret, "code": code, "grantType": "authorization_code"}
		if request("https://api.dingtalk.com/v1.0/oauth2/userAccessToken", args, "", "", &token) != nil ||
			request("https://api.dingtalk.com/v1.0/contact/users/me", nil, "x-acs-dingtalk-access-token", token.AccessToken, &me) != nil {
			return "", ErrProvider
		}
		subject = me.UnionID
	case "wecom":
		// 企业自建应用只接收内部成员 userid，拒绝外部联系人 openid。
		var token struct {
			ErrCode int
			Access  string `json:"access_token"`
		}
		var me struct {
			ErrCode int
			UserID  string
		}
		q := url.Values{"corpid": {p.ClientID}, "corpsecret": {p.Secret}}
		if request("https://qyapi.weixin.qq.com/cgi-bin/gettoken?"+q.Encode(), nil, "", "", &token) != nil || token.ErrCode != 0 || token.Access == "" {
			return "", ErrProvider
		}
		params := url.Values{"access_token": {token.Access}, "code": {code}}
		if request("https://qyapi.weixin.qq.com/cgi-bin/auth/getuserinfo?"+params.Encode(), nil, "", "", &me) != nil || me.ErrCode != 0 {
			return "", ErrProvider
		}
		subject = me.UserID
	default:
		return "", ErrProvider
	}
	if subject == "" || len(subject) > 256 || strings.TrimSpace(subject) != subject {
		return "", ErrProvider
	}
	return subject, nil
}
