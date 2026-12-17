package busbar

import (
	"encoding/json"
	"testing"
)

func TestCacheFlushOptionalModuleRoundTrip(t *testing.T) {
	for _, body := range []string{`{}`, `{"module":"keys"}`} {
		var request FlushCacheReq
		if err := json.Unmarshal([]byte(body), &request); err != nil {
			t.Fatal(err)
		}
		requireUnionJSON(t, request, body)
	}
}
