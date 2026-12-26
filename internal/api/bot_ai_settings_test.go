package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type botAIWriteFailure struct{ store.Store }

func (botAIWriteFailure) UpdateBotAIEnabled(string, bool) error {
	return errors.New("test database unavailable")
}

func (botAIWriteFailure) UpdateBotAIModel(string, string) error {
	return errors.New("test database unavailable")
}

func TestOfflineBotAISettingsPersistWithoutManager(t *testing.T) {
	for _, failWrites := range []bool{false, true} {
		name := "available"
		if failWrites {
			name = "database-failure"
		}
		t.Run(name, func(t *testing.T) {
			db, err := sqlite.Open(filepath.Join(t.TempDir(), "settings.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			u, err := db.CreateUserFull("offline-ai", "", "Offline AI", "hashed", store.RoleAdmin)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.UpdateUserStatus(u.ID, store.StatusActive); err != nil {
				t.Fatal(err)
			}
			token, err := auth.CreateSession(db, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			b, err := db.CreateBot(u.ID, "Offline settings", "test", "", json.RawMessage(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			var settingsStore store.Store = db
			if failWrites {
				settingsStore = botAIWriteFailure{Store: db}
			}
			// No running Manager: these are valid settings for the next start.
			s := &Server{Store: settingsStore, Config: &config.Config{RPOrigin: "http://localhost"}}
			handler := s.Handler()
			for _, test := range []struct {
				path, body string
				enabled    bool
				model      string
			}{
				{"ai", `{"enabled":true}`, true, ""},
				{"ai_model", `{"model":"custom-model"}`, true, "custom-model"},
				{"ai", `{"enabled":false}`, false, "custom-model"},
				{"ai_model", `{"model":""}`, false, ""},
			} {
				req := httptest.NewRequest(http.MethodPut, "/api/bots/"+b.ID+"/"+test.path, bytes.NewBufferString(test.body))
				req.Header.Set("Content-Type", "application/json")
				req.AddCookie(&http.Cookie{Name: "session", Value: token})
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				want := http.StatusOK
				if failWrites {
					want = http.StatusInternalServerError
				}
				if w.Code != want {
					t.Fatalf("%s: got status %d, want %d", test.path, w.Code, want)
				}
				persisted, err := db.GetBot(b.ID)
				if err != nil {
					t.Fatal(err)
				}
				if failWrites {
					if persisted.AIEnabled || persisted.AIModel != "" {
						t.Fatal("failed write changed persisted bot settings")
					}
				} else if persisted.AIEnabled != test.enabled || persisted.AIModel != test.model {
					t.Fatal("offline settings were not persisted")
				}
			}
		})
	}
}
