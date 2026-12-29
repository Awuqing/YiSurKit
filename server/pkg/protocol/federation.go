package protocol

type OAuthChannel struct {
	Provider string `json:"provider"`
	Enabled  bool   `json:"enabled"`
	Bound    bool   `json:"bound"`
	BoundAt  int64  `json:"boundAt,omitempty"`
}

type OAuthChannels struct {
	Items         []OAuthChannel `json:"items"`
	MFA           bool           `json:"mfa"`
	FactorMethod  string         `json:"factorMethod,omitempty"`
	RecentCode    bool           `json:"recentCode,omitempty"`
	SMSAvailable  bool           `json:"smsAvailable,omitempty"`
	EmailEnabled  bool           `json:"emailEnabled"`
	VerifiedEmail string         `json:"verifiedEmail,omitempty"`
}

type DirectoryCredentials struct {
	Account  string `json:"account"`
	Password string `json:"password"`
}

func (DirectoryCredentials) String() string     { return "DirectoryCredentials{redacted}" }
func (v DirectoryCredentials) GoString() string { return v.String() }

type OAuthRedirect struct {
	URL string `json:"url"`
}
type OAuthFactor struct {
	Method string `json:"method,omitempty"`
	OTP    string `json:"otp"`
}

type VerificationRequest struct {
	Purpose string `json:"purpose"`
	Method  string `json:"method"`
	Phone   string `json:"phone,omitempty"`
}

type VerificationChallenge struct {
	Method       string `json:"method"`
	Recovery     string `json:"recovery,omitempty"`
	LocalCode    string `json:"localCode,omitempty"`
	ExpiresAt    int64  `json:"expiresAt,omitempty"`
	RecoveryOnly bool   `json:"recoveryOnly,omitempty"`
}
type FactorSetup struct {
	Recovery  string `json:"recovery"`
	Secret    string `json:"secret"`
	URI       string `json:"uri"`
	ExpiresAt int64  `json:"expiresAt"`
}

type AccessPair struct {
	AccessToken      string `json:"accessToken"`
	RefreshToken     string `json:"refreshToken"`
	ExpiresAt        int64  `json:"expiresAt"`
	RefreshExpiresAt int64  `json:"refreshExpiresAt"`
}

type AccessRefresh struct {
	RefreshToken string `json:"refreshToken"`
}

type SessionDevice struct {
	ID        string `json:"id"`
	UserID    string `json:"userId"`
	Name      string `json:"name"`
	Client    string `json:"client"`
	Method    string `json:"method"`
	IP        string `json:"ip"`
	CreatedAt int64  `json:"createdAt"`
	LastSeen  int64  `json:"lastSeen"`
	ExpiresAt int64  `json:"expiresAt"`
	Current   bool   `json:"current"`
}
type SessionDevices struct {
	Items []SessionDevice `json:"items"`
	Total int             `json:"total"`
}

type LoginPolicy struct {
	AdminAllow      string `json:"adminAllow,omitempty"`
	AdminDeny       string `json:"adminDeny,omitempty"`
	Sessions        int    `json:"sessions"`
	IdleMinutes     int    `json:"idleMinutes"`
	Allow           string `json:"allow"`
	Deny            string `json:"deny"`
	PasswordLength  int    `json:"passwordLength"`
	PasswordKinds   int    `json:"passwordKinds"`
	PasswordDays    int    `json:"passwordDays"`
	PasswordHistory int    `json:"passwordHistory"`
	Revision        int64  `json:"revision"`
}
type OAuthApp struct {
	SignedEvents bool   `json:"signedEvents,omitempty"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	RedirectURI  string `json:"redirectUri"`
	Scope        string `json:"scope"`
	Enabled      bool   `json:"enabled"`
	Revision     int64  `json:"revision"`
	CreatedAt    int64  `json:"createdAt"`
}
type SSOEventSearch struct {
	Page
	ClientID string `json:"clientId,omitempty" in:"query" v:"max-length:128"`
	State    string `json:"state,omitempty" in:"query" v:"in:pending,sent,dead,skipped"`
}
type SSODelivery struct {
	ID        string `json:"id"`
	ClientID  string `json:"clientId"`
	Event     string `json:"event"`
	State     string `json:"state"`
	Attempts  int    `json:"attempts"`
	Status    int    `json:"status"`
	CreatedAt int64  `json:"createdAt"`
	LastAt    int64  `json:"lastAt"`
}
type SSODeliveries struct {
	Items []SSODelivery `json:"items"`
	Total int           `json:"total"`
}

type OAuthApps struct {
	Items []OAuthApp `json:"items"`
}
type OAuthAppChange struct {
	Name        string `json:"name"`
	RedirectURI string `json:"redirectUri"`
	Scope       string `json:"scope"`
	Enabled     bool   `json:"enabled"`
	Revision    int64  `json:"revision"`
}
type OAuthAppSecret struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

type AuthorizationRequest struct {
	Request string `json:"request" in:"query" v:"max-length:128"`
}
type AuthorizationPrompt struct {
	Name        string `json:"name"`
	RedirectURI string `json:"redirectUri"`
	Scope       string `json:"scope"`
}
type AuthorizationDecision struct {
	Request string `json:"request"`
	Allow   bool   `json:"allow"`
}

type EmailChallenge struct {
	Email   string `json:"email"`
	Purpose string `json:"purpose"`
}

type EmailLogin struct {
	Email       string `json:"email"`
	ChallengeID string `json:"challengeId"`
	Code        string `json:"code"`
	OTP         string `json:"otp,omitempty"`
}

type AccountEnrollment struct {
	Email       string `json:"email,omitempty"`
	Phone       string `json:"phone,omitempty"`
	ChallengeID string `json:"challengeId"`
	Code        string `json:"code"`
	Account     string `json:"account,omitempty"`
	Password    string `json:"password"`
	OTP         string `json:"otp,omitempty"`
}

type LoginBrowser struct {
	ID           string `json:"id"`
	Client       string `json:"client"`
	IP           string `json:"ip"`
	LastLogin    int64  `json:"lastLogin"`
	TrustedUntil int64  `json:"trustedUntil"`
	AlertAt      int64  `json:"alertAt"`
	Current      bool   `json:"current"`
}
type LoginBrowsers struct {
	Items []LoginBrowser `json:"items"`
}
type BrowserTrust struct {
	Trusted bool `json:"trusted"`
}
