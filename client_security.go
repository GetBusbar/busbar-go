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
		if !strings.EqualFold(req.URL.Scheme, original.Scheme) || !strings.EqualFold(req.URL.Hostname(), original.Hostname()) || effectivePort(req.URL) != effectivePort(original) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// MaxResponseBodyBytes bounds buffered response parsing. Use the raw Client
// methods to stream responses larger than this limit.
const MaxResponseBodyBytes int64 = 64 << 20

// responseBodyPresizeLimit caps how much of a declared Content-Length is
// allocated before the bytes arrive. Larger bodies grow as they are read.
const responseBodyPresizeLimit int64 = 8 << 20

// readResponseBody reads at most MaxResponseBodyBytes+1 bytes and refuses a
// body above MaxResponseBodyBytes. contentLength is the response's declared
// length, or -1 when unknown.
func readResponseBody(body io.Reader, contentLength int64) ([]byte, error) {
	if contentLength >= 0 && contentLength <= responseBodyPresizeLimit {
		return readSizedResponseBody(body, contentLength)
	}
	data, err := io.ReadAll(io.LimitReader(body, MaxResponseBodyBytes+1))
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
// It reads and refuses exactly as readResponseBody's unsized path does, even if
// the body is longer or shorter than declared.
func readSizedResponseBody(body io.Reader, contentLength int64) ([]byte, error) {
	data := make([]byte, 0, contentLength+1)
	for int64(len(data)) <= MaxResponseBodyBytes {
		if len(data) == cap(data) {
			data = slices.Grow(data, 512)
		}
		room := min(int64(cap(data)-len(data)), MaxResponseBodyBytes+1-int64(len(data)))
		n, err := body.Read(data[len(data) : len(data)+int(room)])
		data = data[:len(data)+n]
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if int64(len(data)) > MaxResponseBodyBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", MaxResponseBodyBytes)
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
// caller's original HTTP response or exposing a normalized header to callers.
func responseForJSONParsing(response *http.Response) *http.Response {
	contentType := response.Header.Get("Content-Type")
	// mime.ParseMediaType accepts both common spellings unchanged.
	if contentType == "application/json" || contentType == "application/json; charset=utf-8" {
		return response
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	normalized := ""
	if err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")) {
		normalized = "application/json"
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
// fails. Its message contains the status and cause, never the response body or
// headers. HTTPResponse.Body has been closed by the parser.
type ResponseParseError struct {
	HTTPResponse *http.Response
	Err          error
}

func (e *ResponseParseError) Error() string {
	if e.HTTPResponse == nil {
		return fmt.Sprintf("parse HTTP response: %v", e.Err)
	}
	return fmt.Sprintf("parse HTTP response (status %d): %v", e.HTTPResponse.StatusCode, e.Err)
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
