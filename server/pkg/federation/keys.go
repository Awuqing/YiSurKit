package federation

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var ErrCredential = errors.New("登录凭据无效或已过期")

type Keys struct {
	issuer string
	sign   []byte
	box    cipher.AEAD
}

// NewKeys 将站点和用途纳入派生上下文，避免 JWT 与 TOTP 种子使用同一把密钥。
func NewKeys(secret []byte, issuer string) (*Keys, error) {
	if len(secret) < 32 || issuer == "" {
		return nil, ErrCredential
	}
	derive := func(purpose string) []byte {
		h := hmac.New(sha256.New, secret)
		h.Write([]byte("kit.federation/v1/" + purpose + "\x00" + issuer))
		return h.Sum(nil)
	}
	block, err := aes.NewCipher(derive("totp"))
	if err != nil {
		return nil, err
	}
	box, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Keys{issuer: issuer, sign: derive("access"), box: box}, nil
}
func (k *Keys) Seal(uid, seed string) (string, error) {
	nonce := make([]byte, k.box.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(k.box.Seal(nonce, nonce, []byte(seed), []byte(uid))), nil
}
func (k *Keys) Open(uid, sealed string) (string, error) {
	data, err := base64.RawURLEncoding.DecodeString(sealed)
	size := k.box.NonceSize()
	if err != nil || len(data) < size+k.box.Overhead() {
		return "", ErrCredential
	}
	plain, err := k.box.Open(nil, data[:size], data[size:], []byte(uid))
	if err != nil {
		return "", ErrCredential
	}
	return string(plain), nil
}

type Claims struct {
	jwt.RegisteredClaims
	Session string `json:"sid"`
}

const audience = "yisurkit-api"

func (k *Keys) Sign(uid, sid, jti string, now, expires int64) (string, error) {
	claims := Claims{Session: sid, RegisteredClaims: jwt.RegisteredClaims{
		Issuer: k.issuer, Subject: uid, ID: jti, Audience: jwt.ClaimStrings{audience},
		IssuedAt: jwt.NewNumericDate(time.Unix(now, 0)), ExpiresAt: jwt.NewNumericDate(time.Unix(expires, 0)),
	}}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(k.sign)
}

func (k *Keys) Verify(raw string, now int64) (Claims, error) {
	var claims Claims
	if len(raw) > 2048 {
		return claims, ErrCredential
	}
	tok, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return k.sign, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(k.issuer), jwt.WithAudience(audience),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithStrictDecoding(),
		jwt.WithTimeFunc(func() time.Time { return time.Unix(now, 0) }))
	if err != nil || !tok.Valid || claims.Session == "" || claims.Subject == "" || claims.ID == "" || claims.IssuedAt == nil {
		return Claims{}, ErrCredential
	}
	return claims, nil
}
