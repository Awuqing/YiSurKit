// Package oxs 按租户规则选择私有文件存储。旧文件的主机存储固定称为 default。
package oxs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

const (
	Default     = "default"
	PartSize    = 512 << 10
	MaxSize     = 128 << 20
	MaxCapacity = 1<<53 - 1
)

var (
	name          = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	module        = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	mime          = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]*/([a-z0-9][a-z0-9.+-]*|\*)$`)
	subject       = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	hash          = regexp.MustCompile(`^[0-9a-f]{64}$`)
	ErrPolicy     = errors.New("请检查节点名称、连接别名、容量和规则")
	ErrConnection = errors.New("存储连接未配置或配置有误")
	ErrContent    = errors.New("文件名、扩展名或实际内容不符合要求")
	ErrCorrupt    = errors.New("文件校验失败")
)

type Resolver struct {
	Base   blob.Store
	Dir    string
	Tenant string
	Env    func(string) string
}

func Initial() p.OxsPolicy {
	return p.OxsPolicy{Default: Default, Nodes: []p.OxsNode{}, Rules: []p.OxsRule{}, Quotas: []p.OxsQuota{}}
}
func Key(s string) bool      { return module.MatchString(s) }
func Subject(s string) bool  { return subject.MatchString(s) }
func DigestOK(s string) bool { return hash.MatchString(s) }
func Digest(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func Node(o p.OxsPolicy, alias string) (p.OxsNode, bool) {
	if alias == Default {
		return p.OxsNode{Alias: Default, Driver: "base"}, true
	}
	for _, n := range o.Nodes {
		if n.Alias == alias {
			return n, true
		}
	}
	return p.OxsNode{}, false
}
func Select(o p.OxsPolicy, tenant, business, media string, size int64) (p.OxsNode, error) {
	alias := o.Default
	for _, r := range o.Rules {
		if r.Tenant != "" && r.Tenant != tenant || r.Module != "" && r.Module != business || size < r.MinBytes || r.MaxBytes > 0 && size > r.MaxBytes {
			continue
		}
		if r.Media != "" && r.Media != media && !(strings.HasSuffix(r.Media, "/*") && strings.HasPrefix(media, strings.TrimSuffix(r.Media, "*"))) {
			continue
		}
		alias = r.Node
		break
	}
	if n, ok := Node(o, alias); ok {
		return n, nil
	}
	return p.OxsNode{}, ErrPolicy
}

func (r Resolver) Validate(o p.OxsPolicy) error {
	if len(o.Nodes) > 24 || len(o.Rules) > 64 || len(o.Quotas) > 128 || o.Revision < 0 || o.TrashDays < 0 || o.TrashDays > 3650 || o.TemporaryDays < 0 || o.TemporaryDays > 3650 {
		return ErrPolicy
	}
	seen := map[string]bool{Default: true}
	for _, n := range o.Nodes {
		if seen[n.Alias] || n.Capacity < 0 || n.Capacity > MaxCapacity {
			return ErrPolicy
		}
		seen[n.Alias] = true
		o, _, err := r.options(n)
		if err != nil {
			return err
		}
		if o.Driver != "local" {
			if _, err = blob.OpenObject(o); err != nil {
				return ErrConnection
			}
		}
	}
	if !seen[o.Default] {
		return ErrPolicy
	}
	for _, v := range o.Rules {
		if !seen[v.Node] || v.Module != "" && !Key(v.Module) || v.Tenant != "" && v.Tenant != r.Tenant || len(v.Media) > 96 || v.Media != "" && !mime.MatchString(v.Media) ||
			v.MinBytes < 0 || v.MinBytes > MaxSize || v.MaxBytes < 0 || v.MaxBytes > MaxSize || v.MaxBytes > 0 && v.MinBytes > v.MaxBytes {
			return ErrPolicy
		}
	}
	for _, q := range o.Quotas {
		k := q.Kind + "/" + q.Subject
		if seen[k] || !slices.Contains([]string{"user", "unit", "tenant"}, q.Kind) || q.Kind != "tenant" && !Subject(q.Subject) || q.Kind == "tenant" && q.Subject != r.Tenant ||
			q.Capacity <= 0 || q.Capacity > MaxCapacity || q.MaxUpload < 0 || q.MaxUpload > MaxSize {
			return ErrPolicy
		}
		seen[k] = true
	}
	return nil
}

// 仅部署者可指定端点和凭据。别名可额外绑定桶名，凭据轮换不改变地址指纹。
func (r Resolver) options(n p.OxsNode) (blob.Options, string, error) {
	var o blob.Options
	if !name.MatchString(n.Alias) || n.Alias == Default {
		return o, "", ErrPolicy
	}
	if n.Driver == "local" {
		if r.Dir == "" || n.Bucket != "" || n.Region != "" || n.Connection != "" {
			return o, "", ErrPolicy
		}
		return blob.Options{Driver: "local", Dir: filepath.Join(r.Dir, "oxs", n.Alias)}, "local", nil
	}
	if !slices.Contains([]string{"oss", "cos", "s3", "qiniu", "obs", "minio", "r2"}, n.Driver) || !name.MatchString(n.Connection) || r.Env == nil {
		return o, "", ErrPolicy
	}
	env := func(k string) string { return r.Env("OXS_" + strings.ToUpper(n.Connection) + "_" + k) }
	if env("DRIVER") != n.Driver || env("BUCKET") != "" && env("BUCKET") != n.Bucket {
		return o, "", ErrConnection
	}
	o = blob.Options{Driver: n.Driver, Endpoint: env("ENDPOINT"), Bucket: n.Bucket, Region: n.Region, AccessKey: env("ACCESS_KEY"), SecretKey: env("SECRET_KEY")}
	if o.AccessKey == "" || o.SecretKey == "" {
		return blob.Options{}, "", ErrConnection
	}
	return o, Digest([]byte(o.Endpoint)), nil
}

// Location 为每个对象保存当时的节点，不依赖之后的默认节点或规则。
type Location struct {
	Node    p.OxsNode `json:"node"`
	Address string    `json:"address,omitempty"`
	Keys    []string  `json:"keys"`
}

func Base(key string) Location {
	return Location{Node: p.OxsNode{Alias: Default, Driver: "base"}, Keys: []string{key}}
}
func (r Resolver) Open(n p.OxsNode) (Location, blob.Store, error) {
	loc := Location{Node: n}
	if n.Alias == Default && n.Driver == "base" {
		return loc, Scope(r.Base, r.Tenant), nil
	}
	o, addr, err := r.options(n)
	if err != nil {
		return loc, nil, err
	}
	loc.Address = addr
	if o.Driver == "local" {
		// 不允许已有的 oxs 根目录或节点目录经符号链接离开站点数据目录。
		if err = os.MkdirAll(r.Dir, 0700); err != nil {
			return loc, nil, ErrConnection
		}
		dir := filepath.Dir(o.Dir)
		if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return loc, nil, ErrConnection
		}
		if info, e := os.Lstat(dir); e != nil || !info.IsDir() {
			return loc, nil, ErrConnection
		}
	}
	store, err := blob.OpenObject(o)
	if err != nil {
		return loc, nil, ErrConnection
	}
	return loc, Scope(store, r.Tenant), nil
}
func (r Resolver) Store(loc Location) (blob.Store, error) {
	got, s, err := r.Open(loc.Node)
	if err != nil || got.Address != loc.Address {
		return nil, ErrConnection
	}
	return s, nil
}
func (r Resolver) Probe(ctx context.Context, n p.OxsNode, key string) string {
	_, s, err := r.Open(n)
	if err != nil {
		return "connect"
	}
	b := []byte("OXS:" + key)
	if s.Put(ctx, key, b) != nil {
		return "write"
	}
	got, e := s.Get(ctx, key)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if s.Delete(cleanup, key) != nil {
		return "delete"
	}
	if e != nil {
		return "read"
	}
	if string(got) != string(b) {
		return "verify"
	}
	return "ok"
}

func Filename(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	if strings.TrimSpace(s) != s || s == "" || s == "." || s == ".." || len([]rune(s)) > 128 || strings.ContainsAny(s, "/\\\r\n\x00") {
		return false
	}
	switch strings.ToLower(filepath.Ext(s)) {
	case ".exe", ".bat", ".cmd", ".msi", ".com", ".ps1", ".vbs", ".scr", ".dll", ".php", ".sh", ".js", ".mjs", ".htm", ".html", ".svg", ".jar", ".apk", ".lnk":
		return false
	}
	return true
}

// Media 检查首块签名，不信任浏览器声明的 Content-Type。所有未明确支持的内容仅供附件下载。
func Media(filename string, first []byte) (string, error) {
	if !Filename(filename) || len(first) == 0 {
		return "", ErrContent
	}
	kind, _, _ := strings.Cut(http.DetectContentType(first), ";")
	switch kind {
	case "text/html", "application/x-msdownload", "application/x-elf", "application/x-dosexec", "application/x-msdos-program", "application/x-executable":
		return "", ErrContent
	}
	if len(first) >= 2 && string(first[:2]) == "MZ" || len(first) >= 4 && string(first[:4]) == "\x7fELF" {
		return "", ErrContent
	}
	ext := strings.ToLower(filepath.Ext(filename))
	expected := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif", ".pdf": "application/pdf", ".txt": "text/plain", ".mp4": "video/mp4", ".docx": "application/zip", ".xlsx": "application/zip", ".pptx": "application/zip"}
	if v := expected[ext]; v != "" && v != kind {
		return "", fmt.Errorf("%w: %s", ErrContent, ext)
	}
	return kind, nil
}
