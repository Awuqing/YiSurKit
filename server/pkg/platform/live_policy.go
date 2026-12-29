package platform

import (
	"context"
	"fmt"
	"time"
)

const policySchema = `CREATE TABLE kit_policy_revision(id INTEGER PRIMARY KEY,revision BIGINT NOT NULL);
INSERT INTO kit_policy_revision VALUES(1,1);`
const grantIndexSchema = `CREATE INDEX kit_grant_starts ON kit_grants(starts);
CREATE INDEX kit_grant_ends ON kit_grants(ends);`

// 与主事务共同提交。版本只提示浏览器重取当前会话，从不作为授权依据。
func changesPolicy(op string) bool {
	switch op {
	case "ChangeAccess", "CloseAccount", "ChangeRole", "DeleteRole", "SaveUnit", "DeleteUnit", "SaveMenu", "DeleteMenu",
		"GrantRole", "WithdrawGrant", "SaveOrgTeam", "DeleteOrgTeam", "Handover", "SaveFieldRules", "SaveSiteControls", "RestoreConfig", "ApplyModule", "GeneratorRevise", "SetEndpoint", "GrantResource", "RevokeResource":
		return true
	}
	return false
}

func (s *Server) policyVersion(ctx context.Context, db reader) (string, error) {
	q := "SELECT revision"
	var args []any
	var revision, starts, ends, resourceStarts, resourceEnds int64
	into := []any{&revision}
	if s.cfg.active["organization"] {
		q += ",COALESCE((SELECT MAX(starts) FROM kit_grants WHERE starts<=?),0),COALESCE((SELECT MAX(ends) FROM kit_grants WHERE ends<=?),0)"
		q += ",COALESCE((SELECT MAX(starts) FROM kit_resource_grants WHERE starts<=?),0),COALESCE((SELECT MAX(ends) FROM kit_resource_grants WHERE ends<=?),0)"
		now := s.now()
		args = append(args, now, now, now, now)
		into = append(into, &starts, &ends, &resourceStarts, &resourceEnds)
	}
	if err := db.QueryRowContext(ctx, q+" FROM kit_policy_revision WHERE id=1", args...).Scan(into...); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", digest(fmt.Sprintf("%d/%d/%d/%d/%d", revision, starts, ends, resourceStarts, resourceEnds))[:12]), nil
}

func (h *liveHub) currentPolicy() (string, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stamp, h.signal
}

// 每个有订阅者的实例只查询一次版本。即使没有管理员操作，定时授权的生效和失效也会产生变化。
func (h *liveHub) syncPolicy(parent context.Context) {
	// 首次建立的多条订阅可能与轮询同时取数。合并这一轮已完成的刷新，避免较早的读覆盖新版本。
	_, seen := h.currentPolicy()
	h.policyMu.Lock()
	defer h.policyMu.Unlock()
	if _, current := h.currentPolicy(); current != seen || parent.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	fresh, err := h.server.policyVersion(ctx, h.server.db)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if fresh != h.stamp {
		h.stamp = fresh
		close(h.signal)
		h.signal = make(chan struct{})
	}
}
