package platform

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Awuqing/YiSurKit/server/pkg/identity"
	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

type configState struct {
	Value json.RawMessage `json:"value"`
	Nodes []p.DictNode    `json:"nodes,omitempty"`
}

func nodesFor(c *request, db reader, key string) ([]p.DictNode, error) {
	var text string
	err := db.QueryRowContext(c.ctx(), "SELECT payload FROM kit_dictionary_meta WHERE config_key=?", key).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v []p.DictNode
	err = json.Unmarshal([]byte(text), &v)
	return v, err
}
func updateNodes(c *request, tx *sql.Tx, key string, data json.RawMessage, nodes []p.DictNode) error {
	if nodes == nil {
		old, err := nodesFor(c, tx, key)
		if err != nil || len(old) == 0 {
			return err
		}
		var values map[string]string
		if json.Unmarshal(data, &values) != nil {
			return bad("dictionary")
		}
		active, err := flatDictionary(old)
		if err != nil {
			return err
		}
		var visible map[string]string
		if err = json.Unmarshal(active, &visible); err != nil {
			return err
		}
		for _, v := range old {
			if _, enabled := visible[v.Key]; !enabled {
				nodes = append(nodes, v)
				continue
			}
			if text, ok := values[v.Key]; ok {
				v.Label = text
				nodes = append(nodes, v)
				delete(values, v.Key)
			}
		}
		for k, v := range values {
			nodes = append(nodes, p.DictNode{Key: k, Label: v, Enabled: true})
		}
		if _, err := flatDictionary(nodes); err != nil {
			return fail(409, "dictionary_tree_conflict", "请先在层级设置中调整相关选项")
		}
	}
	if _, err := tx.ExecContext(c.ctx(), "DELETE FROM kit_dictionary_meta WHERE config_key=?", key); err != nil {
		return err
	}
	_, err := tx.ExecContext(c.ctx(), "INSERT INTO kit_dictionary_meta VALUES(?,?)", key, encoded(nodes))
	return err
}
func configSnapshot(c *request, db reader, kind, key string) (string, error) {
	if c.s.controls() == nil {
		return "", nil
	}
	var snap configState
	var data string
	err := db.QueryRowContext(c.ctx(), `SELECT value FROM kit_config WHERE kind=? AND "key"=?`, kind, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return "null", nil
	}
	if err != nil {
		return "", err
	}
	snap.Value = json.RawMessage(data)
	if kind == "dictionary" {
		snap.Nodes, err = nodesFor(c, db, key)
		if err != nil {
			return "", err
		}
	}
	return encoded(snap), nil
}
func recordConfig(c *request, tx *sql.Tx, kind, key string, revision int64, before, after string) error {
	id := identity.ID()
	box := c.s.controls().box
	ref := kind + "/" + key + "/" + id
	left, err := box.Seal([]byte(before), ref+"/before")
	if err != nil {
		return err
	}
	right, err := box.Seal([]byte(after), ref+"/after")
	if err != nil {
		return err
	}
	if err = identity.Updated(tx.ExecContext(c.ctx(), "UPDATE kit_config_epoch SET revision=revision+1 WHERE id=1")); err != nil {
		return err
	}
	_, err = tx.ExecContext(c.ctx(), "INSERT INTO kit_config_log VALUES(?,?,?,?,?,?,?,?,?)", id, kind, key, c.op.Name, revision, c.login.UserID, c.now(), left, right)
	return err
}
func dropConfig(c *request, tx *sql.Tx, kind, key string, rev int64) error {
	before, err := configSnapshot(c, tx, kind, key)
	if err != nil {
		return err
	}
	if err = identity.Updated(tx.ExecContext(c.ctx(), `DELETE FROM kit_config WHERE kind=? AND "key"=? AND revision=?`, kind, key, rev)); err != nil {
		return err
	}
	if c.s.controls() == nil {
		return nil
	}
	if kind == "dictionary" {
		if _, err = tx.ExecContext(c.ctx(), "DELETE FROM kit_dictionary_meta WHERE config_key=?", key); err != nil {
			return err
		}
	}
	return recordConfig(c, tx, kind, key, rev+1, before, "null")
}

const configRecords = `SELECT l.id,l.kind,l.config_key,l.action,l.revision,u.display_name,l.created_at FROM kit_config_log l JOIN users u ON u.id=l.actor WHERE `

func scanRecord(r scanner) (v p.ConfigRecord, err error) {
	err = r.Scan(&v.ID, &v.Kind, &v.Key, &v.Action, &v.Revision, &v.Editor, &v.Time)
	return
}
func configHistory(c *request, in p.ConfigFilter) (out p.ConfigHistory, err error) {
	q := configRecords + "1=1"
	var args []any
	if in.Kind != "" {
		q += " AND l.kind=?"
		args = append(args, in.Kind)
	}
	if in.Key != "" {
		q += " AND l.config_key=?"
		args = append(args, in.Key)
	}
	out.Items, out.Total, err = page(c, in.Page, q+" ORDER BY l.created_at DESC,l.revision DESC,l.id", args, scanRecord)
	return
}
func loadDiff(c *request, db reader) (v p.ConfigDiff, err error) {
	id := c.path("id")
	v.Record, err = scanRecord(db.QueryRowContext(c.ctx(), configRecords+"l.id=?", id))
	if err != nil {
		return
	}
	kind, key := v.Record.Kind, v.Record.Key
	var left, right string
	if err = db.QueryRowContext(c.ctx(), "SELECT previous_data,updated_data FROM kit_config_log WHERE id=?", id).Scan(&left, &right); err != nil {
		return
	}
	ref := kind + "/" + key + "/" + id
	box := c.s.controls().box
	v.Before, err = box.Open(left, ref+"/before")
	if err != nil {
		return
	}
	v.After, err = box.Open(right, ref+"/after")
	if err != nil {
		return
	}
	if kind == "site" {
		err = db.QueryRowContext(c.ctx(), "SELECT revision FROM kit_site WHERE id=1").Scan(&v.Current)
	} else {
		err = db.QueryRowContext(c.ctx(), `SELECT COALESCE(MAX(revision),0) FROM kit_config WHERE kind=? AND "key"=?`, kind, key).Scan(&v.Current)
	}
	return
}
func configDiff(c *request, _ p.Empty) (p.ConfigDiff, error) { return loadDiff(c, c.s.db) }
func restoreConfig(c *request, in p.ConfigRestore) (p.Empty, error) {
	if err := c.confirmedLogin(); err != nil {
		return p.Empty{}, err
	}
	if in.Side != "before" && in.Side != "after" {
		return p.Empty{}, bad("side")
	}
	v, err := mutate(c, nil, c.path("id"), func(tx *sql.Tx) (p.Empty, error) {
		var out p.Empty
		snap, err := loadDiff(c, tx)
		if err != nil {
			return out, err
		}
		if in.Revision != snap.Current {
			return out, conflict
		}
		selected := snap.Before
		if in.Side == "after" {
			selected = snap.After
		}
		if string(selected) == "null" {
			return out, bad("version")
		}
		if snap.Record.Kind == "site" {
			var v p.SiteControls
			if err = json.Unmarshal(selected, &v); err != nil {
				return out, err
			}
			v.Revision = in.Revision
			_, err = writeSite(c, tx, v)
			return out, err
		}
		var data configState
		if err = json.Unmarshal(selected, &data); err != nil {
			return out, err
		}
		if snap.Record.Kind == "dictionary" && data.Nodes == nil {
			data.Nodes = flatNodes(data.Value)
		}
		_, err = saveConfigValue(c, tx, snap.Record.Kind, snap.Record.Key, p.ConfigChange{Revision: in.Revision, Value: data.Value}, data.Nodes)
		return out, err
	})
	if err == nil {
		c.s.controls().checked.Store(-1)
	}
	return v, err
}
func flatNodes(data json.RawMessage) []p.DictNode {
	var values map[string]string
	if json.Unmarshal(data, &values) != nil {
		return nil
	}
	var nodes []p.DictNode
	for k, v := range values {
		nodes = append(nodes, p.DictNode{Key: k, Label: v, Enabled: true})
	}
	slices.SortFunc(nodes, func(a, b p.DictNode) int { return strings.Compare(a.Key, b.Key) })
	for i := range nodes {
		nodes[i].Position = i + 1
	}
	return nodes
}
func flatDictionary(nodes []p.DictNode) (json.RawMessage, error) {
	if len(nodes) < 1 || len(nodes) > 500 {
		return nil, bad("dictionary")
	}
	keys := map[string]p.DictNode{}
	for _, v := range nodes {
		if !validKey(v.Key) || keys[v.Key].Key != "" || !textOK(v.Label, 128) || v.Position < 0 || v.Position > 99999 {
			return nil, bad("dictionary")
		}
		keys[v.Key] = v
	}
	values := map[string]string{}
	for _, v := range nodes {
		active := v.Enabled
		for parent, depth := v.Parent, 1; parent != ""; depth++ {
			item, ok := keys[parent]
			if !ok || depth >= 16 {
				return nil, bad("parent")
			}
			active = active && item.Enabled
			parent = item.Parent
		}
		if active {
			values[v.Key] = v.Label
		}
	}
	if len(values) == 0 {
		return nil, bad("dictionary")
	}
	return json.RawMessage(encoded(values)), nil
}
func dictionaryTree(c *request, _ p.Empty) (out p.DictionaryTree, err error) {
	key := c.path("key")
	var raw string
	if err = c.s.db.QueryRowContext(c.ctx(), `SELECT value,revision FROM kit_config WHERE kind='dictionary' AND "key"=?`, key).Scan(&raw, &out.Revision); err != nil {
		return
	}
	out.Nodes, err = nodesFor(c, c.s.db, key)
	if err == nil && out.Nodes == nil {
		out.Nodes = flatNodes(json.RawMessage(raw))
	}
	slices.SortStableFunc(out.Nodes, func(a, b p.DictNode) int {
		if a.Position == b.Position {
			return strings.Compare(a.Key, b.Key)
		}
		return a.Position - b.Position
	})
	return
}
func saveDictionaryTree(c *request, v p.DictionaryTree) (p.DictionaryTree, error) {
	key := c.path("key")
	data, err := flatDictionary(v.Nodes)
	if err != nil {
		return v, err
	}
	return mutate(c, nil, key, func(tx *sql.Tx) (p.DictionaryTree, error) {
		saved, err := saveConfigValue(c, tx, "dictionary", key, p.ConfigChange{Revision: v.Revision, Value: data}, v.Nodes)
		v.Revision = saved.Revision
		return v, err
	})
}
