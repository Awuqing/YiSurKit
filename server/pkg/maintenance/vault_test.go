package maintenance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestVault(t *testing.T) {
	root := t.TempDir()
	key := bytes.Repeat([]byte{1}, 32)
	v, err := Open(root, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := "example_snapshot_123456"
	data := bytes.Repeat([]byte("保密记录"), blockSize/4)
	put := func(w io.Writer) error { _, err := w.Write(data); return err }
	want, err := v.Create(ctx, id, put)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = v.Create(ctx, id, put); !errors.Is(err, fs.ErrExist) {
		t.Fatal("重复写入未拦截")
	}
	if _, err = v.Create(ctx, "../"+id, put); !errors.Is(err, ErrInvalid) {
		t.Fatal("非法编号")
	}
	read := func(r io.Reader) error {
		b, err := io.ReadAll(r)
		if err == nil && !bytes.Equal(b, data) {
			return ErrInvalid
		}
		return err
	}
	if err = v.Read(ctx, id, want, read); err != nil {
		t.Fatal(err)
	}
	other, err := Open(root, bytes.Repeat([]byte{2}, 32))
	if err != nil || other.Read(ctx, id, want, read) == nil {
		t.Fatal("错误密钥")
	}
	path := filepath.Join(root, id+".kit")
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("保密记录")) {
		t.Fatal("备份密文")
	}
	lines := bytes.Split(raw, []byte("\n"))
	lines[0], lines[1] = lines[1], lines[0]
	for _, b := range [][]byte{bytes.Join(lines, []byte("\n")), raw[:bytes.LastIndexByte(raw[:len(raw)-1], '\n')+1], append(raw, raw...)} {
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(b)
		if v.Read(ctx, id, Seal{int64(len(b)), hex.EncodeToString(h[:])}, func(r io.Reader) error { _, e := io.Copy(io.Discard, r); return e }) == nil {
			t.Fatal("异常数据应拒绝")
		}
	}
}
