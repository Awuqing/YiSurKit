// Package mongosource 为 YiSurKit 添加可选的 MongoDB 只读数据集。
package mongosource

import (
	"context"
	"database/sql"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	ds "github.com/Awuqing/YiSurKit/server/pkg/datasources"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

func Provider() ds.Provider { return ds.Provider{Key: "mongodb", Title: "MongoDB", Open: open} }

type connection struct {
	client     *mongo.Client
	db         *mongo.Database
	max        int
	open, used atomic.Int64
}

func open(_ context.Context, opts storage.Options) (ds.Backend, error) {
	u, err := url.Parse(opts.DSN)
	if err != nil || (u.Scheme != "mongodb" && u.Scheme != "mongodb+srv") || u.Host == "" {
		return nil, ds.ErrConfig
	}
	name := strings.TrimPrefix(u.Path, "/")
	if !ds.Alias(name) || slices.Contains([]string{"admin", "local", "config"}, name) {
		return nil, ds.ErrConfig
	}
	c := &connection{max: opts.MaxOpenConns}
	cfg := options.Client().ApplyURI(opts.DSN).
		SetReadPreference(readpref.Primary()).
		SetMaxPoolSize(uint64(opts.MaxOpenConns)).SetMinPoolSize(0).
		SetMaxConnIdleTime(opts.ConnMaxLifetime).SetServerSelectionTimeout(opts.ConnectTimeout).
		SetConnectTimeout(opts.ConnectTimeout).SetTimeout(opts.ConnectTimeout).
		SetPoolMonitor(&event.PoolMonitor{Event: c.monitor})
	c.client, err = mongo.Connect(cfg)
	if err != nil {
		return nil, ds.ErrConfig
	}
	c.db = c.client.Database(name)
	return c, nil
}
func (c *connection) monitor(e *event.PoolEvent) {
	switch e.Type {
	case event.ConnectionCreated:
		c.open.Add(1)
	case event.ConnectionClosed:
		c.open.Add(-1)
	case event.ConnectionCheckedOut:
		c.used.Add(1)
	case event.ConnectionCheckedIn:
		c.used.Add(-1)
	}
}
func (c *connection) Stats() sql.DBStats {
	open, used := max(int(c.open.Load()), 0), max(int(c.used.Load()), 0)
	return sql.DBStats{MaxOpenConnections: c.max, OpenConnections: open, InUse: used, Idle: max(open-used, 0)}
}
func (c *connection) Ping(ctx context.Context) error { return c.client.Ping(ctx, readpref.Primary()) }
func (c *connection) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return c.client.Disconnect(ctx)
}
func (c *connection) Read(ctx context.Context, fn func(ds.Reader) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(&reader{db: c.db})
}

type reader struct {
	db      *mongo.Database
	table   string
	columns []string
}

// 非固定结构的集合只采用部署者声明的字段，避免跨账号抽样推断类型。
func (r *reader) Describe(ctx context.Context, table string, columns []string) ([]bool, error) {
	list, err := r.db.ListCollectionSpecifications(ctx, bson.M{"name": table, "type": "collection"})
	if err != nil {
		return nil, err
	}
	if len(list) != 1 || list[0].Type != "collection" || list[0].Name != table {
		return nil, ds.ErrSchema
	}
	r.table, r.columns = table, columns
	return make([]bool, len(columns)), nil
}

// 数组和子文档不展开。用不可输出的字符标记不支持的值，交给公共行校验拒绝。
func text(key string) bson.M {
	return bson.M{"$convert": bson.M{"input": "$" + key, "to": "string", "onError": "\x00", "onNull": nil}}
}
func pipeline(in ds.Selection) mongo.Pipeline {
	stages := mongo.Pipeline{}
	if len(in.Where) != 0 {
		criteria := bson.A{}
		for _, w := range in.Where {
			criteria = append(criteria, bson.M{"$eq": bson.A{text(w.Key), bson.M{"$literal": w.Value}}})
		}
		stages = append(stages, bson.D{{Key: "$match", Value: bson.M{"$expr": bson.M{"$and": criteria}}}})
	}
	fields := bson.M{"_id": 0}
	for _, k := range in.Columns {
		fields[k] = bson.M{"$let": bson.M{"vars": bson.M{"v": text(k)}, "in": bson.M{"$cond": bson.A{bson.M{"$eq": bson.A{"$$v", nil}}, nil, bson.M{"$substrCP": bson.A{"$$v", 0, 4097}}}}}}
	}
	return append(stages, bson.D{{Key: "$sort", Value: bson.D{{Key: "_id", Value: 1}}}},
		bson.D{{Key: "$skip", Value: in.Offset}}, bson.D{{Key: "$limit", Value: in.Limit}}, bson.D{{Key: "$project", Value: fields}})
}
func (r *reader) Select(ctx context.Context, in ds.Selection, yield func([]sql.NullString) error) error {
	if in.Table == "" || in.Table != r.table || len(in.Columns) == 0 || in.Limit < 1 || in.Limit > 2001 || in.Offset < 0 {
		return ds.ErrSchema
	}
	for _, k := range in.Columns {
		if !slices.Contains(r.columns, k) {
			return ds.ErrSchema
		}
	}
	for _, f := range in.Where {
		if !slices.Contains(r.columns, f.Key) {
			return ds.ErrSchema
		}
	}
	opt := options.Aggregate().SetCollation(&options.Collation{Locale: "simple"}).SetAllowDiskUse(false).SetBatchSize(32)
	cur, err := r.db.Collection(in.Table).Aggregate(ctx, pipeline(in), opt)
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	data := make([]sql.NullString, len(in.Columns))
	for cur.Next(ctx) {
		for i, k := range in.Columns {
			v := cur.Current.Lookup(k)
			s, ok := v.StringValueOK()
			if !ok && v.Type != bson.TypeNull {
				return ds.ErrSchema
			}
			data[i] = sql.NullString{String: s, Valid: ok}
		}
		if err := yield(data); err != nil {
			return err
		}
	}
	return cur.Err()
}
