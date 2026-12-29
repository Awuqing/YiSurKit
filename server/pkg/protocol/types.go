// Package protocol 定义公开的 JSON 契约。所有时间均为 Unix 秒。
package protocol

import (
	"encoding/json"
)

type Empty struct {
}

type Health struct {
	Controls   bool   `json:"controls,omitempty"`
	Federation bool   `json:"federation"`
	Mode       string `json:"mode"`
	Name       string `json:"name,omitempty"`
	Status     string `json:"status"`
	Local      bool   `json:"local"`
}

type Problem struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Field     string `json:"field,omitempty"`
	RequestID string `json:"requestId"`
}

type Revision struct {
	Revision int64 `json:"revision"`
}

type Page struct {
	Offset int `json:"offset,omitempty" in:"query" v:"min:0"`
	Limit  int `json:"limit,omitempty" in:"query" d:"50" v:"between:1,200"`
}

// UsersQuery 的创建时间按 [createdFrom, createdTo) 筛选，0 表示该端不限。
type UsersQuery struct {
	Offset      int    `json:"offset,omitempty" in:"query" v:"min:0"`
	Limit       int    `json:"limit,omitempty" in:"query" d:"50" v:"between:1,200"`
	UserID      string `json:"userId,omitempty" in:"query" v:"max-length:64"`
	Keyword     string `json:"keyword,omitempty" in:"query" v:"max-length:64"`
	CreatedFrom int64  `json:"createdFrom,omitempty" in:"query" v:"min:0"`
	CreatedTo   int64  `json:"createdTo,omitempty" in:"query" v:"min:0"`
}

// AuditQuery 的时间范围与 UsersQuery 相同，各筛选条件同时生效。
type AuditQuery struct {
	Offset      int    `json:"offset,omitempty" in:"query" v:"min:0"`
	Limit       int    `json:"limit,omitempty" in:"query" d:"50" v:"between:1,200"`
	Actor       string `json:"actor,omitempty" in:"query" v:"max-length:64"`
	ActorID     string `json:"actorId,omitempty" in:"query" v:"max-length:64"`
	RequestID   string `json:"requestId,omitempty" in:"query" v:"max-length:64"`
	CreatedFrom int64  `json:"createdFrom,omitempty" in:"query" v:"min:0"`
	CreatedTo   int64  `json:"createdTo,omitempty" in:"query" v:"min:0"`
}

type ChallengeRequest struct {
	Phone string `json:"phone"`
}

type Challenge struct {
	ChallengeID string `json:"challengeId"`
	ExpiresAt   int64  `json:"expiresAt"`
	LocalCode   string `json:"localCode,omitempty"`
}

type AccountCredentials struct {
	OTP      string `json:"otp,omitempty"`
	Account  string `json:"account"`
	Password string `json:"password"`
}

type LoginRequest struct {
	OTP         string `json:"otp,omitempty"`
	Phone       string `json:"phone"`
	ChallengeID string `json:"challengeId"`
	Code        string `json:"code"`
}

type User struct {
	ClosedAt  int64  `json:"closedAt,omitempty"`
	CanClose  bool   `json:"canClose,omitempty"`
	UnitName  string `json:"unitName,omitempty"`
	RoleName  string `json:"roleName,omitempty"`
	Owner     bool   `json:"owner,omitempty"`
	Account   string `json:"account,omitempty"`
	ID        string `json:"id"`
	Phone     string `json:"phone"`
	Email     string `json:"email,omitempty"`
	Name      string `json:"name"`
	Unit      string `json:"unit"`
	Role      string `json:"role"`
	Disabled  bool   `json:"disabled"`
	Revision  int64  `json:"revision"`
	CreatedAt int64  `json:"createdAt"`
}

type NewUser struct {
	Phone string `json:"phone"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	Role  string `json:"role"`
	Unit  string `json:"unit"`
}

type Contact struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}
type Avatar struct {
	Data     string `json:"data"`
	Revision int64  `json:"revision"`
}
type AccessChange struct {
	Contact  *Contact `json:"contact,omitempty"`
	Revision int64    `json:"revision"`
	Role     string   `json:"role"`
	Unit     string   `json:"unit"`
	Disabled bool     `json:"disabled"`
}

type Role struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Scope       string   `json:"scope"`
	Permissions []string `json:"permissions"`
	Revision    int64    `json:"revision"`
}

type RoleChange struct {
	Revision    int64    `json:"revision"`
	Name        string   `json:"name"`
	Scope       string   `json:"scope"`
	Permissions []string `json:"permissions"`
}

type Menu struct {
	Key        string `json:"key"`
	Title      string `json:"title"`
	TitleEn    string `json:"titleEn"`
	Parent     string `json:"parent"`
	Path       string `json:"path"`
	Component  string `json:"component"`
	Permission string `json:"permission"`
	Position   int    `json:"position"`
	Enabled    bool   `json:"enabled"`
	Revision   int64  `json:"revision"`
}

type Menus struct {
	Builtins   []string    `json:"builtins"`
	Protected  []string    `json:"protected"`
	Items      []Menu      `json:"items"`
	Components []Component `json:"components"`
}
type Component struct {
	Key        string `json:"key"`
	Permission string `json:"permission"`
	Path       string `json:"path"`
}
type Unit struct {
	Key      string `json:"key"`
	Parent   string `json:"parent"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	Enabled  bool   `json:"enabled"`
	Revision int64  `json:"revision"`
}
type Units struct {
	Items []Unit `json:"items"`
}
type Permission struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Global bool   `json:"global"`
}
type Permissions struct {
	Items    []Permission `json:"items"`
	Builtins []string     `json:"builtins"`
}
type LoginEvent struct {
	ID        string `json:"id"`
	UserID    string `json:"userId"`
	Method    string `json:"method"`
	Client    string `json:"client"`
	Result    string `json:"result"`
	RequestID string `json:"requestId"`
	CreatedAt int64  `json:"createdAt"`
}
type LoginEvents struct {
	Items []LoginEvent `json:"items"`
	Total int          `json:"total"`
}

type Session struct {
	PolicyVersion string `json:"policyVersion,omitempty"`
	Maintenance   string `json:"maintenance,omitempty"`
	Owner         bool   `json:"owner"`
	AuthMethod    string `json:"authMethod"`
	User          User   `json:"user"`
	Role          Role   `json:"role"`
	Menus         []Menu `json:"menus"`
	CSRFToken     string `json:"csrfToken"`
	ExpiresAt     int64  `json:"expiresAt"`
}

type Config struct {
	Kind     string          `json:"kind"`
	Key      string          `json:"key"`
	Revision int64           `json:"revision"`
	Value    json.RawMessage `json:"value"`
}

type ConfigChange struct {
	Revision int64           `json:"revision"`
	Value    json.RawMessage `json:"value"`
}

type Audit struct {
	ID         string `json:"id"`
	ActorID    string `json:"actorId"`
	ActorName  string `json:"actorName,omitempty"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	TargetName string `json:"targetName,omitempty"`
	Result     string `json:"result"`
	RequestID  string `json:"requestId"`
	CreatedAt  int64  `json:"createdAt"`
}

type Upload struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

type File struct {
	CanDelete bool   `json:"canDelete"`
	ID        string `json:"id"`
	OwnerID   string `json:"ownerId"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Digest    string `json:"digest"`
	CreatedAt int64  `json:"createdAt"`
}

type Download struct {
	File File   `json:"file"`
	Data []byte `json:"data"`
}

type Task struct {
	Key             string `json:"key"`
	IntervalSeconds int64  `json:"intervalSeconds"`
	Enabled         bool   `json:"enabled"`
	NextAt          int64  `json:"nextAt"`
	State           string `json:"state"`
	Revision        int64  `json:"revision"`
}

type TaskChange struct {
	Revision        int64 `json:"revision"`
	IntervalSeconds int64 `json:"intervalSeconds"`
	Enabled         bool  `json:"enabled"`
}

type Run struct {
	ErrorCode string `json:"errorCode,omitempty"`
	ID        string `json:"id"`
	TaskKey   string `json:"taskKey"`
	State     string `json:"state"`
	StartedAt int64  `json:"startedAt"`
	EndedAt   int64  `json:"endedAt,omitempty"`
	Processed int    `json:"processed"`
}

type CloseAccount struct {
	Revision int64  `json:"revision"`
	Confirm  string `json:"confirm"`
	Reason   string `json:"reason"`
	OTP      string `json:"otp,omitempty"`
}

type Users struct {
	CloseOTP bool   `json:"closeOtp,omitempty"`
	Items    []User `json:"items"`
	Total    int    `json:"total"`
}

type Roles struct {
	Items []Role `json:"items"`
	Total int    `json:"total"`
}

type Configs struct {
	Items []Config `json:"items"`
	Total int      `json:"total"`
}

type Audits struct {
	Items []Audit `json:"items"`
	Total int     `json:"total"`
}

type Files struct {
	Items []File `json:"items"`
	Total int    `json:"total"`
}

type Tasks struct {
	Items []Task `json:"items"`
	Total int    `json:"total"`
}

type Runs struct {
	Items []Run `json:"items"`
	Total int   `json:"total"`
}
