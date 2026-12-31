package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// draftsName is the file with the owner's unsent text inside the data directory. It is not in the
// database, because it is no message and changes with every key.
const draftsName = "drafts.json"

// Draft is text that was not sent yet. To and Title belong to a new thread, ReplyTo to an answer.
// Except names who does not get a message to everybody.
type Draft struct {
	To      []string `json:"to,omitempty"`
	Except  []string `json:"except,omitempty"`
	Title   string   `json:"title,omitempty"`
	ReplyTo int64    `json:"reply_to,omitempty"`
	Body    string   `json:"body,omitempty"`
}

// Empty says that nothing would be lost without the draft. A selection of recipients alone is not
// worth keeping.
func (d Draft) Empty() bool { return d.Title == "" && d.Body == "" }

// Drafts returns the saved drafts by key. The keys belong to the caller.
func (s *Store) Drafts() (map[string]Draft, error) {
	path := filepath.Join(s.dir, draftsName)
	drafts := map[string]Draft{}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return drafts, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &drafts); err != nil {
		return nil, fmt.Errorf("%s cannot be read, repair or remove it: %w", path, err)
	}
	return drafts, nil
}

// SaveDrafts stores the changed drafts and removes the empty ones. The others in the file stay, so
// that two running apps keep each other's text.
func (s *Store) SaveDrafts(changed map[string]Draft) error {
	drafts, err := s.Drafts()
	if err != nil {
		return err
	}
	for key, d := range changed {
		if d.Empty() {
			delete(drafts, key)
		} else {
			drafts[key] = d
		}
	}
	raw, err := json.MarshalIndent(drafts, "", "  ")
	if err != nil {
		return err
	}
	// A rename replaces the file in one step, so an interrupted write never loses the old text.
	path := filepath.Join(s.dir, draftsName)
	if err := os.WriteFile(path+".new", raw, 0o600); err != nil {
		return explain(s.dir, err)
	}
	return explain(s.dir, os.Rename(path+".new", path))
}
