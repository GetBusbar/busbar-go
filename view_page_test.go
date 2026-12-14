package busbar

import (
	"encoding/json"
	"testing"
)

func TestViewPagePreservesWideAsOf(t *testing.T) {
	const timestamp uint64 = 1793836800123
	var page ViewPage
	if err := json.Unmarshal([]byte(`{"as_of":1793836800123}`), &page); err != nil {
		t.Fatal(err)
	}
	if page.AsOf != timestamp {
		t.Errorf("as_of = %d, want %d", page.AsOf, timestamp)
	}
}
