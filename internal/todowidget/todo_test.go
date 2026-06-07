package todowidget

import (
	"encoding/json"
	"testing"
)

func TestParseAndEncodePreservesUnknownFields(t *testing.T) {
	doc, err := Parse([]byte(`[{"content":"finish quarry task","done":false,"color":"red","originalIndex":4}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Entries) != 1 {
		t.Fatalf("entries = %d", len(doc.Entries))
	}
	doc.Entries[0].SetMetadata(Metadata{
		Version:     MetadataVersion,
		TodoID:      "todo_test",
		RawEventID:  "raw_test",
		ItemID:      "item_test",
		ContentHash: doc.Entries[0].ContentHash(),
	})
	encoded, err := doc.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &entries); err != nil {
		t.Fatal(err)
	}
	if string(entries[0]["color"]) != `"red"` {
		t.Fatalf("unknown color field not preserved: %s", entries[0]["color"])
	}
	if string(entries[0]["originalIndex"]) != `4` {
		t.Fatalf("unknown originalIndex field not preserved: %s", entries[0]["originalIndex"])
	}
	if _, ok := entries[0]["qnotesd"]; !ok {
		t.Fatal("metadata missing")
	}
}

func TestParseRejectsMalformedShape(t *testing.T) {
	if _, err := Parse([]byte(`{"content":"not an array"}`)); err == nil {
		t.Fatal("expected top-level object rejection")
	}
	if _, err := Parse([]byte(`[{"content":42,"done":false}]`)); err == nil {
		t.Fatal("expected non-string content rejection")
	}
	if _, err := Parse([]byte(`[{"content":"task","done":"no"}]`)); err == nil {
		t.Fatal("expected non-bool done rejection")
	}
}
