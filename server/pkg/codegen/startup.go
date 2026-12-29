package codegen

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

const startupPath = "server/internal/assembly/modules.txt"

var moduleKeys = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}(,[a-z][a-z0-9_-]{0,62})*$`)

func startupFingerprint(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// StartupProfile 只读取项目约定的模块清单。对外展示前仍需按程序实际编入的模块核对。
func (p *Project) StartupProfile() (profile, fingerprint string, err error) {
	projectMu.Lock()
	defer projectMu.Unlock()
	if err = p.check(); err != nil {
		return
	}
	content, e := p.read(startupPath)
	if e != nil || len(content) > 32769 {
		return "", "", errProject
	}
	profile = strings.TrimSpace(string(content))
	if profile == "" {
		return "", "", errProject
	}
	return profile, startupFingerprint(string(content)), nil
}

// SetStartupProfile 仅接受服务端解析后的标识，复用增量生成的并发检查和提交、撤回流程。
func (p *Project) SetStartupProfile(profile, fingerprint string) (string, func(bool) error, error) {
	projectMu.Lock()
	defer projectMu.Unlock()
	if len(profile) > 32768 || !moduleKeys.MatchString(profile) || p.check() != nil {
		return "", nil, errProject
	}
	info, err := p.stat(startupPath)
	if err != nil {
		return "", nil, errProject
	}
	raw, err := p.read(startupPath)
	if err != nil || startupFingerprint(string(raw)) != fingerprint {
		return "", nil, errChanged
	}
	next := profile + "\n"
	if next == string(raw) {
		return fingerprint, func(bool) error { return nil }, nil
	}
	finish, err := p.publishEdits([]sourceEdit{{FileDelta: FileDelta{Path: startupPath}, info: info, prior: string(raw), merged: next}})
	if err != nil {
		return "", nil, err
	}
	return startupFingerprint(next), finish, nil
}
