package sqlite

import (
	"encoding/json"
	"github.com/openilink/openilink-hub/internal/store/aicontrolsql"
)

func (db *DB) LoadAIControlState() (int64, json.RawMessage, error) { return aicontrolsql.Load(db.DB) }
func (db *DB) SaveAIControlState(v int64, p json.RawMessage) (bool, error) {
	return aicontrolsql.Save(db.DB, false, v, p)
}
