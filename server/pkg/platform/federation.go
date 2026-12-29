package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/federation"
	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func init() {
	registerModule(moduleSpec{
		Key: "federation", Title: "统一认证", Description: "管理第三方登录、多重验证和外部应用授权",
		Menus: []p.Menu{moduleMenu("federation", "kit_security", "统一认证", "SSO", "owner", 20)},
		Routes: []route{
			endpoint("EmailChallenge", "POST", "/auth/email", "public", "发送邮箱验证码", emailChallenge),
			endpoint("EmailLogin", "POST", "/auth/email/sessions", "public", "邮箱登录", emailLogin),
			endpoint("RegisterAccount", "POST", "/auth/register", "public", "验证手机号或邮箱并注册账号", enrollAccount),
			endpoint("RecoverPassword", "POST", "/auth/recover", "public", "验证已关联的联系方式并重置密码", enrollAccount),
			endpoint("VerifyEmailChallenge", "POST", "/session/email/challenge", "session", "发送安全邮箱绑定验证码", emailChallenge),
			endpoint("VerifyEmail", "PUT", "/session/email", "session", "验证并绑定安全邮箱", verifyEmail),
			endpoint("LoginBrowsers", "GET", "/session/browsers", "session", "曾登录的浏览器与安全提醒", loginBrowsers),
			endpoint("TrustBrowser", "PUT", "/session/browsers/{id}", "session", "设置或撤销可信浏览器", trustBrowser),
			endpoint("DirectoryLogin", "POST", "/auth/directory/sessions", "public", "企业目录登录", directoryLogin),
			endpoint("DirectoryBind", "POST", "/session/directory", "session", "验证并绑定企业目录账号", directoryBind),
			endpoint("OAuthChannels", "GET", "/auth/providers", "public", "可用登录方式", loginChannels),
			endpoint("OAuthLogin", "POST", "/auth/providers/{provider}", "public", "开始第三方登录", providerStart),
			endpoint("OAuthConfirm", "POST", "/auth/confirm", "public", "第三方登录二次验证", providerConfirm),
			endpoint("OAuthLinks", "GET", "/session/providers", "session", "账号绑定与验证器状态", linkedChannels),
			endpoint("OAuthBind", "POST", "/session/providers/{provider}", "session", "开始绑定外部账号", providerStart),
			endpoint("OAuthUnbind", "DELETE", "/session/providers/{provider}", "session", "解除外部账号绑定", providerUnbind),
			endpoint("SetupFactor", "POST", "/session/factor/setup", "session", "设置动态口令", setupFactor),
			endpoint("FactorMethod", "GET", "/auth/factor", "public", "获取本轮登录所需的二次验证方式", loginFactorMethod),
			endpoint("SendLoginFactor", "POST", "/auth/factor/challenge", "public", "向已核验的登录二因素发送验证码", sendLoginFactor),
			endpoint("SendVerification", "POST", "/session/verification/challenge", "session", "发送账号安全操作或多因素绑定验证码", sendVerification),
			endpoint("VerifySession", "POST", "/session/verification", "session", "使用已验证渠道复核当前身份", verifyRecentSession),
			endpoint("EnableFactor", "POST", "/session/factor", "session", "启用二次验证", changeFactor),
			endpoint("DisableFactor", "DELETE", "/session/factor", "session", "关闭二次验证", changeFactor),
			endpoint("AccessToken", "POST", "/auth/token", "session", "签发短期访问令牌", issueTokens),
			endpoint("RefreshToken", "POST", "/auth/refresh", "public", "轮换访问与刷新令牌", refreshTokens),
			endpoint("RevokeTokens", "DELETE", "/session/tokens", "session", "撤销当前设备的 API 凭据", revokeTokens),
			endpoint("RenewSession", "POST", "/session/renew", "session", "续期浏览器会话", renewBrowser),
			endpoint("SessionDevices", "GET", "/session/devices", "session", "我的在线设备", devices),
			endpoint("OnlineSessions", "GET", "/security/sessions", "owner", "在线登录会话", devices),
			endpoint("RevokeDevice", "DELETE", "/session/devices/{id}", "session", "退出指定设备", revokeDevice),
			endpoint("ForceLogout", "DELETE", "/security/sessions/{id}", "owner", "强制会话下线", revokeDevice),
			endpoint("LogoutAll", "DELETE", "/session/devices", "session", "退出所有设备", revokeDevice),
			endpoint("LoginPolicy", "GET", "/security/login", "owner", "登录安全策略", getLoginPolicy),
			endpoint("SaveLoginPolicy", "PUT", "/security/login", "owner", "更新登录安全策略", saveLoginPolicy),
			endpoint("PasswordAccounts", "GET", "/security/passwords", "owner", "查询密码账号的锁定与改密状态", passwordAccounts),
			endpoint("RequirePasswordReset", "POST", "/security/passwords/{id}/reset", "owner", "要求账号重新验证身份并更改密码", requirePasswordReset),
			endpoint("SSOEvents", "GET", "/security/sso/events", "owner", "授权应用通知与统一退出记录", ssoEventHistory),
			endpoint("RetrySSOEvent", "POST", "/security/sso/events/{id}/retry", "owner", "重新投递已隔离的应用通知", retrySSOEvent),
			endpoint("OAuthApps", "GET", "/security/apps", "owner", "授权应用", oauthApps),
			endpoint("CreateOAuthApp", "POST", "/security/apps", "owner", "注册授权应用", createOAuthApp),
			endpoint("SaveOAuthApp", "PUT", "/security/apps/{id}", "owner", "调整授权应用", saveOAuthApp),
			endpoint("RotateOAuthApp", "POST", "/security/apps/{id}/rotate", "owner", "轮换应用密钥", rotateOAuthApp),
			endpoint("ConsentPrompt", "GET", "/session/consent", "session", "查看授权请求", consentPrompt),
			endpoint("ConsentDecision", "POST", "/session/consent", "session", "批准或拒绝授权", consentDecision),
		}, Setup: setupFederation, Stop: closeFederation, Worker: consumeSSO,
	})
}

type loginServices struct {
	sso       *ssoRuntime
	keys      *federation.Keys
	providers map[string]federation.Provider
	transport http.RoundTripper
	oidc      *federation.OpenID
	issuer    string
	directory *federation.Directory
}

func (s *Server) federation() *loginServices {
	f, _ := s.modules["federation"].(*loginServices)
	return f
}

var providerNames = []string{"github", "feishu", "dingtalk", "wecom", "oidc", "ldap"}

func setupFederation(ctx context.Context, s *Server) error {
	keys, err := federation.NewKeys(s.auth.Secret, "kit:"+s.cfg.TenantKey+s.cfg.BasePath)
	if err != nil {
		return err
	}
	f := &loginServices{keys: keys, providers: map[string]federation.Provider{}}
	for _, name := range providerNames {
		if name == "oidc" || name == "ldap" {
			continue
		}
		prefix := "OAUTH_" + strings.ToUpper(name) + "_"
		provider := federation.Provider{Name: name, ClientID: s.env(prefix + "ID"), Secret: s.env(prefix + "SECRET")}
		if name == "wecom" {
			provider.AgentID = s.env(prefix + "AGENT_ID")
		}
		if provider.ClientID == "" && provider.Secret == "" && provider.AgentID == "" {
			continue
		}
		if provider.ClientID == "" || provider.Secret == "" || name == "wecom" && provider.AgentID == "" || !validRedirect(s.cfg.Origin, s.cfg.Local) {
			return errors.New("请核对 OAuth 渠道配置和站点来源")
		}
		f.providers[name] = provider
	}
	if err = f.setupEnterprise(s); err != nil {
		return err
	}
	if err = migrateModule(ctx, s, "federation", federationSchema, enrollmentSchema, ssoSchema, passwordGuardSchema, deliveryFactorSchema, managementIPSchema); err != nil {
		return err
	}
	if f.sso, err = setupSSO(ctx, s); err != nil {
		return err
	}
	s.modules["federation"] = f
	s.bearer = authenticateBearer
	s.checkSession = checkLoginSession
	s.mountNative("OAuthCallback", s.externalEndpoint("OAuthCallback", oauthCallback))
	s.mountNative("OAuthAuthorize", s.externalEndpoint("OAuthAuthorize", oauthAuthorize))
	s.mountNative("OAuthExchange", s.externalEndpoint("OAuthExchange", oauthExchange))
	s.mountNative("OAuthUserInfo", s.externalEndpoint("OAuthUserInfo", oauthUserInfo))
	s.mountNative("OAuthRevoke", s.externalEndpoint("OAuthRevoke", oauthRevoke))
	return nil
}

const federationSchema = `
CREATE TABLE kit_fed_policy(
 id INTEGER PRIMARY KEY,max_sessions INTEGER NOT NULL,idle_minutes INTEGER NOT NULL,
 allow_list TEXT NOT NULL,deny_list TEXT NOT NULL,min_length INTEGER NOT NULL,password_days INTEGER NOT NULL,
 history_size INTEGER NOT NULL,revision BIGINT NOT NULL);
CREATE TABLE kit_fed_passwords(
 user_id VARCHAR(128) NOT NULL,revision BIGINT NOT NULL,password_hash VARCHAR(128) NOT NULL,changed_at BIGINT NOT NULL,
 PRIMARY KEY(user_id,revision),FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE);
CREATE TABLE kit_fed_devices(
 session_id VARCHAR(128) PRIMARY KEY,ip VARCHAR(64) NOT NULL,
 FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE);
CREATE TABLE kit_fed_mfa(
 user_id VARCHAR(128) PRIMARY KEY,seed TEXT NOT NULL,confirmed INTEGER NOT NULL,owner_session VARCHAR(128) NOT NULL,
 expires_at BIGINT NOT NULL,last_step BIGINT NOT NULL,recovery_hash VARCHAR(128) NOT NULL,FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE);
CREATE TABLE kit_fed_links(
 provider VARCHAR(32) NOT NULL,subject_hash VARCHAR(128) NOT NULL,user_id VARCHAR(128) NOT NULL,
 created_at BIGINT NOT NULL,PRIMARY KEY(provider,subject_hash),UNIQUE(user_id,provider),
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE);
CREATE TABLE kit_fed_pending(
 proof VARCHAR(128) PRIMARY KEY,purpose VARCHAR(64) NOT NULL,payload TEXT NOT NULL,expires_at BIGINT NOT NULL);
CREATE TABLE kit_fed_grants(
 grant_id VARCHAR(128) PRIMARY KEY,session_id VARCHAR(128) NOT NULL UNIQUE,access_id VARCHAR(128) NOT NULL,
 refresh_hash VARCHAR(128) NOT NULL UNIQUE,expires_at BIGINT NOT NULL,
 FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE);
CREATE TABLE kit_fed_spent(
 refresh_hash VARCHAR(128) PRIMARY KEY,grant_id VARCHAR(128) NOT NULL,
 FOREIGN KEY(grant_id) REFERENCES kit_fed_grants(grant_id) ON DELETE CASCADE);
CREATE TABLE kit_fed_apps(
 id VARCHAR(128) PRIMARY KEY,name VARCHAR(128) NOT NULL,secret_hash VARCHAR(128) NOT NULL,redirect_uri TEXT NOT NULL,
 scope VARCHAR(64) NOT NULL,enabled INTEGER NOT NULL,revision BIGINT NOT NULL,created_at BIGINT NOT NULL);
CREATE TABLE kit_fed_external(
 token_hash VARCHAR(128) PRIMARY KEY,client_id VARCHAR(128) NOT NULL,session_id VARCHAR(128) NOT NULL,
 scope VARCHAR(64) NOT NULL,expires_at BIGINT NOT NULL,
 FOREIGN KEY(client_id) REFERENCES kit_fed_apps(id) ON DELETE CASCADE,
 FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE);
CREATE INDEX kit_fed_pending_expiry ON kit_fed_pending(expires_at);
CREATE INDEX kit_fed_ext_app ON kit_fed_external(client_id);
INSERT INTO kit_fed_policy(id,max_sessions,idle_minutes,allow_list,deny_list,min_length,password_days,history_size,revision) VALUES(1,10,0,'','',12,0,0,1);
`

// 短期票据只保存不可逆摘要。验证外部身份时不能持有数据库事务。
func (c *request) ticket(tx *sql.Tx, purpose, raw string, payload any, lifetime int64) error {
	if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_pending WHERE expires_at<=?", c.now()); err != nil {
		return err
	}
	_, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_fed_pending(proof,purpose,payload,expires_at) VALUES(?,?,?,?)", identity.Digest(raw), purpose, encoded(payload), c.now()+lifetime)
	return err
}
func (c *request) pending(db reader, purpose, raw string, dst any) error {
	var payload string
	if len(raw) == 0 || len(raw) > 256 {
		return unauthorized
	}
	err := db.QueryRowContext(c.ctx(), "SELECT payload FROM kit_fed_pending WHERE proof=? AND purpose=? AND expires_at>?", identity.Digest(raw), purpose, c.now()).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return unauthorized
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(payload), dst)
}
func (c *request) consume(tx *sql.Tx, purpose, raw string, dst any) error {
	if err := c.pending(tx, purpose, raw, dst); err != nil {
		return err
	}
	err := identity.Updated(tx.ExecContext(c.ctx(), "DELETE FROM kit_fed_pending WHERE proof=? AND purpose=? AND expires_at>?", identity.Digest(raw), purpose, c.now()))
	if errors.Is(err, identity.ErrRevision) {
		return unauthorized
	}
	return err
}
func (c *request) confirmedLogin() error {
	if c.isBearer || !c.recentCode() {
		return fail(403, "verification_required", "请先在个人中心复核身份，或使用短信或已验证邮箱重新登录，五分钟内完成操作")
	}
	return nil
}
