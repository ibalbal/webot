package sqlite

import (
	"database/sql"
	"sort"
	"strconv"

	"github.com/openilink/openilink-hub/internal/store"
)

var routerConfigKeys = []string{
	store.RouterConfigKeyEnabled,
	store.RouterConfigKeyBaseURL,
	store.RouterConfigKeyAPIKey,
	store.RouterConfigKeyModel,
	store.RouterConfigKeyTimeoutMs,
	store.RouterConfigKeySystemPrompt,
}

func (db *DB) GetConfig(key string) (string, error) {
	var value string
	err := db.QueryRow("SELECT value FROM system_config WHERE key = ?", key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return value, err
}

func (db *DB) SetConfig(key, value string) error {
	now := db.now()
	_, err := db.Exec(`
		INSERT INTO system_config (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = ?, updated_at = ?`,
		key, value, now, value, now,
	)
	return err
}

func (db *DB) DeleteConfig(key string) error {
	_, err := db.Exec("DELETE FROM system_config WHERE key = ?", key)
	return err
}

func (db *DB) UpdateConfig(values map[string]string, deleteKeys []string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := tx.Exec(`INSERT INTO system_config (key,value,updated_at) VALUES (?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, key, values[key], db.now()); err != nil {
			return err
		}
	}
	for _, key := range deleteKeys {
		if _, err := tx.Exec(`DELETE FROM system_config WHERE key=?`, key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) ListConfigByPrefix(prefix string) (map[string]string, error) {
	rows, err := db.Query("SELECT key, value FROM system_config WHERE key LIKE ?", prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		result[k] = v
	}
	return result, rows.Err()
}

func (db *DB) GetRouterConfig() (*store.RouterConfig, error) {
	raw, err := db.ListConfigByPrefix(store.RouterConfigPrefix)
	if err != nil {
		return nil, err
	}
	cfg := &store.RouterConfig{
		Enabled:      raw[store.RouterConfigKeyEnabled] == "true",
		BaseURL:      raw[store.RouterConfigKeyBaseURL],
		APIKey:       raw[store.RouterConfigKeyAPIKey],
		Model:        raw[store.RouterConfigKeyModel],
		SystemPrompt: raw[store.RouterConfigKeySystemPrompt],
	}
	if ts := raw[store.RouterConfigKeyTimeoutMs]; ts != "" {
		if n, err := strconv.Atoi(ts); err == nil && n > 0 {
			cfg.TimeoutMs = n
		}
	}
	return cfg, nil
}

func (db *DB) SetRouterConfig(cfg *store.RouterConfig) error {
	if cfg == nil {
		return db.DeleteRouterConfig()
	}
	values := map[string]string{
		store.RouterConfigKeyEnabled: strconv.FormatBool(cfg.Enabled),
	}
	var deletes []string
	setOrDelete := func(key, value string) {
		if value == "" {
			deletes = append(deletes, key)
		} else {
			values[key] = value
		}
	}
	setOrDelete(store.RouterConfigKeyBaseURL, cfg.BaseURL)
	setOrDelete(store.RouterConfigKeyAPIKey, cfg.APIKey)
	setOrDelete(store.RouterConfigKeyModel, cfg.Model)
	setOrDelete(store.RouterConfigKeySystemPrompt, cfg.SystemPrompt)
	if cfg.TimeoutMs > 0 {
		values[store.RouterConfigKeyTimeoutMs] = strconv.Itoa(cfg.TimeoutMs)
	} else {
		deletes = append(deletes, store.RouterConfigKeyTimeoutMs)
	}
	return db.UpdateConfig(values, deletes)
}

func (db *DB) DeleteRouterConfig() error {
	return db.UpdateConfig(nil, routerConfigKeys)
}
