package update

import (
	"encoding/json"
	"testing"
)

// Copies out there read every future list, so a field they don't know yet
// has to be skipped, not break them.
func TestListReadsFieldsItDoesntKnow(t *testing.T) {
	data := []byte(`{
		"version": "v0.1.1",
		"later": "added later",
		"files": {
			"windows/amd64": {"name": "crayonkat-windows-amd64.exe", "size": 8123456, "sha256": "3f9a", "arch": "x86"}
		}
	}`)

	var list List
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatalf("read list: %v", err)
	}

	if list.Version != "v0.1.1" {
		t.Errorf("version = %q, want v0.1.1", list.Version)
	}
	want := File{Name: "crayonkat-windows-amd64.exe", Size: 8123456, SHA256: "3f9a"}
	if got := list.Files["windows/amd64"]; got != want {
		t.Errorf("windows/amd64 = %+v, want %+v", got, want)
	}
}
