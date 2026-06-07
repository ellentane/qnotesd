package todowidget

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
)

const MetadataVersion = 1

type Metadata struct {
	Version     int    `json:"version"`
	TodoID      string `json:"todo_id"`
	RawEventID  string `json:"raw_event_id"`
	ItemID      string `json:"item_id"`
	ContentHash string `json:"content_hash"`
}

type Entry struct {
	Index       int
	Content     string
	Done        bool
	Metadata    *Metadata
	fields      map[string]json.RawMessage
	needsEncode bool
	removed     bool
}

type Document struct {
	Entries []Entry
}

func Parse(data []byte) (*Document, error) {
	var rawEntries []map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawEntries); err != nil {
		return nil, err
	}
	doc := &Document{Entries: make([]Entry, 0, len(rawEntries))}
	for i, fields := range rawEntries {
		contentRaw, ok := fields["content"]
		if !ok {
			return nil, fmt.Errorf("todo entry %d missing content", i)
		}
		var content string
		if err := json.Unmarshal(contentRaw, &content); err != nil {
			return nil, fmt.Errorf("todo entry %d content: %w", i, err)
		}
		var done bool
		if doneRaw, ok := fields["done"]; ok {
			if err := json.Unmarshal(doneRaw, &done); err != nil {
				return nil, fmt.Errorf("todo entry %d done: %w", i, err)
			}
		}
		var metadata *Metadata
		if metaRaw, ok := fields["qnotesd"]; ok {
			var parsed Metadata
			if err := json.Unmarshal(metaRaw, &parsed); err != nil {
				return nil, fmt.Errorf("todo entry %d qnotesd: %w", i, err)
			}
			if parsed.Version == MetadataVersion && parsed.TodoID != "" {
				metadata = &parsed
			}
		}
		doc.Entries = append(doc.Entries, Entry{
			Index:    i,
			Content:  content,
			Done:     done,
			Metadata: metadata,
			fields:   cloneFields(fields),
		})
	}
	return doc, nil
}

func (d *Document) Encode() ([]byte, error) {
	rawEntries := make([]map[string]json.RawMessage, 0, len(d.Entries))
	for i := range d.Entries {
		entry := &d.Entries[i]
		if entry.removed {
			continue
		}
		fields := cloneFields(entry.fields)
		content, err := json.Marshal(entry.Content)
		if err != nil {
			return nil, err
		}
		done, err := json.Marshal(entry.Done)
		if err != nil {
			return nil, err
		}
		fields["content"] = content
		fields["done"] = done
		if entry.Metadata != nil {
			meta, err := json.Marshal(entry.Metadata)
			if err != nil {
				return nil, err
			}
			fields["qnotesd"] = meta
		}
		rawEntries = append(rawEntries, fields)
	}
	return json.MarshalIndent(rawEntries, "", "  ")
}

func (d *Document) NeedsEncode() bool {
	for i := range d.Entries {
		if d.Entries[i].needsEncode {
			return true
		}
	}
	return false
}

func WriteIfUnchanged(path string, original []byte, doc *Document) (bool, error) {
	current, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(current, original) {
		return false, nil
	}
	encoded, err := doc.Encode()
	if err != nil {
		return false, err
	}
	encoded = append(encoded, '\n')
	return true, os.WriteFile(path, encoded, 0o644)
}

func (e *Entry) ContentHash() string {
	return SHA256Hex(e.Content)
}

func (e *Entry) LinkID(sourcePath string) string {
	if e.Metadata != nil && e.Metadata.TodoID != "" {
		return e.Metadata.TodoID
	}
	return TemporaryTodoID(sourcePath, e.Index, e.ContentHash(), e.Done)
}

func (e *Entry) SetMetadata(metadata Metadata) {
	e.Metadata = &metadata
	e.needsEncode = true
}

func (e *Entry) SetDone(done bool) {
	if e.Done == done {
		return
	}
	e.Done = done
	e.needsEncode = true
}

func (e *Entry) MarkRemoved() {
	e.removed = true
	e.needsEncode = true
}

func (e Entry) HasItemID(itemID string) bool {
	return e.Metadata != nil && e.Metadata.ItemID == itemID
}

func SHA256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func TemporaryTodoID(sourcePath string, index int, contentHash string, done bool) string {
	sum := sha256.Sum256([]byte(sourcePath + "\x00" + strconv.Itoa(index) + "\x00" + contentHash + "\x00" + strconv.FormatBool(done)))
	return "todo_" + hex.EncodeToString(sum[:16])
}

func cloneFields(in map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(in))
	for key, value := range in {
		if value == nil {
			out[key] = nil
			continue
		}
		copied := make([]byte, len(value))
		copy(copied, value)
		out[key] = copied
	}
	return out
}
