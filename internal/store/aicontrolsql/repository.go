package aicontrolsql

import (
	"database/sql"
	"encoding/json"
)

func Load(db *sql.DB) (int64, json.RawMessage, error) {
	var v int64
	var payload string
	err := db.QueryRow("SELECT version,payload FROM ai_control_state WHERE id=1").Scan(&v, &payload)
	if err == sql.ErrNoRows {
		return 0, nil, nil
	}
	return v, json.RawMessage(payload), err
}
func Save(db *sql.DB, postgres bool, expected int64, payload json.RawMessage) (bool, error) {
	var result sql.Result
	var err error
	if expected == 0 {
		q := "INSERT INTO ai_control_state(id,version,payload) VALUES(1,1,?) ON CONFLICT(id) DO NOTHING"
		if postgres {
			q = "INSERT INTO ai_control_state(id,version,payload) VALUES(1,1,$1) ON CONFLICT(id) DO NOTHING"
		}
		result, err = db.Exec(q, string(payload))
	} else {
		q := "UPDATE ai_control_state SET version=version+1,payload=? WHERE id=1 AND version=?"
		if postgres {
			q = "UPDATE ai_control_state SET version=version+1,payload=$1 WHERE id=1 AND version=$2"
		}
		result, err = db.Exec(q, string(payload), expected)
	}
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
