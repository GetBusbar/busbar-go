package busbar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

// decoderUnmarshalJSONExact is the previous unmarshalJSONExact, kept as the
// oracle for the json.Unmarshal fast path.
func decoderUnmarshalJSONExact(input []byte, output any) error {
	if !json.Valid(input) {
		return json.Unmarshal(input, output)
	}
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	return decoder.Decode(output)
}

type recursiveWithoutInterface struct {
	Next  *recursiveWithoutInterface `json:"next"`
	Items []recursiveWithoutInterface
	Name  string
}

type recursiveWithInterface struct {
	Next  *recursiveWithInterface `json:"next"`
	Value map[string]any          `json:"value"`
}

func TestReachesGenericNumberClassification(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  bool
	}{
		{new(InfoView), false},
		{new(KeyPageView), false},
		{new(Error), true},
		{new(json.RawMessage), false},
		{new(json.Number), false},
		{new(PostKeysIdRotate409JSONResponseBody), false}, // union: own UnmarshalJSON
		{new(AuditChainRecordView), false},                // additional properties: own UnmarshalJSON
		{new(recursiveWithoutInterface), false},
		{new(ConfigSettingsView), true},
		{new(any), true},
		{new(map[string]any), true},
		{new([]any), true},
		{new(recursiveWithInterface), true},
		{InfoView{}, true}, // not a pointer: keep the Decoder path
		{nil, true},
	} {
		if got := reachesGenericNumber(reflect.TypeOf(tc.value)); got != tc.want {
			t.Errorf("reachesGenericNumber(%T) = %v, want %v", tc.value, got, tc.want)
		}
	}
}

func TestUnmarshalJSONExactMatchesDecoderPath(t *testing.T) {
	targets := []func() any{
		func() any { return new(InfoView) },
		func() any { return new(KeyPageView) },
		func() any { return new(KeyView) },
		func() any { return new(Error) },
		func() any { return new(UsageView) },
		func() any { return new(PostKeysIdRotate409JSONResponseBody) },
		func() any { return new(AuditChainRecordView) },
		func() any { return new(AuditChainRangeView) },
		func() any { return new(AuditRecipeValue) },
		func() any { return new(ConfigSettingsView) },
		func() any { return new(EffectiveConfigView) },
		func() any { return new(json.RawMessage) },
		func() any { return new(json.Number) },
		func() any { return new(uint64) },
		func() any { return new(string) },
		func() any { return new(any) },
		func() any { return new(map[string]any) },
		func() any { return new(recursiveWithoutInterface) },
		func() any { return new(recursiveWithInterface) },
	}
	inputs := []string{
		"", " ", "{", "}", "{} {}", "{}x", "{} ", " {}", "\n{\"version\":7}", "\t[]",
		"{}", "null", "[]", `"s"`, "1", "-1", "1.5", "1e400", "18446744073709551616", "true",
		benchInfoBody, string(benchKeysBody(3)),
		`{"version":"a","version":"b"}`, `{"VERSION":"x"}`, `{"version":"\xff"}`,
		`{"config_generation":"x"}`, `{"config_generation":-1}`, `{"config_generation":1e400}`,
		`{"config_generation":18446744073709551616}`, `{"started_at_ms":null}`, `{"unknown":[1,{"a":2}]}`,
		`{"items":[{"created_at":1.5,"labels":{"a":1}}],"next_cursor":7}`,
		`{"items":[{"id":"k","labels":{"a":"b"},"allowed_pools":["p",null]}]}`,
		`{"error":{"code":"x","message":"y"}}`, `{"error":"flat"}`,
		`{"configuration":{"a":1e400,"b":[1,2.5,{"c":18446744073709551615}]},"config_version":3}`,
		`{"next":{"next":{"name":"x"}},"Items":[{"Name":"y"}],"value":{"n":9007199254740993}}`,
		`{"applied":"no"}`, `{"auth":{"chain":[1]}}`,
		`{"hash":"00","node":1,"extra":1e400,"more":{"x":9007199254740993}}`,
		`{"total":{"requests":3,"classes":{"input":{"count":170141183460469231731687303715884.105727}}}}`,
		`{"hash":"h","key_id":null,"seq":"1","fields":["a","b"],"nested":[["x"]]}`,
		`{"hash":"h","signature":7}`, `{"hash":"h","bad":1}`, `{"hash":"h","bad":{"x":"y"}}`,
		`{"Hash":"h","hash":"i","hash":"j"}`, string(benchAuditRangeBody(2)),
	}
	for _, input := range inputs {
		for _, target := range targets {
			fast, oracle := target(), target()
			// The SDK requires an actual number token for a numeric union arm.
			// Its string/null behavior is covered by the exact number tests.
			raw := strings.TrimSpace(input)
			if _, numeric := fast.(*json.Number); numeric && (raw == "null" || strings.HasPrefix(raw, `"`)) {
				continue
			}
			fastErr := unmarshalJSONExact([]byte(input), fast)
			oracleErr := decoderUnmarshalJSONExact([]byte(input), oracle)
			name := fmt.Sprintf("%T <- %q", fast, input)
			if (fastErr == nil) != (oracleErr == nil) {
				t.Fatalf("%s: error %v, oracle %v", name, fastErr, oracleErr)
			}
			if fastErr != nil {
				if fastErr.Error() != oracleErr.Error() || reflect.TypeOf(fastErr) != reflect.TypeOf(oracleErr) {
					t.Fatalf("%s: error %T %q, oracle %T %q", name, fastErr, fastErr, oracleErr, oracleErr)
				}
				var fastSyntax, oracleSyntax *json.SyntaxError
				if errors.As(fastErr, &fastSyntax) != errors.As(oracleErr, &oracleSyntax) {
					t.Fatalf("%s: syntax error class differs", name)
				}
			}
			if !reflect.DeepEqual(fast, oracle) {
				t.Fatalf("%s: decoded %#v, oracle %#v", name, fast, oracle)
			}
		}
	}
}

// unsizedReadResponseBody is the previous readResponseBody, kept as the oracle.
func unsizedReadResponseBody(body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, MaxResponseBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > MaxResponseBodyBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", MaxResponseBodyBytes)
	}
	return data, nil
}

// trickleReader returns at most step bytes per Read, then a final error.
type trickleReader struct {
	data []byte
	step int
	end  error
}

func (r *trickleReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.end
	}
	n := copy(p[:min(len(p), r.step)], r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestReadResponseBodyMatchesUnsizedRead(t *testing.T) {
	failure := errors.New("connection reset")
	for _, size := range []int{0, 1, 511, 512, 513, 4096, 100_000} {
		data := bytes.Repeat([]byte("ab"), size)[:size]
		for _, declared := range []int64{-1, 0, int64(size) / 2, int64(size), int64(size) + 1, int64(size) * 3, responseBodyPresizeLimit, responseBodyPresizeLimit + 1} {
			for _, step := range []int{1, 7, 1 << 20} {
				for _, end := range []error{io.EOF, failure, io.ErrUnexpectedEOF} {
					got, gotErr := readResponseBody(&trickleReader{data: data, step: step, end: end}, declared)
					want, wantErr := unsizedReadResponseBody(&trickleReader{data: data, step: step, end: end})
					name := fmt.Sprintf("size=%d declared=%d step=%d end=%v", size, declared, step, end)
					if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) || !errors.Is(gotErr, wantErr) && wantErr != nil {
						t.Fatalf("%s: error %v, want %v", name, gotErr, wantErr)
					}
					if !bytes.Equal(got, want) || (got == nil) != (want == nil) {
						t.Fatalf("%s: read %d bytes (nil=%v), want %d (nil=%v)", name, len(got), got == nil, len(want), want == nil)
					}
				}
			}
		}
	}
}

func TestReadResponseBodySizedRefusesOverLimit(t *testing.T) {
	for _, declared := range []int64{0, 1024} {
		body := &countingBody{remaining: MaxResponseBodyBytes + 1}
		if _, err := readResponseBody(body, declared); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("declared %d: oversized body accepted: %v", declared, err)
		}
		if body.remaining != 0 {
			t.Fatalf("declared %d: read past the limit probe: %d left", declared, body.remaining)
		}
	}
	body := &countingBody{remaining: MaxResponseBodyBytes + 100}
	if _, err := readResponseBody(body, 0); err == nil {
		t.Fatal("oversized body accepted")
	}
	if body.remaining != 99 {
		t.Fatalf("read %d bytes past the limit, want exactly one probe byte", 100-body.remaining)
	}
}

func TestReadResponseBodySizedAllocatesOnce(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 40_000)
	reader := bytes.NewReader(nil)
	allocs := testing.AllocsPerRun(20, func() {
		reader.Reset(data)
		got, err := readResponseBody(reader, int64(len(data)))
		if err != nil || len(got) != len(data) {
			t.Fatal(err)
		}
	})
	if allocs != 1 {
		t.Fatalf("sized read made %v allocations, want 1", allocs)
	}
}

func TestReadResponseBodyCapsPreallocationForLargeDeclaredLength(t *testing.T) {
	for _, declared := range []int64{responseBodyPresizeLimit + 1, MaxResponseBodyBytes} {
		got, err := readResponseBody(bytes.NewReader([]byte("ok")), declared)
		if err != nil {
			t.Fatalf("declared %d: %v", declared, err)
		}
		if string(got) != "ok" {
			t.Fatalf("declared %d: got %q, want %q", declared, got, "ok")
		}
		if cap(got) > 4096 {
			t.Fatalf("declared %d: cap(got)=%d exceeds small growth cap (preallocation limit not enforced)", declared, cap(got))
		}
	}
}

func TestParsedServerCacheIsPerClient(t *testing.T) {
	firstClient := &Client{Server: "http://one.test/base"}
	secondClient := &Client{Server: "http://two.test/"}
	first, err := firstClient.serverURLs.parse(firstClient.Server)
	if err != nil {
		t.Fatal(err)
	}
	other, err := secondClient.serverURLs.parse(secondClient.Server)
	if err != nil || other == first || other.Host != "two.test" {
		t.Fatalf("incorrect second server: %v, %v", other, err)
	}
	again, err := firstClient.serverURLs.parse(firstClient.Server)
	if err != nil || again != first || again.Path != "/base/" {
		t.Fatalf("first server reparsed or unnormalized: %v, %v", again, err)
	}
	if _, err := firstClient.serverURLs.parse("http://bad host/"); err == nil {
		t.Fatal("invalid server accepted")
	}
	if again, err := firstClient.serverURLs.parse(firstClient.Server); err != nil || again != first {
		t.Fatalf("failed parse evicted the cached server: %v", err)
	}
	firstClient.Server = "http://one.test/updated"
	if updated, err := firstClient.serverURLs.parse(firstClient.Server); err != nil || updated == first || updated.Path != "/updated/" {
		t.Fatalf("server update ignored: %v, %v", updated, err)
	}
}

func TestRequestBuildersKeepURLsAndContext(t *testing.T) {
	for _, server := range []string{"http://h.test/", "http://h.test/prefix/", "http://h.test/a/../b/", "http://h.test/prefix", "https://u:p@h.test:8443/x/?q=1"} {
		for _, id := range []string{"key_1", ".", "..", "a/b", "a b", "%2F", "ü", "?x=1#f"} {
			req, err := NewGetKeysIdRequest(server, id)
			if err != nil {
				t.Fatal(err)
			}
			want, err := oldResolve(normalizeClientServer(server), "/api/v1/admin/keys/"+escapeDotPathParameter(url.PathEscape(id)))
			if err != nil {
				t.Fatal(err)
			}
			if req.URL.String() != want {
				t.Fatalf("server %q id %q: %s, want %s", server, id, req.URL, want)
			}
		}
	}
	enabled, prefix, limit := "true", "a&b=c", 5
	req, err := NewGetKeysRequest("http://h.test/", &GetKeysParams{Enabled: &enabled, Prefix: &prefix, Limit: &limit})
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.RawQuery != "enabled=true&prefix=a%26b%3Dc&limit=5" {
		t.Fatalf("query %q", req.URL.RawQuery)
	}
	if req, err = NewGetKeysRequest("http://h.test/", &GetKeysParams{}); err != nil || req.URL.RawQuery != "" || req.URL.ForceQuery {
		t.Fatalf("empty params query %q, %v", req.URL.RawQuery, err)
	}
	client, err := NewClient("http://h.test/", WithHTTPClient(newCannedDoer("application/json", []byte("{}"))))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recovered := recover(); recovered != "nil context" {
			t.Fatalf("nil context recovered %v, want Request.WithContext's panic", recovered)
		}
	}()
	//nolint:staticcheck // the nil context is the behaviour under test
	_, _ = client.GetInfo(nil)
}

func oldResolve(server, path string) (string, error) {
	base, err := url.Parse(server)
	if err != nil {
		return "", err
	}
	resolved, err := base.Parse("." + path)
	if err != nil {
		return "", err
	}
	request, err := http.NewRequest(http.MethodGet, resolved.String(), nil)
	if err != nil {
		return "", err
	}
	return request.URL.String(), nil
}

func TestReadResponseBodyAtLimit(t *testing.T) {
	for _, declared := range []int64{responseBodyPresizeLimit, MaxResponseBodyBytes, -1} {
		body := &countingBody{remaining: MaxResponseBodyBytes}
		data, err := readResponseBody(body, declared)
		if err != nil || int64(len(data)) != MaxResponseBodyBytes || body.remaining != 0 {
			t.Fatalf("declared %d: read %d bytes, %d remaining, %v", declared, len(data), body.remaining, err)
		}
	}
	body := &countingBody{remaining: MaxResponseBodyBytes + 100}
	if _, err := readResponseBody(body, -1); !errors.Is(err, errResponseBodyTooLarge) || body.remaining != 99 {
		t.Fatalf("unknown-length oversized body: %d bytes remaining, %v", body.remaining, err)
	}
}

type requestDoerFunc func(*http.Request) (*http.Response, error)

func (do requestDoerFunc) Do(req *http.Request) (*http.Response, error) { return do(req) }

func TestTypedRequestsPropagateDeadlineAndCancellation(t *testing.T) {
	for _, withBody := range []bool{false, true} {
		t.Run(fmt.Sprint(withBody), func(t *testing.T) {
			deadline := time.Now().Add(time.Minute)
			ctx, cancel := context.WithDeadline(t.Context(), deadline)
			defer cancel()
			doer := requestDoerFunc(func(req *http.Request) (*http.Response, error) {
				if got, ok := req.Context().Deadline(); !ok || !got.Equal(deadline) {
					t.Fatalf("transport deadline = %v, want %v", got, deadline)
				}
				cancel()
				select {
				case <-req.Context().Done():
					return nil, req.Context().Err()
				default:
					t.Fatal("transport context did not cancel")
					return nil, nil
				}
			})
			client, err := NewClientWithResponses("https://example.test", WithHTTPClient(doer))
			if err != nil {
				t.Fatal(err)
			}
			if withBody {
				_, err = client.PostAuthCacheFlushWithResponse(ctx, nil, PostAuthCacheFlushJSONRequestBody{})
			} else {
				_, err = client.GetInfoWithResponse(ctx)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("request error = %v, want cancellation", err)
			}
		})
	}
}
