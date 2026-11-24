package busbar

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultHTTPTimeout is the default end-to-end request timeout applied to the
// SDK's default HTTP client so calls against an unresponsive peer cannot hang
// indefinitely. It exceeds the 30-second maximum `wait` of the audit and
// records long-poll reads, so a fully used wait can still return its response.
// Callers consuming long-lived SSE streams should supply NewStreamingHTTPClient()
// via WithHTTPClient and bound calls with context deadlines.
const DefaultHTTPTimeout = 60 * time.Second

func newHardenedTransport() *http.Transport {
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport = base.Clone()
	} else {
		transport = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
		}
	}
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	} else if transport.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		transport.TLSClientConfig = transport.TLSClientConfig.Clone()
		transport.TLSClientConfig.MinVersion = tls.VersionTLS12
	}
	return transport
}

func checkSameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		// Returning a regular error enters net/http's uerr, which closes req.Body once.
		return fmt.Errorf("stopped after 10 redirects")
	}
	if len(via) == 0 {
		return nil
	}
	original := via[0]
	reqHost, reqPort, reqOK := requestAuthority(req)
	origHost, origPort, origOK := requestAuthority(original)
	sameURLOrigin := strings.EqualFold(req.URL.Scheme, original.URL.Scheme) &&
		sameRedirectHostname(req.URL.Hostname(), original.URL.Hostname()) &&
		effectivePort(req.URL) == effectivePort(original.URL)
	sameAuthority := reqOK && origOK &&
		sameRedirectHostname(reqHost, origHost) &&
		reqPort == origPort
	if !sameURLOrigin || !sameAuthority || req.Method != original.Method {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return http.ErrUseLastResponse
	}
	return nil
}

// Keep redirects within the original origin to protect Bearer Authorization
// and custom authentication headers, including across scheme or port changes.
func newDefaultHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       DefaultHTTPTimeout,
		Transport:     newHardenedTransport(),
		CheckRedirect: checkSameOriginRedirect,
	}
}

// NewStreamingHTTPClient returns an *http.Client suitable for long-lived SSE
// streams. It has no overall request timeout (callers should bound operations
// with context deadlines), enforces TLS 1.2+ on a cloned default transport,
// and keeps the SDK's same-origin redirect policy so Bearer credentials are
// never forwarded across scheme, host, or port changes.
func NewStreamingHTTPClient() *http.Client {
	return &http.Client{
		Transport:     newHardenedTransport(),
		CheckRedirect: checkSameOriginRedirect,
	}
}

// requestAuthority returns the wire authority (hostname and effective port)
// that net/http sends for req, honoring an explicit req.Host override.
func requestAuthority(req *http.Request) (hostname, port string, ok bool) {
	if req == nil || req.URL == nil {
		return "", "", false
	}
	if req.Host == "" {
		return req.URL.Hostname(), effectivePort(req.URL), true
	}
	if strings.ContainsAny(req.Host, "/?#@ \t\r\n") {
		return "", "", false
	}
	parseHost := req.Host
	if strings.HasPrefix(parseHost, "[") {
		parseHost = strings.ReplaceAll(parseHost, "%", "%25")
	}
	parsed, err := url.Parse("http://" + parseHost)
	if err != nil || parsed.Host != req.Host || parsed.Hostname() == "" {
		return "", "", false
	}
	port = parsed.Port()
	if port == "" {
		port = defaultPortForScheme(req.URL.Scheme)
	}
	return parsed.Hostname(), port, true
}

// Fold ASCII hostnames and IPv6 addresses. The transport uses IDNA for Unicode
// names, and interface names in IPv6 zones can be case-sensitive.
func sameRedirectHostname(a, b string) bool {
	if a == b {
		return true
	}
	a, aZone, aScoped := strings.Cut(a, "%")
	b, bZone, bScoped := strings.Cut(b, "%")
	if len(a) != len(b) || aScoped != bScoped || aZone != bZone {
		return false
	}
	if aScoped {
		address, err := netip.ParseAddr(a)
		if err != nil || !address.Is6() {
			return false
		}
	}
	for i := 0; i < len(a); i++ {
		if a[i] >= 0x80 || b[i] >= 0x80 {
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

var errResponseBodyTooLarge = fmt.Errorf("response body exceeds %d bytes", MaxResponseBodyBytes)

// streamResponseBody transfers ownership of the stream's abort to the caller.
type streamResponseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b streamResponseBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

type abortableResponseBody struct {
	io.ReadCloser
	abort func()
}

// WithResponseAbort wraps a standalone parser's response body with an abort
// callback. The parser calls abort before closing a body it refuses to finish
// reading: an oversized one, or one on a status that carries no content, such as
// 205. Closing an event stream returned by a parser also calls abort first.
// For a response from http.ReadResponse, abort should close the connection.
// A body passed directly to a parser must have a non-draining Close.
func WithResponseAbort(body io.ReadCloser, abort func()) io.ReadCloser {
	if body == nil || body == http.NoBody || abort == nil {
		return body
	}
	if existing, ok := body.(abortableResponseBody); ok {
		prev := existing.abort
		return abortableResponseBody{
			ReadCloser: existing.ReadCloser,
			abort: func() {
				defer prev()
				abort()
			},
		}
	}
	return abortableResponseBody{ReadCloser: body, abort: abort}
}

// abortResponseBody runs the available abort callbacks so that a later Close
// cannot block draining the rest of the body.
func abortResponseBody(body io.ReadCloser, abort context.CancelFunc) {
	if abort != nil {
		abort()
	}
	if body, ok := body.(abortableResponseBody); ok {
		body.abort()
	}
}

// streamResponseBodyForCaller returns a body whose Close aborts the stream
// before closing it. A body without abort callbacks is returned unchanged.
func streamResponseBodyForCaller(body io.ReadCloser, abort context.CancelFunc) io.ReadCloser {
	abortable, ok := body.(abortableResponseBody)
	if !ok && abort == nil {
		return body
	}
	underlying := body
	if ok {
		underlying = abortable.ReadCloser
	}
	return streamResponseBody{
		ReadCloser: underlying,
		cancel:     sync.OnceFunc(func() { abortResponseBody(body, abort) }),
	}
}

func readStreamResponseForParsing(response *http.Response, abort context.CancelFunc, streaming bool) ([]byte, string, bool, error) {
	if streaming {
		if response == nil {
			return nil, "", false, fmt.Errorf("missing HTTP response")
		}
		if response.Body == nil || response.Body == http.NoBody {
			return nil, response.Header.Get("Content-Type"), false, io.ErrUnexpectedEOF
		}
		return nil, response.Header.Get("Content-Type"), false, nil
	}
	return readResponseForParsing(response, abort)
}

// readResponseForParsing captures the media type used for dispatch before the
// body closes and the transport releases the request. A bodyless response has
// no dispatchable media type even when its headers describe a representation.
func readResponseForParsing(response *http.Response, abort context.CancelFunc) ([]byte, string, bool, error) {
	if response == nil {
		return nil, "", false, fmt.Errorf("missing HTTP response")
	}
	contentType := response.Header.Get("Content-Type")
	bodyless := responseMustBeBodyless(response)
	bodyBytes := []byte{}
	if body := response.Body; body != nil && body != http.NoBody {
		defer func() { _ = body.Close() }()
		if bodyless {
			abortResponseBody(body, abort)
		} else {
			var err error
			bodyBytes, err = readResponseBody(body, response.ContentLength)
			if err != nil {
				// Close could otherwise block draining a body that failed mid-read.
				abortResponseBody(body, abort)
				return nil, "", false, err
			}
		}
	}
	if !bodyless && int64(len(bodyBytes)) < response.ContentLength {
		return nil, "", false, io.ErrUnexpectedEOF
	}
	if bodyless {
		return bodyBytes, contentType, false, nil
	}
	return bodyBytes, contentType, isJSONResponseMediaType(contentType), nil
}

func responseMustBeBodyless(response *http.Response) bool {
	status := response.StatusCode
	return (response.Request != nil && response.Request.Method == http.MethodHead) ||
		(status >= 100 && status < 200) ||
		status == http.StatusNoContent || status == http.StatusResetContent || status == http.StatusNotModified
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
	if int64(len(data)) > MaxResponseBodyBytes {
		return nil, errResponseBodyTooLarge
	}
	if err != nil {
		return nil, err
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
			return data, err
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

func isJSONResponseMediaType(contentType string) bool {
	switch contentType {
	case "":
		return false
	case "application/json", "application/json; charset=utf-8":
		return true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"))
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

func parseEndpointURL(endpoint string) (*url.URL, error) {
	parsed, err := url.Parse(endpoint)
	if err == nil {
		return parsed, nil
	}
	// Both url.Error.URL and its cause can quote credentials. Keep the
	// parse error types without retaining any of the input.
	var cause error
	switch errors.Unwrap(err).(type) {
	case url.EscapeError:
		cause = url.EscapeError("[redacted]")
	case url.InvalidHostError:
		cause = url.InvalidHostError("[redacted]")
	default:
		cause = errors.New("invalid endpoint")
	}
	return nil, &url.Error{Op: "parse", URL: "[redacted]", Err: cause}
}

// parsedServer is one parsed Client.Server value. Request builders only read
// the parsed URL as a resolution base, so one parse can serve every request.
type parsedServer struct {
	raw string
	url *url.URL
}

type serverURLCache struct {
	last atomic.Pointer[parsedServer]
}

func (cache *serverURLCache) parse(server string) (*url.URL, error) {
	if cache == nil {
		return parseEndpointURL(normalizeClientServer(server))
	}
	if last := cache.last.Load(); last != nil && last.raw == server {
		return last.url, nil
	}
	parsed, err := parseEndpointURL(normalizeClientServer(server))
	if err != nil {
		return nil, err
	}
	cache.last.Store(&parsedServer{raw: server, url: parsed})
	return parsed, nil
}

func isTypedNilDoer(doer HttpRequestDoer) bool {
	value := reflect.ValueOf(doer)
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return value.IsNil()
	}
	return false
}

func effectivePort(endpoint *url.URL) string {
	if port := endpoint.Port(); port != "" {
		return port
	}
	return defaultPortForScheme(endpoint.Scheme)
}

func defaultPortForScheme(scheme string) string {
	switch strings.ToLower(scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

// ResponseParseError preserves HTTP metadata and any buffered response body
// when reading or decoding a response fails. Its message reports only the
// status code when available so sensitive body payloads are not formatted into
// error strings. Body retains the raw response bytes when the body was read
// before decoding failed, allowing callers to recover one-time credentials.
// Err and Unwrap expose the original cause. The parser closes a supplied
// response body.
type ResponseParseError struct {
	HTTPResponse *http.Response
	Body         []byte
	Err          error
	statusCode   *int
}

// StatusCode returns the HTTP status code captured before closing the response
// body, or HTTPResponse.StatusCode when constructed directly.
func (e *ResponseParseError) StatusCode() int {
	if e == nil {
		return 0
	}
	if e.statusCode != nil {
		return *e.statusCode
	}
	if e.HTTPResponse != nil {
		return e.HTTPResponse.StatusCode
	}
	return 0
}

func (e *ResponseParseError) Error() string {
	code := e.StatusCode()
	if code == 0 {
		return "parse HTTP response"
	}
	return fmt.Sprintf("parse HTTP response (status %d)", code)
}

type responseStatus struct {
	code int
	text string
}

func snapshotResponseStatus(rsp *http.Response) responseStatus {
	if rsp == nil {
		return responseStatus{}
	}
	return responseStatus{code: rsp.StatusCode, text: rsp.Status}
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

type editorTrackedBody struct {
	io.ReadCloser
	once     sync.Once
	closeErr error
}

func (b *editorTrackedBody) Close() error {
	b.once.Do(func() { b.closeErr = b.ReadCloser.Close() })
	return b.closeErr
}

type requestBodyEditState struct {
	getBodySet          bool
	initial             *editorTrackedBody
	helperBody          *editorTrackedBody
	helperContentLength int64
	helperGetBody       func() (io.ReadCloser, error)
	origHelperGetBody   func() (io.ReadCloser, error)
	displaced           []*editorTrackedBody
	tracked             []*editorTrackedBody
}

func (s *requestBodyEditState) displace(body, keep *editorTrackedBody) {
	if body != nil && body != keep && body != s.initial &&
		!slices.Contains(s.displaced, body) {
		s.displaced = append(s.displaced, body)
	}
}

func (s *requestBodyEditState) trackBody(body io.ReadCloser) *editorTrackedBody {
	if body == nil || body == http.NoBody {
		return nil
	}
	if tracked, ok := body.(*editorTrackedBody); ok {
		if !slices.Contains(s.tracked, tracked) {
			s.tracked = append(s.tracked, tracked)
		}
		return tracked
	}
	for _, existing := range s.tracked {
		if sameRequestBodyValue(existing.ReadCloser, body) {
			return existing
		}
	}
	tracked := &editorTrackedBody{ReadCloser: body}
	s.tracked = append(s.tracked, tracked)
	return tracked
}

func sameRequestBodyValue(first, second io.ReadCloser) bool {
	if first == nil || second == nil {
		return first == second
	}
	v1, v2 := reflect.ValueOf(first), reflect.ValueOf(second)
	if v1 == v2 {
		return true
	}
	if v1.Type() != v2.Type() {
		return false
	}
	if v1.Comparable() {
		return first == second
	}
	return sameReflectValue(v1, v2)
}

// An interface holds a non-addressable value. Copy structs and arrays so
// private fields can be inspected without touching the caller's storage.
func addressableBodyValue(v reflect.Value) reflect.Value {
	if v.CanAddr() || !v.CanInterface() {
		return v
	}
	dup := reflect.New(v.Type()).Elem()
	dup.Set(v)
	return dup
}

// Access a private field on the shallow copy before unwrapping an interface.
// Otherwise Elem inherits the field's restrictions and is no longer addressable.
func readableBodyField(v reflect.Value) reflect.Value {
	if !v.CanInterface() && v.CanAddr() {
		return reflect.NewAt(v.Type(), v.Addr().UnsafePointer()).Elem()
	}
	return v
}

func sameReflectValue(a, b reflect.Value) bool {
	if !a.IsValid() || !b.IsValid() {
		return a.IsValid() == b.IsValid()
	}
	if a.Type() != b.Type() {
		return false
	}
	switch a.Kind() {
	case reflect.Bool:
		return a.Bool() == b.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() == b.Uint()
	case reflect.Float32, reflect.Float64:
		return math.Float64bits(a.Float()) == math.Float64bits(b.Float())
	case reflect.Complex64, reflect.Complex128:
		c1, c2 := a.Complex(), b.Complex()
		return math.Float64bits(real(c1)) == math.Float64bits(real(c2)) &&
			math.Float64bits(imag(c1)) == math.Float64bits(imag(c2))
	case reflect.String:
		return a.String() == b.String()
	case reflect.Pointer, reflect.UnsafePointer, reflect.Chan, reflect.Map:
		return a.IsNil() == b.IsNil() && a.Pointer() == b.Pointer()
	case reflect.Func:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() && b.IsNil()
		}
		// Comparing code pointers alone would merge distinct closures.
		a, b = readableBodyField(a), readableBodyField(b)
		if a.CanInterface() && b.CanInterface() {
			return reflect.ValueOf(a.Interface()) == reflect.ValueOf(b.Interface())
		}
		return false
	case reflect.Slice:
		return a.IsNil() == b.IsNil() && a.Len() == b.Len() && a.Cap() == b.Cap() && a.Pointer() == b.Pointer()
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return sameReflectValue(readableBodyField(a).Elem(), readableBodyField(b).Elem())
	case reflect.Array:
		a, b = addressableBodyValue(a), addressableBodyValue(b)
		for i := 0; i < a.Len(); i++ {
			if !sameReflectValue(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Struct:
		a, b = addressableBodyValue(a), addressableBodyValue(b)
		for i := 0; i < a.NumField(); i++ {
			if !sameReflectValue(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

var activeRequestBodyEdits sync.Map // map[*http.Request]*requestBodyEditState

func sameEditorGetBody(first, second func() (io.ReadCloser, error)) bool {
	return reflect.ValueOf(first) == reflect.ValueOf(second)
}

// SetRequestBody sets the request body, its length, and its replay factory.
// During a request editor call, getBody is treated as an explicit choice.
// A nil or http.NoBody body clears the length and replay factory.
func SetRequestBody(req *http.Request, body io.ReadCloser, contentLength int64, getBody func() (io.ReadCloser, error)) {
	if body == nil || body == http.NoBody {
		contentLength, getBody = 0, nil
	}
	if active, ok := activeRequestBodyEdits.Load(req); ok {
		state := active.(*requestBodyEditState)
		state.getBodySet = true
		previous := state.trackBody(req.Body)
		replacement := state.trackBody(body)
		state.displace(previous, replacement)
		state.displace(state.helperBody, replacement)
		if replacement != nil {
			body = replacement
		}
		state.helperBody = replacement
		state.helperContentLength = contentLength
		state.origHelperGetBody = getBody
		if getBody != nil {
			orig := getBody
			getBody = func() (io.ReadCloser, error) { return orig() }
		}
		state.helperGetBody = getBody
	}
	req.Body, req.ContentLength, req.GetBody = body, contentLength, getBody
}

type editedRequestBody struct {
	io.ReadCloser
	displaced []*editorTrackedBody
}

func (b editedRequestBody) Close() error {
	return errors.Join(b.ReadCloser.Close(), closeDisplacedBodies(b.displaced))
}

func closeDisplacedBodies(bodies []*editorTrackedBody) error {
	var err error
	// A later displaced body may wrap an earlier one.
	for i := len(bodies) - 1; i >= 0; i-- {
		err = errors.Join(err, bodies[i].Close())
	}
	return err
}
