package platform

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/oxs"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

func TestOxsChecks(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"oxs", "tickets", "organization", "messages", "designer", "jobs"}
	opts := systemTestOptions(t, "YISURKIT_OXS_CHECKS_TEST")
	if opts.Driver != "" {
		cfg.Database = ""
		cfg.DatabaseOptions = opts
		cfg.RequireEmptyDatabase = true
	}
	now := time.Now()
	cfg.Clock = func() time.Time { return now }
	s := must(Open(ctx, cfg))
	defer s.Close()
	ownerPeer := oxsLogin(t, s, owner)
	user := oxsLogin(t, s, "19900000032")
	other := oxsLogin(t, s, "19900000033")
	guest := &oxsPeer{t: t, app: s}
	var file p.File
	user.call("POST", "/v1/files", p.Upload{Name: "entry.txt", Data: []byte("entry")}, &file, 200)
	var ticket p.Ticket
	user.call("POST", "/v1/tickets", p.OpenTicket{Subject: "附件测试", Category: "咨询", Body: "有附件", FileID: file.ID, Priority: 1}, &ticket, 200)
	media := "/v1/oxs/media/" + file.ID
	var refs p.OxsReferences
	user.call("GET", media+"/references", nil, &refs, 200)
	if len(refs.Items) != 1 || refs.Items[0].Key != ticket.ID || refs.Items[0].Kind != "ticket" || refs.CanPublish {
		t.Fatal("附件关联错误", refs)
	}
	other.call("GET", media+"/references", nil, nil, 403)
	change := p.OxsChange{Action: "access", Access: "ticket", Subject: "bad", Items: []p.OxsEdit{{ID: file.ID, Revision: 1}}}
	user.call("POST", "/v1/oxs/media/change", change, nil, 404)
	change.Subject = ticket.ID
	user.call("POST", "/v1/oxs/media/change", change, nil, 200)
	other.call("GET", "/v1/files/"+file.ID, nil, nil, 404)
	change.Action = "trash"
	change.Items[0].Revision = 2
	user.call("POST", "/v1/oxs/media/change", change, nil, 409)
	user.call("DELETE", "/v1/files/"+file.ID, nil, nil, 409)
	user.call("POST", media+"/share", p.OxsShareOptions{Revision: 2, Public: true}, nil, 403)
	user.call("GET", "/v1/tickets/"+ticket.ID+"/files/"+file.ID, nil, nil, 200)

	ownerPeer.call("POST", "/v1/files", p.Upload{Name: "receipt.txt", Data: []byte("receipt")}, &file, 200)
	entry := submitFileForm(t, ownerPeer, file.ID)
	ownerPeer.call("GET", "/v1/oxs/media/"+file.ID+"/references", nil, &refs, 200)
	if len(refs.Items) != 1 || refs.Items[0].Key != "receipts/"+entry.ID || refs.Incomplete {
		t.Fatal("表单附件未正确索引")
	}
	ownerPeer.call("DELETE", "/v1/files/"+file.ID, nil, nil, 409)

	ownerPeer.call("POST", "/v1/files", p.Upload{Name: "release.txt", Data: []byte("public content")}, &file, 200)
	media = "/v1/oxs/media/" + file.ID
	var link p.OxsLink
	ownerPeer.call("POST", media+"/share", p.OxsShareOptions{Revision: 1, Public: true}, &link, 200)
	ownerPeer.call("GET", media+"/references", nil, &refs, 200)
	if link.ExpiresAt != 0 || !refs.Published || !refs.CanPublish {
		t.Fatal("公开状态有误")
	}
	policy := oxs.Initial()
	policy.TemporaryDays = 1
	policy.TrashDays = 3
	ownerPeer.call("PUT", "/v1/oxs", policy, &policy, 200)
	temp := func(name string) p.File {
		var up p.OxsUpload
		b := []byte(name)
		ownerPeer.call("POST", "/v1/oxs/uploads", p.OxsBegin{Name: name + ".txt", Size: int64(len(b)), Sample: b, Digest: oxs.Digest(b), Module: "temporary"}, &up, 200)
		ownerPeer.call("PUT", "/v1/oxs/uploads/"+up.ID+"/part", p.OxsPart{Data: b}, nil, 200)
		var f p.File
		ownerPeer.call("POST", "/v1/oxs/uploads/"+up.ID+"/finish", nil, &f, 200)
		return f
	}
	used, free := temp("attached"), temp("temp")
	ownerPeer.call("POST", "/v1/oxs/media/change", p.OxsChange{Action: "reference", Reference: "purchases/123", Items: []p.OxsEdit{{ID: used.ID, Revision: 1}}}, nil, 200)
	ownerPeer.call("POST", "/v1/oxs/media/"+free.ID+"/share", p.OxsShareOptions{Revision: 1, Public: true}, nil, 403)
	now = now.Add(8 * 24 * time.Hour)
	must(s.oxs().prune(ctx))
	for range 2 {
		if !bytes.Equal(guest.call("GET", link.Path, nil, nil, 200), []byte("public content")) {
			t.Fatal("长期公开链接内容错误")
		}
	}
	ownerPeer = oxsLogin(t, s, owner)
	ownerPeer.call("GET", "/v1/files/"+used.ID, nil, nil, 200)
	ownerPeer.call("GET", "/v1/files/"+free.ID, nil, nil, 404)
	var bin p.OxsAssets
	ownerPeer.call("GET", "/v1/oxs/media?view=trash", nil, &bin, 200)
	if len(bin.Items) != 1 || bin.Items[0].File.ID != free.ID {
		t.Fatal("临时文件回收条件错误")
	}
	ownerPeer.call("POST", media+"/share", p.OxsShareOptions{Revision: 1, Revoke: true}, nil, 200)
	guest.call("GET", link.Path, nil, nil, 404)
}

func submitFileForm(t *testing.T, peer *oxsPeer, file string) p.DesignerEntry {
	t.Helper()
	const path = "/v1/designer/docs/receipts"
	form := p.DesignerDocument{Key: "receipts", Title: "报销", Kind: "form", Fields: []p.DesignerField{{Kind: "file", Key: "receipt", Label: "凭证"}}}
	peer.call("PUT", path, p.DesignerSave{Document: form, Publish: true}, &form, 200)
	var entry p.DesignerEntry
	peer.call("POST", path+"/entries", p.DesignerInput{Version: form.Version, Values: []p.DesignerValue{{Key: "receipt", Value: file}}}, &entry, 200)
	return entry
}

func TestOxsReferencesWithoutMediaLibrary(t *testing.T) {
	cfg := newConfig(t)
	cfg.Modules = []string{"designer"}
	s := must(Open(ctx, cfg))
	defer s.Close()
	admin := oxsLogin(t, s, owner)
	var file p.File
	admin.call("POST", "/v1/files", p.Upload{Name: "receipt.txt", Data: []byte("receipt")}, &file, 200)
	entry := submitFileForm(t, admin, file.ID)
	admin.call("DELETE", "/v1/files/"+file.ID, nil, nil, 409)
	if u := must(s.oxsUsage(ctx, s.db)); u.incomplete || len(u.forms) > 0 {
		t.Fatal("索引记录不应重复解封")
	}
	// 在测试库模拟历史版本尚未建立附件索引。
	must(s.db.ExecContext(ctx, "DELETE FROM kit_designer_attachments WHERE entry_id=?", entry.ID))
	if u := must(s.oxsUsage(ctx, s.db)); u.incomplete || len(u.forms[file.ID]) != 1 {
		t.Fatal("旧版密文引用未保留")
	}
	admin.call("DELETE", "/v1/files/"+file.ID, nil, nil, 409)
	admin.call("POST", "/v1/files", p.Upload{Name: "other.txt", Data: []byte("other")}, &file, 200)
	admin.call("DELETE", "/v1/files/"+file.ID, nil, nil, 200)
}

func TestOxsScanner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("需要本机 Unix socket")
	}
	socket := filepath.Join(os.TempDir(), "scan-"+random(6)+".sock")
	if len(socket) >= 104 {
		t.Skip("系统临时目录过长，无法创建测试套接字")
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("YISURKIT_OXS_CLAMD_SOCKET", socket)
	cfg := newConfig(t)
	cfg.Modules = []string{"oxs"}
	s := must(Open(ctx, cfg))
	defer s.Close()
	b := oxsLogin(t, s, owner)
	got := make(chan []byte, 3)
	go func() {
		defer close(got)
		for _, reply := range []string{"stream: OK", "stream: blocked FOUND", "stream: blocked FOUND"} {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			reader := bufio.NewReader(conn)
			command, e := reader.ReadString(0)
			if e != nil || command != "zINSTREAM\x00" {
				conn.Close()
				return
			}
			var data bytes.Buffer
			for {
				var n uint32
				if binary.Read(reader, binary.BigEndian, &n) != nil || n > oxs.PartSize {
					conn.Close()
					return
				}
				if n == 0 {
					break
				}
				if _, e = io.CopyN(&data, reader, int64(n)); e != nil {
					conn.Close()
					return
				}
			}
			got <- data.Bytes()
			_, _ = conn.Write([]byte(reply + "\x00"))
			conn.Close()
		}
	}()
	var status p.OxsStatus
	b.call("GET", "/v1/oxs", nil, &status, 200)
	if !status.Scanner {
		t.Fatal("检测服务未按配置启用")
	}
	b.call("POST", "/v1/files", p.Upload{Name: "clean.txt", Data: []byte("clean")}, nil, 200)
	b.call("POST", "/v1/files", p.Upload{Name: "suspect.txt", Data: []byte("untrusted")}, nil, 422)
	large := bytes.Repeat([]byte("a"), oxs.PartSize+4)
	var up p.OxsUpload
	b.call("POST", "/v1/oxs/uploads", p.OxsBegin{Name: "large.txt", Size: int64(len(large)), Sample: large[:512], Digest: oxs.Digest(large)}, &up, 200)
	path := "/v1/oxs/uploads/" + up.ID
	for i := range 2 {
		b.call("PUT", path+"/part", p.OxsPart{Index: i, Data: large[i*oxs.PartSize : min((i+1)*oxs.PartSize, len(large))]}, nil, 200)
	}
	b.call("POST", path+"/finish", nil, nil, 422)
	b.call("POST", path+"/finish", nil, nil, 404)
	for _, data := range [][]byte{[]byte("clean"), []byte("untrusted"), large} {
		if !bytes.Equal(<-got, data) {
			t.Fatal("检测服务收到的内容不一致")
		}
	}
	listener.Close()
	b.call("POST", "/v1/files", p.Upload{Name: "offline.txt", Data: []byte("unavailable")}, nil, 503)
	var files p.OxsAssets
	b.call("GET", "/v1/oxs/media", nil, &files, 200)
	if len(files.Items) != 1 || files.Items[0].File.Name != "clean.txt" {
		t.Fatal("文件检测未生效")
	}
}
