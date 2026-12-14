package busbar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// WithRecordAttributeFilter returns a request editor for GetRecords that adds
// the exact attribute filter `attr.<name>=<value>`. GetRecordsParams has no
// field for these dynamic filters. Pass one editor per attribute. The server
// refuses an attribute no plane declares. The editor fails for any request
// other than GET /api/v1/admin/records.
func WithRecordAttributeFilter(name, value string) RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		if name == "" {
			return errors.New("record attribute filter name is empty")
		}
		if req == nil || req.URL == nil || req.Method != http.MethodGet || req.URL.Opaque != "" || !strings.HasSuffix(req.URL.EscapedPath(), "/api/v1/admin/records") {
			return fmt.Errorf("record attribute filter %q applies only to GET /api/v1/admin/records", name)
		}
		filter := url.QueryEscape("attr."+name) + "=" + url.QueryEscape(value)
		if req.URL.RawQuery != "" {
			filter = req.URL.RawQuery + "&" + filter
		}
		req.URL.RawQuery = filter
		return nil
	}
}
