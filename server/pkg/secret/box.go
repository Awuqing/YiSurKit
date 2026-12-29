// Package secret 为独立部署的服务提供带用途约束的本地密文存储。
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
)

type Box struct{ aead cipher.AEAD }

var ErrSealed = errors.New("密文校验失败")

func New(key []byte, purpose string) (*Box, error) {
	if len(key) < 32 || purpose == "" {
		return nil, errors.New("密钥或用途未配置")
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte("kit/v1/" + purpose))
	block, err := aes.NewCipher(h.Sum(nil))
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: a}, nil
}
func (b *Box) Seal(data []byte, ref string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b.aead.Seal(nonce, nonce, data, []byte(ref))), nil
}
func (b *Box) Open(text, ref string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(text)
	n := b.aead.NonceSize()
	if err != nil || len(raw) < n+b.aead.Overhead() {
		return nil, ErrSealed
	}
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], []byte(ref))
	if err != nil {
		return nil, ErrSealed
	}
	return plain, nil
}
