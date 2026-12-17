package busbar

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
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

func TestAuditPageDropsSupersededItems(t *testing.T) {
	const body = `{"items":[{"action":"one","principal":"old-operator","hash":"old-hash","scheme":2},{"action":"removed"}],"items":[{"action":"new"}]}`
	var page AuditPageView
	if err := UnmarshalAuditPage([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || !reflect.DeepEqual(page.Items[0], AuditEntry{Action: "new", Scheme: 1}) {
		t.Fatalf("unexpected entries: %+v", page.Items)
	}
	// Keep the original backing store observable, even if the decoder clips
	// the capacity exposed by the shortened slice.
	original := []AuditEntry{{Action: "one"}, {Action: "removed"}}
	items := auditWireItems{entries: original}
	if err := items.UnmarshalJSON([]byte(`[{"action":"new"}]`)); err != nil {
		t.Fatal(err)
	}
	if len(items.entries) != 1 || items.entries[0].Action != "new" {
		t.Fatalf("unexpected shortened entries: %+v", items)
	}
	for i := range original {
		if &items.entries[0] == &original[i] {
			t.Fatal("shorter array retained the superseded backing storage")
		}
	}
}

func TestAuditPageItemLimit(t *testing.T) {
	var page AuditPageView
	atLimit := `{"items":[` + strings.Repeat(`{},`, MaxAuditPageItems-1) + `{}]}`
	if err := UnmarshalAuditPage([]byte(atLimit), &page); err != nil || len(page.Items) != MaxAuditPageItems {
		t.Fatalf("at limit: %d entries, %v", len(page.Items), err)
	}
	page.Items[0] = AuditEntry{Action: "first", Principal: "operator", Hash: "first-hash", Scheme: 2}
	page.Items[1] = AuditEntry{Action: "second", Principal: "worker", Hash: "second-hash", Scheme: 1}
	cursor := "original-cursor"
	page.NextCursor = &cursor
	page.Semantics = "live_offset"
	page.Truncated = true
	want := page
	want.Items = slices.Clone(page.Items)
	wantCursor := *page.NextCursor
	want.NextCursor = &wantCursor

	// An invalid extra element must be rejected for its position before decoding it.
	overLimit := `{"next_cursor":"replacement","semantics":"replacement","truncated":false,"items":[` + strings.Repeat(`{},`, MaxAuditPageItems) + `null]}`
	if err := UnmarshalAuditPage([]byte(overLimit), &page); err == nil || !strings.Contains(err.Error(), strconv.Itoa(MaxAuditPageItems)) {
		t.Fatalf("over limit: %v", err)
	}
	if !reflect.DeepEqual(page, want) {
		t.Fatal("failed decode changed the previously decoded page")
	}
}

func TestAuditEntryDirectJSONDefaultsScheme(t *testing.T) {
	var direct AuditEntry
	if err := json.Unmarshal([]byte(`{"action":"legacy","seq":7}`), &direct); err != nil {
		t.Fatalf("direct unmarshal legacy entry: %v", err)
	}
	if direct.Scheme != 0 || direct.EffectiveScheme() != 1 {
		t.Fatalf("unexpected direct scheme: raw=%d effective=%d", direct.Scheme, direct.EffectiveScheme())
	}
	if got := (AuditEntry{Scheme: 2}).EffectiveScheme(); got != 2 {
		t.Fatalf("EffectiveScheme() = %d, want 2", got)
	}

	entry := AuditEntry{Action: "stale", Principal: "stale-operator", Scheme: 2}
	if err := UnmarshalAuditEntry([]byte(`{"action":"legacy","seq":7}`), &entry); err != nil {
		t.Fatalf("UnmarshalAuditEntry legacy entry: %v", err)
	}
	want := AuditEntry{Action: "legacy", Seq: 7, Scheme: 1}
	if !reflect.DeepEqual(entry, want) {
		t.Fatalf("got %+v, want %+v", entry, want)
	}

	var page AuditPageView
	if err := UnmarshalAuditPage([]byte(`{"items":[{"action":"old"},{"action":"new","scheme":2}]}`), &page); err != nil {
		t.Fatalf("UnmarshalAuditPage: %v", err)
	}
	if len(page.Items) != 2 || page.Items[0].Scheme != 1 || page.Items[1].Scheme != 2 {
		t.Fatalf("unexpected page schemes: %+v", page.Items)
	}
	if err := UnmarshalAuditPage([]byte(`{"items":[{"action":"new","scheme":2},{"action":"old"}]}`), &page); err != nil {
		t.Fatalf("UnmarshalAuditPage: %v", err)
	}
	if len(page.Items) != 2 || page.Items[0].Scheme != 2 || page.Items[1].Scheme != 1 || page.Items[1].Action != "old" {
		t.Fatalf("entry state leaked between page items: %+v", page.Items)
	}
	for _, bad := range []string{`{"items":[{},null]}`, `{"items":[{"scheme":null}]}`, `{"items":["invalid"]}`} {
		before := page
		if err := UnmarshalAuditPage([]byte(bad), &page); err == nil {
			t.Fatalf("expected error for %s, got %+v", bad, page.Items)
		}
		if !reflect.DeepEqual(page, before) {
			t.Fatalf("failed UnmarshalAuditPage of %s mutated page: %+v", bad, page)
		}
	}

	preserved := AuditEntry{Action: "keep", Scheme: 2}
	for _, bad := range []string{`null`, `{"scheme":null}`, `"invalid"`} {
		got := preserved
		if err := UnmarshalAuditEntry([]byte(bad), &got); err == nil {
			t.Fatalf("expected error for %s, got %+v", bad, got)
		}
		if !reflect.DeepEqual(got, preserved) {
			t.Fatalf("failed UnmarshalAuditEntry of %s mutated entry: %+v", bad, got)
		}
	}
	if err := UnmarshalAuditEntry([]byte(`{}`), nil); err == nil {
		t.Fatal("expected error for nil entry target")
	}
	if err := UnmarshalAuditPage([]byte(`{}`), nil); err == nil {
		t.Fatal("expected error for nil page target")
	}
}

func TestAuditPagePreservesExactEventData(t *testing.T) {
	parsed, err := ParseGetAuditResponse(finalSchemaResponse(`{"items":[{"chain":"node_0000000000000001","scheme":4,"data":{"sequence":18446744073709551615,"delta":9007199254.740993}}]}`))
	if err != nil || parsed.JSON200 == nil || len(parsed.JSON200.Items) != 1 {
		t.Fatalf("decode audit page: %v", err)
	}
	entry := parsed.JSON200.Items[0]
	if entry.Scheme != 4 || entry.Chain != "node_0000000000000001" {
		t.Fatalf("unexpected sealed audit entry: %+v", entry)
	}
	requireExactGenericNumber(t, entry.Data["sequence"], "18446744073709551615")
	requireExactGenericNumber(t, entry.Data["delta"], "9007199254.740993")
}

func TestParseGetAuditResponseAcceptsMoreThan1000Items(t *testing.T) {
	body := `{"items":[` + strings.Repeat(`{},`, 1000) + `{}]}`
	response, err := ParseGetAuditResponse(finalSchemaResponse(body))
	if err != nil {
		t.Fatal(err)
	}
	if response.JSON200 == nil || len(response.JSON200.Items) != 1001 {
		t.Fatal("expected all 1001 audit entries")
	}
	for i, entry := range response.JSON200.Items {
		if entry.Scheme != 1 {
			t.Errorf("item %d scheme = %d, want 1", i, entry.Scheme)
		}
	}
}

func TestAuditEntryPreservesScheme4Fields(t *testing.T) {
	const record = `{"scheme":4,"on_behalf_of":"operator","before_digest":"before","after_digest":"after"}`
	var direct AuditEntry
	if err := UnmarshalAuditEntry([]byte(record), &direct); err != nil {
		t.Fatal(err)
	}

	reply, err := ParseGetAuditResponse(&http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"items":[` + record + `]}`)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply.JSON200 == nil || len(reply.JSON200.Items) != 1 {
		t.Fatalf("expected one audit entry, got %+v", reply.JSON200)
	}
	for _, entry := range []AuditEntry{direct, reply.JSON200.Items[0]} {
		if entry.EffectiveScheme() != 4 {
			t.Fatalf("scheme = %d, want 4", entry.EffectiveScheme())
		}
		encoded, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &fields); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{"on_behalf_of": "operator", "before_digest": "before", "after_digest": "after"} {
			if got := string(fields[name]); got != strconv.Quote(want) {
				t.Errorf("%s = %s, want %q", name, got, want)
			}
		}
	}
}

func TestUnmarshalAuditPageRejectsNull(t *testing.T) {
	cursor := "next"
	page := AuditPageView{Items: []AuditEntry{{Seq: 7}}, NextCursor: &cursor, Truncated: true}
	for _, input := range []string{"null", " \n null\t"} {
		if err := UnmarshalAuditPage([]byte(input), &page); err == nil {
			t.Fatalf("decoded %q as an audit page", input)
		}
		if len(page.Items) != 1 || page.Items[0].Seq != 7 || page.NextCursor != &cursor || !page.Truncated {
			t.Fatalf("rejected null changed the page: %#v", page)
		}
	}
}
