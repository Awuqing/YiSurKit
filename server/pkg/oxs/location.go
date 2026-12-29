package oxs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/blob"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func Count(size int64) int { return int((size + PartSize - 1) / PartSize) }
func Size(size int64, index int) int {
	if size < 1 || size > MaxSize || index < 0 || index >= Count(size) {
		return 0
	}
	return min(PartSize, int(size)-index*PartSize)
}

// Part 同时支持历史的单对象和分片清单，避免下载一个片段时把大文件整体读入内存。
func (r Resolver) Part(ctx context.Context, loc Location, size int64, index int) ([]byte, error) {
	n := Size(size, index)
	if n == 0 || len(loc.Keys) != 1 && len(loc.Keys) != Count(size) {
		return nil, ErrCorrupt
	}
	s, err := r.Store(loc)
	if err != nil {
		return nil, err
	}
	if len(loc.Keys) == 1 {
		b, err := s.Get(ctx, loc.Keys[0])
		if err != nil {
			return nil, err
		}
		if int64(len(b)) != size {
			return nil, ErrCorrupt
		}
		return b[index*PartSize : index*PartSize+n], nil
	}
	b, err := s.Get(ctx, loc.Keys[index])
	if err != nil {
		return nil, err
	}
	if len(b) != n {
		return nil, ErrCorrupt
	}
	return b, nil
}

func (r Resolver) ReadSmall(ctx context.Context, loc Location) ([]byte, error) {
	if len(loc.Keys) < 1 || len(loc.Keys) > Count(blob.MaxBytes) {
		return nil, blob.ErrInvalid
	}
	s, err := r.Store(loc)
	if err != nil {
		return nil, err
	}
	var data []byte
	for _, key := range loc.Keys {
		b, err := s.Get(ctx, key)
		if err != nil {
			return nil, err
		}
		if len(data)+len(b) > blob.MaxBytes {
			return nil, blob.ErrInvalid
		}
		data = append(data, b...)
	}
	return data, nil
}

// Walk 顺序读取并核对各片长度和完整 SHA-256。调用方只有在返回成功后才可发布清单。
func (r Resolver) Walk(ctx context.Context, loc Location, f p.File, visit func(int, []byte) error) error {
	if f.Size <= 0 || f.Size > MaxSize || len(loc.Keys) != 1 && len(loc.Keys) != Count(f.Size) {
		return ErrCorrupt
	}
	s, err := r.Store(loc)
	if err != nil {
		return err
	}
	h := sha256.New()
	for i, key := range loc.Keys {
		b, err := s.Get(ctx, key)
		if err != nil {
			return err
		}
		want := Size(f.Size, i)
		if len(loc.Keys) == 1 {
			want = int(f.Size)
		}
		if len(b) != want {
			return ErrCorrupt
		}
		_, _ = h.Write(b)
		if err := visit(i, b); err != nil {
			return err
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != f.Digest {
		return ErrCorrupt
	}
	return nil
}

func (r Resolver) Copy(ctx context.Context, source Location, target p.OxsNode, f p.File, newKey func() string) (Location, error) {
	loc, s, err := r.Open(target)
	if err != nil {
		return Location{}, err
	}
	err = r.Walk(ctx, source, f, func(_ int, b []byte) error {
		key := newKey()
		if err := s.Put(ctx, key, b); err != nil {
			return err
		}
		loc.Keys = append(loc.Keys, key)
		verify, err := s.Get(ctx, key)
		if err != nil {
			return err
		}
		if !bytes.Equal(verify, b) {
			return ErrCorrupt
		}
		return nil
	})
	if err != nil {
		r.Rollback(ctx, loc)
		return Location{}, err
	}
	return loc, nil
}
func (r Resolver) Remove(ctx context.Context, loc Location) error {
	if len(loc.Keys) == 0 {
		return nil
	}
	s, err := r.Store(loc)
	if err != nil {
		return err
	}
	for _, key := range loc.Keys {
		if err := s.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}
func (r Resolver) Rollback(ctx context.Context, loc Location) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = r.Remove(ctx, loc)
}
