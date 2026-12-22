package binding

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/arketov/iterion/pkg/store"
)

// fileHead is read before everything else: a file of a newer version is not
// parsed any further.
type fileHead struct {
	Version *int `json:"version"`
}

type fileDoc struct {
	Version  int               `json:"version"`
	Bindings []json.RawMessage `json:"bindings"`
}

// loadFile reads the binding file. A missing or empty file is an empty store.
// Every other failure is ErrFileUnreadable (the cause, with the path, only
// behind Unwrap) and the file is left alone. Identifiers are read straight
// into int64, never through a floating-point number, so 9007199254740991
// survives; a fraction or an exponent in an identifier is a parse failure.
func loadFile(path string) (map[string]*entry, error) {
	data, err := readFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]*entry{}, nil
		}
		return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("read %s: %w", path, err))
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]*entry{}, nil
	}
	var head fileHead
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("parse %s: %w", path, err))
	}
	if head.Version == nil {
		return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("parse %s: no format version", path))
	}
	if *head.Version > FileVersion {
		e := newerVersionError(*head.Version)
		e.cause = fmt.Errorf("%s has format version %d", path, *head.Version)
		return nil, e
	}
	if *head.Version == 1 {
		// There is no migration: the v1 record has no rules and no maps by
		// column name, and reading it would give a binding that looks set up
		// and does nothing.
		e := olderVersionError(*head.Version)
		e.cause = fmt.Errorf("%s has format version %d", path, *head.Version)
		return nil, e
	}
	if *head.Version < FileVersion {
		return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("parse %s: format version %d", path, *head.Version))
	}
	var doc fileDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("parse %s: %w", path, err))
	}
	known := make(map[string]bool)
	for _, n := range FieldNames() {
		known[n] = true
	}
	recs := make(map[string]*entry, len(doc.Bindings))
	for i, raw := range doc.Bindings {
		var b Binding
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("parse %s: binding %d: %w", path, i, err))
		}
		b.normalize()
		if err := b.CheckInvariants(); err != nil {
			return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("%s: binding %d: %w", path, i, err))
		}
		if _, dup := recs[b.TeamID]; dup {
			return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("%s: key %q appears twice", path, b.TeamID))
		}
		e := &entry{b: b}
		var all map[string]json.RawMessage
		if err := json.Unmarshal(raw, &all); err != nil {
			return nil, wrapErr(ErrFileUnreadable, fmt.Errorf("parse %s: binding %d: %w", path, i, err))
		}
		for k, v := range all {
			if !known[k] {
				if e.extra == nil {
					e.extra = map[string]json.RawMessage{}
				}
				e.extra[k] = v
			}
		}
		recs[b.TeamID] = e
	}
	return recs, nil
}

// readFile reads the file without the cross-process lock. The writer replaces
// the file by a rename, which is atomic, but on Windows a reader that opens the
// file at that very moment can be refused (a sharing violation); the refusal
// is transient, so a few short retries keep a read from reporting an
// unreadable file that is only being replaced. A missing file is final.
func readFile(path string) ([]byte, error) {
	var err error
	for attempt := 0; attempt < 50; attempt++ {
		var data []byte
		data, err = os.ReadFile(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return data, err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, err
}

// writeFile writes the records atomically: a temporary file next to the file,
// synced and renamed over (the shared helper retries a rename another handle
// holds on Windows). The records go in the order of their creation, then by
// key; a record keeps the fields it has that this build does not know.
func writeFile(path string, recs map[string]*entry) error {
	list := make([]*entry, 0, len(recs))
	for _, e := range recs {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].b, list[j].b
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.TeamID < b.TeamID
	})
	doc := fileDoc{Version: FileVersion, Bindings: make([]json.RawMessage, 0, len(list))}
	for _, e := range list {
		raw, err := json.Marshal(e.b)
		if err != nil {
			return fmt.Errorf("binding: encode %q: %w", e.b.TeamID, err)
		}
		if len(e.extra) > 0 {
			var all map[string]json.RawMessage
			if err := json.Unmarshal(raw, &all); err != nil {
				return fmt.Errorf("binding: encode %q: %w", e.b.TeamID, err)
			}
			for k, v := range e.extra {
				all[k] = v
			}
			if raw, err = json.Marshal(all); err != nil {
				return fmt.Errorf("binding: encode %q: %w", e.b.TeamID, err)
			}
		}
		doc.Bindings = append(doc.Bindings, raw)
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("binding: encode the file: %w", err)
	}
	data = append(data, '\n')
	if err := store.WriteFileAtomic(path, data, 0o644); err != nil {
		return fmt.Errorf("binding: write %s: %w", path, err)
	}
	return nil
}
