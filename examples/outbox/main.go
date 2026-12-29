// 使用临时 SQLite 演示同事务入队、接收端幂等写入和 app.Worker 停机。
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/Awuqing/YiSurKit/server/pkg/app"
	"github.com/Awuqing/YiSurKit/server/pkg/outbox"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "kit-outbox-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	db, err := storage.Open(ctx, filepath.Join(dir, "demo.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err = storage.Migrate(ctx, db, "demo", storage.Migration{Version: 1, SQL: `CREATE TABLE notes(id TEXT PRIMARY KEY, body TEXT);
        CREATE TABLE received(event_key TEXT PRIMARY KEY, body BLOB)`}); err != nil {
		return err
	}
	q, err := outbox.Open(ctx, db, "notes.created", outbox.Options{})
	if err != nil {
		return err
	}

	err = storage.Write(ctx, db, func(tx *sql.Tx) error {
		const id, body = "note-42", "hello"
		if _, err := tx.ExecContext(ctx, "INSERT INTO notes VALUES(?,?)", id, body); err != nil {
			return err
		}
		return q.Enqueue(ctx, tx, id, []byte(body))
	})
	if err != nil {
		return err
	}

	service := app.New()
	service.Worker(func(ctx context.Context) error {
		return q.Run(ctx, func(call context.Context, msg outbox.Message) error {
			// 本地模拟接收端。真实接收端也应将去重和副作用放在同一事务内。
			_, err := db.ExecContext(call, "INSERT INTO received VALUES(?,?) ON CONFLICT(event_key) DO NOTHING", msg.Key, msg.Payload)
			if err == nil {
				stop()
			} // 示例只处理一条，常驻服务由宿主控制停止。
			return err
		})
	})
	if err = service.Run(ctx); err != nil {
		return err
	}
	var key, state string
	if err = db.QueryRow(`SELECT r.event_key,q.state FROM received r JOIN kit_outbox q ON q.event_key=r.event_key
        WHERE q.topic='notes.created' AND q.state='sent'`).Scan(&key, &state); err != nil {
		return err
	}
	fmt.Println(key, state)
	return nil
}
