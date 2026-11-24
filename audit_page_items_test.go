package busbar

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAuditPagePreservesItemsArrayShape(t *testing.T) {
	for _, tc := range []struct {
		items    string
		wantNil  bool
		wantSize int
	}{{"null", true, 0}, {"[]", false, 0}, {`[{"action":"old"},{"scheme":2}]`, false, 2}} {
		reply, err := ParseGetAuditResponse(&http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"items":` + tc.items + `}`)),
		})
		if err != nil || reply.JSON200 == nil {
			t.Fatalf("parse %s: %v", tc.items, err)
		}
		items := reply.JSON200.Items
		if (items == nil) != tc.wantNil || len(items) != tc.wantSize {
			t.Fatalf("unexpected items for %s: %#v", tc.items, items)
		}
		if len(items) == 2 && (items[0].Scheme != 1 || items[1].Scheme != 2) {
			t.Fatalf("unexpected schemes: %+v", items)
		}
	}
}
