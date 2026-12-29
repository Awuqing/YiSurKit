package oxs

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrMalware = errors.New("文件未通过恶意内容检查")
	ErrScanner = errors.New("文件检查服务不可用")
)

// Scan 按顺序将完整内容交给本机 clamd。扫描和完整性检查共用一次读取，
// 不将原对象地址、文件名或任何凭据交给扫描器。仅未配置时跳过扫描。
func Scan(ctx context.Context, socket string, feed func(func([]byte) error) error) error {
	if socket == "" {
		return feed(func([]byte) error { return nil })
	}
	if !filepath.IsAbs(socket) {
		return ErrScanner
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return ErrScanner
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return ErrScanner
	}
	return scanStream(conn, feed)
}

func scanStream(conn net.Conn, feed func(func([]byte) error) error) error {
	write := func(b []byte) error {
		if n, err := conn.Write(b); err != nil || n != len(b) {
			return ErrScanner
		}
		return nil
	}
	if err := write([]byte("zINSTREAM\x00")); err != nil {
		return err
	}
	size := 0
	if err := feed(func(p []byte) error {
		if len(p) == 0 || len(p) > MaxSize-size {
			return ErrCorrupt
		}
		size += len(p)
		var length [4]byte
		binary.BigEndian.PutUint32(length[:], uint32(len(p)))
		if err := write(length[:]); err != nil {
			return err
		}
		return write(p)
	}); err != nil {
		return err
	}
	if size == 0 {
		return ErrCorrupt
	}
	if err := write([]byte{0, 0, 0, 0}); err != nil {
		return err
	}
	response, err := bufio.NewReaderSize(conn, 1024).ReadSlice(0)
	if err != nil {
		return ErrScanner
	}
	result := string(response)
	if result == "stream: OK\x00" {
		return nil
	}
	if strings.HasPrefix(result, "stream: ") && strings.HasSuffix(result, " FOUND\x00") {
		return ErrMalware
	}
	return ErrScanner
}
