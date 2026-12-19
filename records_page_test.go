package busbar

import (
	"errors"
	"testing"
)

func TestParseGetRecordsResponseRequiresStringCursor(t *testing.T) {
	const page = `{"source":{"deployment_id":null,"node_id":"node_0000000000000001","process_boot_nonce":null},"items":[],"complete":false`
	for _, field := range []string{
		"", `,"next_cursor":null`, `,"next_cursor":42`,
		`,"NEXT_CURSOR":"extension"`, `,"next_cursor":null,"NEXT_CURSOR":"extension"`,
	} {
		rsp := finalSchemaResponse(page + field + "}")
		parsed, err := ParseGetRecordsResponse(rsp)
		var parseErr *ResponseParseError
		if parsed != nil || !errors.As(err, &parseErr) || parseErr.HTTPResponse != rsp {
			t.Errorf("cursor field %q: got (%v, %v), want nil and ResponseParseError", field, parsed, err)
		}
	}

	for _, cursor := range []string{"", "resume-42"} {
		parsed, err := ParseGetRecordsResponse(finalSchemaResponse(page + `,"next_cursor":"` + cursor + `"}`))
		if err != nil || parsed.JSON200 == nil || parsed.JSON200.NextCursor != cursor {
			t.Errorf("cursor %q: got (%v, %v)", cursor, parsed, err)
		}
	}
}

func TestParseGetRecordsResponseIgnoresCaseDistinctCursors(t *testing.T) {
	for _, extension := range []string{`"extension"`, `null`, `42`} {
		body := `{"next_cursor":"resume","NEXT_CURSOR":` + extension + `}`
		parsed, err := ParseGetRecordsResponse(finalSchemaResponse(body))
		if err != nil || parsed.JSON200 == nil || parsed.JSON200.NextCursor != "resume" {
			t.Errorf("cursor extension %s: got (%v, %v)", extension, parsed, err)
		}
	}
}
