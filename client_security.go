package busbar

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
)

// The admin token uses a custom header that net/http otherwise forwards even
// across origins. Keep redirects within the original origin, including its port.
func newDefaultHTTPClient() *http.Client {
	return &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		if len(via) == 0 {
			return nil
		}
		original := via[0].URL
		if !strings.EqualFold(req.URL.Scheme, original.Scheme) || !sameRedirectHostname(req.URL.Hostname(), original.Hostname()) || effectivePort(req.URL) != effectivePort(original) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// Only fold ASCII hostnames without an IPv6 zone. The transport uses IDNA
// for Unicode names, and interface names in IPv6 zones can be case-sensitive.
func sameRedirectHostname(a, b string) bool {
	if a == b {
		return true
	}
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if a[i] >= 0x80 || b[i] >= 0x80 || a[i] == '%' || b[i] == '%' {
			return false
		}
	}
	return strings.EqualFold(a, b)
}

// MaxResponseBodyBytes bounds buffered response parsing. Use the raw Client
// methods to stream responses larger than this limit.
const MaxResponseBodyBytes int64 = 64 << 20

// Read one extra byte to detect a body above the limit.
const responseBodyReadLimit = MaxResponseBodyBytes + 1

// responseBodyPresizeLimit caps how much of a declared Content-Length is
// allocated before the bytes arrive. Larger bodies grow as they are read.
const responseBodyPresizeLimit int64 = 8 << 20

// readAndCloseResponseBody handles bodyless responses from custom HTTP doers
// and standalone parser callers before reading a supplied body.
func readAndCloseResponseBody(response *http.Response) ([]byte, error) {
	if response == nil {
		return nil, fmt.Errorf("missing HTTP response")
	}
	if body := response.Body; body != nil && body != http.NoBody {
		defer func() { _ = body.Close() }()
		return readResponseBody(body, response.ContentLength)
	}
	if response.ContentLength <= 0 || responseMustBeBodyless(response) {
		return []byte{}, nil
	}
	return nil, io.ErrUnexpectedEOF
}

func responseMustBeBodyless(response *http.Response) bool {
	status := response.StatusCode
	return (response.Request != nil && response.Request.Method == http.MethodHead) ||
		(status >= 100 && status < 200) ||
		status == http.StatusNoContent || status == http.StatusNotModified
}

// readResponseBody reads at most MaxResponseBodyBytes+1 bytes and refuses a
// body above MaxResponseBodyBytes. contentLength is the response's declared
// length, or -1 when unknown.
func readResponseBody(body io.Reader, contentLength int64) ([]byte, error) {
	var data []byte
	var err error
	if contentLength >= 0 && contentLength <= responseBodyPresizeLimit {
		data, err = readSizedResponseBody(body, contentLength)
	} else {
		data, err = io.ReadAll(io.LimitReader(body, responseBodyReadLimit))
	}
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > MaxResponseBodyBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", MaxResponseBodyBytes)
	}
	return data, nil
}

// readSizedResponseBody reads a body with a declared length into one buffer
// sized to it. The spare byte lets the final read observe EOF without growing.
// It reads through EOF or the limit probe, even if the body is longer or
// shorter than declared.
func readSizedResponseBody(body io.Reader, contentLength int64) ([]byte, error) {
	data := make([]byte, 0, contentLength+1)
	for int64(len(data)) < responseBodyReadLimit {
		if len(data) == cap(data) {
			data = slices.Grow(data, 512)
		}
		room := min(int64(cap(data)-len(data)), responseBodyReadLimit-int64(len(data)))
		n, err := body.Read(data[len(data) : len(data)+int(room)])
		data = data[:len(data)+n]
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return data, nil
}

// URL resolution removes literal dot segments. Escape these two names before
// inserting already-escaped path parameters into the operation URL.
func escapeDotPathParameter(value string) string {
	switch value {
	case ".":
		return "%2E"
	case "..":
		return "%2E%2E"
	default:
		return value
	}
}

// Normalize media types for the generator's JSON dispatch without mutating the
// caller's original HTTP response. A bodyless response may describe a JSON
// representation in its Content-Type without carrying that representation.
func responseForJSONParsing(response *http.Response) *http.Response {
	contentType := response.Header.Get("Content-Type")
	normalized := ""
	if !responseMustBeBodyless(response) {
		// mime.ParseMediaType accepts both common spellings unchanged.
		if contentType == "application/json" || contentType == "application/json; charset=utf-8" {
			return response
		}
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")) {
			normalized = "application/json"
		}
	}
	// Avoid copying headers when the generated dispatch already agrees.
	if (normalized != "") == strings.Contains(contentType, "json") {
		return response
	}
	clone := *response
	clone.Header = response.Header.Clone()
	clone.Header.Set("Content-Type", normalized)
	return &clone
}

// normalizeClientServer terminates the base path before any query or fragment
// so that relative operation paths are appended to it.
func normalizeClientServer(server string) string {
	pathEnd := strings.IndexAny(server, "?#")
	if pathEnd == -1 {
		pathEnd = len(server)
	}
	if strings.HasSuffix(server[:pathEnd], "/") {
		return server
	}
	return server[:pathEnd] + "/" + server[pathEnd:]
}

// parsedServer is one parsed Client.Server value. Request builders only read
// the parsed URL as a resolution base, so one parse can serve every request.
type parsedServer struct {
	raw string
	url *url.URL
}

var lastParsedServer atomic.Pointer[parsedServer]

// parseServerURL returns url.Parse(server), reusing the previous result when the
// server string is unchanged. Callers must not modify the returned URL.
func parseServerURL(server string) (*url.URL, error) {
	if last := lastParsedServer.Load(); last != nil && last.raw == server {
		return last.url, nil
	}
	parsed, err := url.Parse(server)
	if err != nil {
		return nil, err
	}
	lastParsedServer.Store(&parsedServer{raw: server, url: parsed})
	return parsed, nil
}

func effectivePort(endpoint *url.URL) string {
	if port := endpoint.Port(); port != "" {
		return port
	}
	switch strings.ToLower(endpoint.Scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

// ResponseParseError preserves HTTP metadata when reading or decoding a response
// fails. Its message reports the status code when available. Err and Unwrap
// expose the original cause. The parser closes a supplied response body.
type ResponseParseError struct {
	HTTPResponse *http.Response
	Err          error
}

func (e *ResponseParseError) Error() string {
	if e.HTTPResponse == nil || e.HTTPResponse.StatusCode == 0 {
		return "parse HTTP response"
	}
	return fmt.Sprintf("parse HTTP response (status %d)", e.HTTPResponse.StatusCode)
}

// Unwrap preserves errors.Is and errors.As access to the original cause.
func (e *ResponseParseError) Unwrap() error { return e.Err }

// requestContext supplies the context http.NewRequest would use when a builder
// runs without one; requireContext then rejects it as Request.WithContext does.
func requestContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// requireContext panics on a nil context exactly as Request.WithContext did
// when client methods attached the caller's context after building.
func requireContext(ctx context.Context) {
	if ctx == nil {
		panic("nil context")
	}
}
