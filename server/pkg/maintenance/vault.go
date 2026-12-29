// Package maintenance 以固定上限的加密块保存快照，归档过程不生成明文临时文件。
package maintenance

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/Awuqing/YiSurKit/server/pkg/secret"
)

var (
	ErrInvalid = errors.New("备份文件或配置校验失败")
	idPattern  = regexp.MustCompile(`^[a-zA-Z0-9_-]{20,64}$`)
)

const blockSize = 128 << 10

// Vault 只接受服务端指定的绝对目录和独立密钥。文件名只取自系统生成的任务编号。
type Vault struct {
	dir string
	key []byte
}
type Seal struct {
	Bytes  int64
	SHA256 string
}

func Open(dir string, key []byte) (*Vault, error) {
	return open(dir, key, true)
}

// Existing 只读取已有的归档目录，供离线校验和演练使用。
func Existing(dir string, key []byte) (*Vault, error) {
	return open(dir, key, false)
}
func open(dir string, key []byte, create bool) (*Vault, error) {
	if !filepath.IsAbs(dir) || len(key) < 32 {
		return nil, ErrInvalid
	}
	root := filepath.Clean(dir)
	if filepath.Dir(root) == root {
		return nil, ErrInvalid
	}
	if create {
		if err := os.MkdirAll(root, 0700); err != nil {
			return nil, ErrInvalid
		}
	}
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
		return nil, ErrInvalid
	}
	return &Vault{root, append([]byte(nil), key...)}, nil
}

// Lookup 使用独立保存的密文摘要，后续由 Read 做全量复核。
func (v *Vault) Lookup(id, sha string) (Seal, error) {
	path, _, err := v.entry(id)
	if err != nil || len(sha) != 64 {
		return Seal{}, ErrInvalid
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return Seal{}, ErrInvalid
	}
	return Seal{st.Size(), sha}, nil
}
func (v *Vault) entry(id string) (string, *secret.Box, error) {
	if !idPattern.MatchString(id) {
		return "", nil, ErrInvalid
	}
	box, err := secret.New(v.key, "maintenance/v1/"+id)
	return filepath.Join(v.dir, id+".kit"), box, err
}

type blocks struct {
	ctx context.Context
	box *secret.Box
	seq uint64
}

func (b *blocks) next() string {
	n := b.seq
	b.seq++
	return strconv.FormatUint(n, 10)
}

type encoder struct {
	blocks
	out io.Writer
}

func (w *encoder) emit(data []byte) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	text, err := w.box.Seal(data, w.next())
	if err != nil {
		return err
	}
	_, err = io.WriteString(w.out, text+"\n")
	return err
}
func (w *encoder) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		size := min(len(p), blockSize)
		if err := w.emit(p[:size]); err != nil {
			return n, err
		}
		p = p[size:]
		n += size
	}
	return n, nil
}

// Create 将快照同步到私有临时文件，最后以硬链接方式原子发布，同名时不覆盖。
func (v *Vault) Create(ctx context.Context, id string, write func(io.Writer) error) (out Seal, err error) {
	path, box, err := v.entry(id)
	if err != nil {
		return out, err
	}
	f, err := os.CreateTemp(v.dir, ".backup-*")
	if err != nil {
		return out, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	payload := &encoder{blocks{ctx, box, 0}, io.MultiWriter(f, h)}
	buf := bufio.NewWriterSize(payload, blockSize)
	if err = write(buf); err != nil {
		return out, err
	}
	if err = buf.Flush(); err != nil {
		return out, err
	}
	// 单独认证末尾，拒绝截断到完整块边界的文件。
	if err = payload.emit(nil); err != nil {
		return out, err
	}
	if err = f.Sync(); err != nil {
		return out, err
	}
	st, err := f.Stat()
	if err != nil {
		return out, err
	}
	if err = f.Close(); err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if err = os.Link(f.Name(), path); err != nil {
		return out, err
	}
	return Seal{st.Size(), hex.EncodeToString(h.Sum(nil))}, nil
}

type decoder struct {
	blocks
	scanner *bufio.Scanner
	pending []byte
	done    bool
}

func (r *decoder) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.done {
		return 0, io.EOF
	}
	if len(r.pending) == 0 {
		if !r.scanner.Scan() {
			return 0, ErrInvalid
		}
		data, err := r.box.Open(r.scanner.Text(), r.next())
		if err != nil || len(data) > blockSize {
			return 0, ErrInvalid
		}
		if len(data) == 0 {
			if r.scanner.Scan() || r.scanner.Err() != nil {
				return 0, ErrInvalid
			}
			r.done = true
			return 0, io.EOF
		}
		r.pending = data
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

// Read 在回调返回后复核整个密文摘要。调用方须在 Read 成功后才提交导入事务。
func (v *Vault) Read(ctx context.Context, id string, want Seal, read func(io.Reader) error) error {
	path, box, err := v.entry(id)
	if err != nil {
		return err
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != want.Bytes || want.Bytes <= 0 {
		return ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return ErrInvalid
	}
	defer f.Close()
	if opened, e := f.Stat(); e != nil || !os.SameFile(st, opened) {
		return ErrInvalid
	}
	h := sha256.New()
	scan := bufio.NewScanner(io.TeeReader(f, h))
	scan.Buffer(nil, blockSize*2)
	r := &decoder{blocks: blocks{ctx, box, 0}, scanner: scan}
	if err = read(r); err != nil {
		return err
	}
	if n, err := io.Copy(io.Discard, r); err != nil || n != 0 || !r.done || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
		return ErrInvalid
	}
	return nil
}
