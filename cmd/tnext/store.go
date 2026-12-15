package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Activity struct {
	At     string `json:"at"`
	Kind   string `json:"kind"`
	Device string `json:"device"`
	Detail string `json:"detail"`
}

type Store struct {
	Favorites map[string]bool   `json:"favorites"`
	Notes     map[string]string `json:"notes"`
	MACs      map[string]string `json:"macs"`
	Activity  []Activity        `json:"activity"`
}

var (
	storeMu   sync.Mutex
	store     *Store
	storePath string
)

func initStore(path string) error {
	storePath = path
	store = &Store{Favorites: map[string]bool{}, Notes: map[string]string{}, MACs: map[string]string{}}
	b, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(b, store)
	}
	if store.Favorites == nil {
		store.Favorites = map[string]bool{}
	}
	if store.Notes == nil {
		store.Notes = map[string]string{}
	}
	if store.MACs == nil {
		store.MACs = map[string]string{}
	}
	if store.Activity == nil {
		store.Activity = []Activity{}
	}
	return nil
}

func currentStore() *Store {
	storeMu.Lock()
	defer storeMu.Unlock()
	return store
}

func saveStoreLocked() error {
	b, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(storePath), 0o755); err != nil {
		return err
	}
	tmp := storePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, storePath)
}

func mutateStore(fn func(*Store)) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	fn(store)
	return saveStoreLocked()
}

func addActivity(kind, device, detail string) {
	_ = mutateStore(func(s *Store) {
		s.Activity = append([]Activity{{At: time.Now().Format(time.RFC3339), Kind: kind, Device: device, Detail: detail}}, s.Activity...)
		if len(s.Activity) > 80 {
			s.Activity = s.Activity[:80]
		}
	})
}
