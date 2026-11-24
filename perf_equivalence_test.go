package busbar

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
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
		{new(Error), false},
		{new(json.RawMessage), false},
		{new(json.Number), false},
		{new(AdjustmentResponse), false},   // union: own UnmarshalJSON
		{new(AuditChainRecordView), false}, // additional properties: own UnmarshalJSON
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
		func() any { return new(AdjustmentResponse) },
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
		`{"config_version":"x"}`, `{"config_version":-1}`, `{"config_version":1e400}`,
		`{"config_version":18446744073709551616}`, `{"started_at":null}`, `{"unknown":[1,{"a":2}]}`,
		`{"items":[{"created_at":1.5,"labels":{"a":1}}],"next_cursor":7}`,
		`{"items":[{"id":"k","labels":{"a":"b"},"allowed_pools":["p",null]}]}`,
		`{"error":{"code":"x","message":"y"}}`, `{"error":"flat"}`,
		`{"configuration":{"a":1e400,"b":[1,2.5,{"c":18446744073709551615}]},"config_version":3}`,
		`{"next":{"next":{"name":"x"}},"Items":[{"Name":"y"}],"value":{"n":9007199254740993}}`,
		`{"applied":"no"}`, `{"auth":{"chain":[1]}}`,
		`{"hash":"00","node":1,"extra":1e400,"more":{"x":9007199254740993}}`,
		`{"total":{"requests":3,"tokens_input":170141183460469231731687303715884.105727}}`,
		`{"hash":"h","key_id":null,"seq":"1","fields":["a","b"],"nested":[["x"]]}`,
		`{"hash":"h","signature":7}`, `{"hash":"h","bad":1}`, `{"hash":"h","bad":{"x":"y"}}`,
		`{"Hash":"h","hash":"i","hash":"j"}`, string(benchAuditRangeBody(2)),
	}
	for _, input := range inputs {
		for _, target := range targets {
			fast, oracle := target(), target()
			// The SDK requires an actual number token for a numeric union arm.
			// Its string/null behavior is covered by the exact adjustment tests.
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

func TestParseServerURLReusesOnlyIdenticalServer(t *testing.T) {
	first, err := parseServerURL("http://one.test/base/")
	if err != nil {
		t.Fatal(err)
	}
	again, err := parseServerURL("http://one.test/base/")
	if err != nil || again != first {
		t.Fatalf("identical server reparsed: %v", err)
	}
	other, err := parseServerURL("http://two.test/")
	if err != nil || other == first || other.Host != "two.test" {
		t.Fatalf("different server reused: %v %v", other, err)
	}
	if _, err := parseServerURL("http://bad host/"); err == nil {
		t.Fatal("invalid server accepted")
	}
	if last, err := parseServerURL("http://two.test/"); err != nil || last != other {
		t.Fatalf("failed parse replaced the cached server: %v", err)
	}
}

func TestRequestBuildersKeepURLsAndContext(t *testing.T) {
	for _, server := range []string{"http://h.test/", "http://h.test/prefix/", "http://h.test/a/../b/", "http://h.test/prefix", "https://u:p@h.test:8443/x/?q=1"} {
		for _, id := range []string{"key_1", ".", "..", "a/b", "a b", "%2F", "ü", "?x=1#f"} {
			req, err := NewGetKeysIdRequest(server, id)
			if err != nil {
				t.Fatal(err)
			}
			want, err := oldResolve(server, "/api/v1/admin/keys/"+escapeDotPathParameter(url.PathEscape(id)))
			if err != nil {
				t.Fatal(err)
			}
			if req.URL.String() != want {
				t.Fatalf("server %q id %q: %s, want %s", server, id, req.URL, want)
			}
		}
	}
	enabled, prefix, limit := "true", "a&b=c", "5"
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
