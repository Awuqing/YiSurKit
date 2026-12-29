package main

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"

	"github.com/Awuqing/YiSurKit/server/pkg/platform"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
	"github.com/Awuqing/YiSurKit/server/pkg/storage"
	"gorm.io/gorm"
)

type Favorite struct {
	UserID string `gorm:"primaryKey" json:"-"`
	Label  string `gorm:"primaryKey" json:"label"`
}

func (Favorite) TableName() string { return "sample_favorites" }

type AddFavorite struct {
	Label string `json:"label"`
}
type Favorites struct {
	Labels []string `json:"labels"`
}

type favoritesService struct{ db *gorm.DB }

func newFavorites() platform.Plugin {
	svc := &favoritesService{}
	return platform.Plugin{
		Key: "favorites", Title: "个人收藏", Version: "1.0.0",
		Permissions: []p.Permission{{Key: "favorites.use", Name: "管理个人收藏"}},
		APIs: []platform.API{
			platform.Handle("MyFavorites", "GET", "/items", "favorites.use", "我的收藏", svc.list),
			platform.Handle("AddFavorite", "POST", "/items", "favorites.use", "添加收藏", svc.add),
		},
		Schema: func(d storage.Dialect) []storage.Migration {
			table := "CREATE TABLE sample_favorites(user_id VARCHAR(128) NOT NULL,label VARCHAR(120) NOT NULL,PRIMARY KEY(user_id,label))"
			if d == storage.MySQL {
				table += " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin"
			}
			return []storage.Migration{{Version: 1, SQL: table + ";"}}
		},
		Start: func(_ context.Context, s platform.Services) error {
			db, err := openORM(s.DB)
			svc.db = db
			return err
		},
	}
}
func (s *favoritesService) list(c platform.Call, _ p.Empty) (Favorites, error) {
	out := Favorites{Labels: []string{}}
	err := s.db.WithContext(c).Model(&Favorite{}).Where("user_id = ?", c.Actor.User.ID).Order("label ASC").Limit(100).Pluck("label", &out.Labels).Error
	return out, err
}
func (s *favoritesService) add(c platform.Call, in AddFavorite) (p.Empty, error) {
	label := strings.TrimSpace(in.Label)
	if label == "" || utf8.RuneCountInString(label) > 120 || strings.ContainsRune(label, 0) {
		return p.Empty{}, platform.Invalid("label")
	}
	id := c.Actor.User.ID
	return p.Empty{}, c.Write(id, func(tx *sql.Tx) error {
		err := inTx(c, s.db, tx).Create(&Favorite{UserID: id, Label: label}).Error
		if storage.IsUniqueViolation(err) {
			return platform.Conflict()
		}
		return err
	})
}
