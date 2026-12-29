package platform

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"image/png"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

const avatarSchema = `CREATE TABLE kit_avatars (
 user_id VARCHAR(128) PRIMARY KEY,picture TEXT NOT NULL,revision BIGINT NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);`

func readAvatar(c *request, _ p.Empty) (v p.Avatar, err error) {
	err = c.s.db.QueryRowContext(c.ctx(), "SELECT picture,revision FROM kit_avatars WHERE user_id=?", c.login.UserID).Scan(&v.Data, &v.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}
func saveAvatar(c *request, v p.Avatar) (p.Avatar, error) {
	const prefix = "data:image/png;base64,"
	if v.Revision < 0 {
		return v, bad("revision")
	}
	if v.Data != "" {
		if !validLogo(v.Data) {
			return v, bad("avatar")
		}
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v.Data, prefix))
		if err != nil {
			return v, bad("avatar")
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds().Dx() > 160 || img.Bounds().Dy() > 160 {
			return v, bad("avatar")
		}
		// 输出重新编码的图像，去掉原文件元数据。
		var canonical bytes.Buffer
		if png.Encode(&canonical, img) != nil || canonical.Len() > 45000 {
			return v, bad("avatar")
		}
		v.Data = prefix + base64.StdEncoding.EncodeToString(canonical.Bytes())
	}
	return mutate(c, nil, c.login.UserID, func(tx *sql.Tx) (p.Avatar, error) {
		var res sql.Result
		var err error
		if v.Revision == 0 {
			res, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_avatars(user_id,picture,revision) VALUES(?,?,1)", c.login.UserID, v.Data)
		} else {
			res, err = tx.ExecContext(c.ctx(), "UPDATE kit_avatars SET picture=?,revision=revision+1 WHERE user_id=? AND revision=?", v.Data, c.login.UserID, v.Revision)
		}
		v.Revision++
		return v, revisionUpdated(res, err)
	})
}
