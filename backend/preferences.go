package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	dbx "github.com/t8y2/dbx/plugins/sdk/go/dbx-plugin-sdk"
)

// preferenceStore keeps UI state per connection (last query, result tab, saved queries,
// history) in a JSON file, because the plugin frame's localStorage does not survive a reopen.
type preferenceStore struct {
	mu     sync.Mutex
	path   string
	values map[string]map[string]string
}

func (s *preferenceStore) load() error {
	if s.values != nil {
		return nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	s.path = filepath.Join(dir, "dbx-plugin-mongo-sql", "preferences.json")
	s.values = map[string]map[string]string{}
	if b, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(b, &s.values)
	}
	return nil
}

func (s *preferenceStore) save() error {
	b, err := json.Marshal(s.values)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), "preferences-*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = os.Rename(name, s.path)
	}
	return err
}

// handle serves ui/preferences-get and ui/preferences-set (a null value deletes the key).
func (s *preferenceStore) handle(method string, v map[string]any) (any, *dbx.PluginError) {
	id := connectionID(v)
	if strings.TrimSpace(id) == "" {
		return nil, dbx.NewError(-32602, "connectionId is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, fail(err)
	}
	if method == "ui/preferences-set" {
		key := text(v["key"])
		if key == "" {
			return nil, dbx.NewError(-32602, "key is required")
		}
		if s.values[id] == nil {
			s.values[id] = map[string]string{}
		}
		if val, ok := v["value"].(string); ok {
			s.values[id][key] = val
		} else {
			delete(s.values[id], key)
		}
		if err := s.save(); err != nil {
			return nil, fail(err)
		}
	}
	out := map[string]string{}
	for k, val := range s.values[id] {
		out[k] = val
	}
	return map[string]any{"values": out}, nil
}
