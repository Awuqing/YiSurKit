package oxs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
)

func TestScanFrames(t *testing.T) {
	feed := func(send func([]byte) error) error {
		if e := send([]byte("first")); e != nil {
			return e
		}
		return send([]byte("second"))
	}
	for _, c := range []struct {
		reply string
		want  error
	}{
		{"stream: OK\x00", nil}, {"stream: test marker FOUND\x00", ErrMalware}, {"stream: incomplete ERROR\x00", ErrScanner}, {"", ErrScanner}, {"OK\x00", ErrScanner},
	} {
		client, server := net.Pipe()
		done := make(chan []byte, 1)
		go func() {
			defer server.Close()
			data := make([]byte, 10+4+5+4+6+4)
			_, _ = io.ReadFull(server, data)
			done <- data
			_, _ = server.Write([]byte(c.reply))
		}()
		e := scanStream(client, feed)
		client.Close()
		raw := <-done
		if !errors.Is(e, c.want) || !bytes.Equal(raw[:10], []byte("zINSTREAM\x00")) || binary.BigEndian.Uint32(raw[10:14]) != 5 || string(raw[14:19]) != "first" || binary.BigEndian.Uint32(raw[19:23]) != 6 || string(raw[23:29]) != "second" || binary.BigEndian.Uint32(raw[29:]) != 0 {
			t.Fatalf("分片封装或回执错误 %v", e)
		}
	}
	if Scan(context.Background(), "", feed) != nil || Scan(context.Background(), "invalid", feed) != ErrScanner {
		t.Fatal("配置校验错误")
	}
}
