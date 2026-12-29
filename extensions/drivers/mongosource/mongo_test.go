package mongosource

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestMongoOptions(t *testing.T) {
	for _, s := range []string{"mongodb://localhost", "mongodb://localhost/local", "mongodb://localhost/admin", "mongodb://localhost/config", "https://localhost/catalog", "mongodb://localhost/a/b"} {
		if _, err := open(context.Background(), storage.Options{DSN: s}); err != ds.ErrConfig {
			t.Fatal("无效连接未拒绝")
		}
	}
}

// 只接受本地进程的绝对路径。核对服务进程号后才在本次临时目录写入合成数据。
func TestLocalMongo(t *testing.T) {
	bin := os.Getenv("YISURKIT_TEST_MONGOD")
	if bin == "" {
		t.Skip("未提供临时 MongoDB 可执行文件")
	}
	if !filepath.IsAbs(bin) {
		t.Fatal("需要绝对路径")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	tmp := t.TempDir()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	cmd := exec.CommandContext(ctx, bin, "--dbpath", tmp, "--bind_ip", "127.0.0.1", "--port", strconv.Itoa(port), "--nounixsocket", "--wiredTigerCacheSizeGB", "0.25", "--logpath", filepath.Join(tmp, "mongo.log"))
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		if err := cmd.Wait(); err != nil {
			t.Errorf("停止测试实例: %v", err)
		}
	}()
	uri := fmt.Sprintf("mongodb://127.0.0.1:%d/sales?directConnection=true", port)
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetServerSelectionTimeout(20 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(ctx)
	var status struct {
		PID int `bson:"pid"`
	}
	if err = client.Database("admin").RunCommand(ctx, bson.D{{Key: "serverStatus", Value: 1}}).Decode(&status); err != nil || status.PID != cmd.Process.Pid {
		t.Fatal("无法核对临时进程", err)
	}
	col := client.Database("sales").Collection("orders")
	_, err = col.InsertMany(ctx, []any{
		bson.M{"_id": 1, "owner_id": "a", "name": "$name", "amount": 12, "notes": "hidden"},
		bson.M{"_id": 2, "owner_id": "A", "name": "other", "amount": 2},
		bson.M{"_id": 3, "owner_id": "a", "name": "second", "amount": nil},
		bson.M{"_id": 4, "owner_id": []string{"a"}, "name": "array", "amount": 2},
		bson.M{"_id": 5, "owner_id": "b", "name": strings.Repeat("长", 4097)},
	})
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"SOURCE_SALES_DRIVER": "mongodb", "SOURCE_SALES_DSN": uri, "SOURCE_SALES_TABLES": "orders:owner_id,name,amount"}
	pools, err := ds.NewPoolsWithProviders(func(k string) string { return env[k] }, Provider())
	if err != nil {
		t.Fatal(err)
	}
	defer pools.Close()
	node := p.SourceNode{Key: "sales", Driver: "mongodb", MaxOpen: 3, MaxIdle: 1, Lifetime: 60, Timeout: 3, Enabled: true}
	probe, err := pools.Probe(ctx, node)
	if err != nil || len(probe.Tables) != 1 || len(probe.Tables[0].Columns) != 3 {
		t.Fatal("集合元数据", err)
	}
	c, err := pools.Get(ctx, node)
	if err != nil {
		t.Fatal(err)
	}
	set := p.SourceDataset{Table: "orders", Columns: []p.SourceColumn{{Key: "name", Filter: true}, {Key: "amount", Filter: true}}, UserField: "owner_id"}
	first, err := c.Query(ctx, set, "a", p.SourceRequest{Limit: 1})
	if err != nil || !first.More || len(first.Rows) != 1 || !slices.Equal(first.Rows[0].Values, []string{"$name", "12"}) {
		t.Fatal("首屏", err, first)
	}
	next, err := c.Query(ctx, set, "a", p.SourceRequest{Offset: 1, Limit: 2})
	if err != nil || next.More || len(next.Rows) != 1 || !slices.Equal(next.Rows[0].Nulls, []int{1}) {
		t.Fatal("下一页", err, next)
	}
	match, err := c.Query(ctx, set, "a", p.SourceRequest{Filters: []p.SourceValue{{Key: "name", Value: "$name"}, {Key: "amount", Value: "12"}}, Limit: 2})
	if err != nil || len(match.Rows) != 1 || match.Rows[0].Values[0] != "$name" {
		t.Fatal("字面量筛选", err, match)
	}
	if _, err = c.Query(ctx, set, "b", p.SourceRequest{Limit: 2}); err != ds.ErrSize {
		t.Fatal("未拒绝大字段", err)
	}
	set.Columns = append(set.Columns, p.SourceColumn{Key: "notes"})
	if err = c.Check(ctx, &set); err != ds.ErrSchema {
		t.Fatal("部署清单外字段", err)
	}
	if c.Stats().OpenConnections < 1 {
		t.Fatal("连接池统计")
	}
}
