package maintenance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// 归档只处理已加密的字节流。加密格式、数据库快照和离线恢复策略由上层决定。
type archiveReader struct {
	ctx context.Context
	io.Reader
}

func (r archiveReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func openArchive(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if actual, err := f.Stat(); err != nil || !os.SameFile(info, actual) {
		f.Close()
		return nil, ErrInvalid
	}
	return f, nil
}

// VerifyArchive 对照单独保存的密文摘要复核整个文件，不需要打开解密密钥。
func VerifyArchive(ctx context.Context, path, digest string) error {
	if len(digest) != sha256.Size*2 {
		return ErrInvalid
	}
	f, err := openArchive(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, archiveReader{ctx, f}); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), digest) {
		return ErrInvalid
	}
	return ctx.Err()
}

// PublishArchive 同目录临时文件写完、同步并回读后才创建正式文件。任何情况下都不覆盖同名文件。
// expected 非空时还须匹配独立保存的源文件摘要，适用于副本恢复。
func PublishArchive(ctx context.Context, path, expected string, write func(io.Writer) error) (Seal, error) {
	var out Seal
	if !filepath.IsAbs(path) || write == nil || expected != "" && len(expected) != sha256.Size*2 {
		return out, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".backup-*")
	if err != nil {
		return out, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	if err = write(io.MultiWriter(f, h)); err != nil {
		return out, err
	}
	if err = f.Sync(); err != nil {
		return out, err
	}
	info, err := f.Stat()
	if err != nil {
		return out, err
	}
	if err = f.Close(); err != nil {
		return out, err
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if expected != "" && !strings.EqualFold(expected, digest) {
		return out, ErrInvalid
	}
	if err = VerifyArchive(ctx, f.Name(), digest); err != nil {
		return out, err
	}
	if err = os.Link(f.Name(), path); err != nil {
		return out, err
	}
	return Seal{Bytes: info.Size(), SHA256: digest}, nil
}

// CompletePair 仅在一个文件确实缺失时复制另一个。现有损坏文件、相同文件和丢失的挂载目录均保留现场。
func CompletePair(ctx context.Context, local, mirror, digest string) (string, error) {
	if !filepath.IsAbs(local) || !filepath.IsAbs(mirror) || len(digest) != sha256.Size*2 {
		return "", ErrInvalid
	}
	first, err := os.Stat(filepath.Dir(local))
	if err != nil || !first.IsDir() {
		return "", ErrInvalid
	}
	second, err := os.Stat(filepath.Dir(mirror))
	if err != nil || !second.IsDir() || os.SameFile(first, second) {
		return "", ErrInvalid
	}
	l, le := os.Lstat(local)
	m, me := os.Lstat(mirror)
	var source, dest, repaired string
	switch {
	case le == nil && me == nil:
		if os.SameFile(l, m) {
			return "", ErrInvalid
		}
		if err = VerifyArchive(ctx, local, digest); err != nil {
			return "", err
		}
		if err = VerifyArchive(ctx, mirror, digest); err != nil {
			return "", err
		}
		return "none", nil
	case le == nil && errors.Is(me, os.ErrNotExist):
		source, dest, repaired = local, mirror, "mirror"
	case me == nil && errors.Is(le, os.ErrNotExist):
		source, dest, repaired = mirror, local, "local"
	default:
		return "", ErrInvalid
	}
	f, err := openArchive(source)
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, err = PublishArchive(ctx, dest, digest, func(w io.Writer) error { _, e := io.Copy(w, archiveReader{ctx, f}); return e })
	if err != nil {
		return "", err
	}
	return repaired, nil
}
