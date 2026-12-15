package busbar

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// readEndlessResponse returns an http.ReadResponse result whose chunked body
// never ends, so closing it drains until the connection is closed.
func readEndlessResponse(t *testing.T, head string) (*http.Response, net.Conn) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	go func() {
		if _, err := io.WriteString(server, head+"\r\nTransfer-Encoding: chunked\r\n\r\n"); err != nil {
			return
		}
		for {
			if _, err := io.WriteString(server, "8\r\n: ping\n\n\r\n"); err != nil {
				return
			}
		}
	}()
	rsp, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatal(err)
	}
	return rsp, client
}

func requireReturns(t *testing.T, what string, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); run() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s blocked draining the response", what)
	}
}

func TestResetContentAbortsBeforeClose(t *testing.T) {
	rsp, conn := readEndlessResponse(t, "HTTP/1.1 205 Reset Content\r\nContent-Type: application/json")
	aborts := 0
	rsp.Body = WithResponseAbort(rsp.Body, func() { aborts++; _ = conn.Close() })
	var parsed *GetInfoResponse
	var err error
	requireReturns(t, "parsing a 205", func() { parsed, err = ParseGetInfoResponse(rsp) })
	if err != nil || parsed.StatusCode() != http.StatusResetContent || len(parsed.Body) != 0 {
		t.Fatalf("parsed 205 = (%+v, %v)", parsed, err)
	}
	if aborts != 1 {
		t.Fatalf("abort ran %d times, want once", aborts)
	}
}

func TestStandaloneStreamCloseAborts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		parse func(*http.Response) error
	}{
		{"audit", func(rsp *http.Response) error { _, err := ParseGetAuditStreamResponse(rsp); return err }},
		{"records", func(rsp *http.Response) error { _, err := ParseGetRecordsStreamResponse(rsp); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rsp, conn := readEndlessResponse(t, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream")
			aborts := 0
			rsp.Body = WithResponseAbort(rsp.Body, func() { aborts++; _ = conn.Close() })
			if err := tc.parse(rsp); err != nil {
				t.Fatal(err)
			}
			event := make([]byte, 8)
			if _, err := io.ReadFull(rsp.Body, event); err != nil || string(event) != ": ping\n\n" {
				t.Fatalf("read event %q, %v", event, err)
			}
			if aborts != 0 {
				t.Fatal("stream aborted before the caller closed it")
			}
			requireReturns(t, "closing the stream", func() { _ = rsp.Body.Close(); _ = rsp.Body.Close() })
			if aborts != 1 {
				t.Fatalf("abort ran %d times, want once", aborts)
			}
		})
	}
}

func TestStandaloneStreamWithoutAbortKeepsBody(t *testing.T) {
	body := io.NopCloser(errorReader{})
	rsp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}
	if _, err := ParseGetAuditStreamResponse(rsp); err != nil {
		t.Fatal(err)
	}
	if rsp.Body != body {
		t.Fatalf("parser replaced a body without an abort callback: %T", rsp.Body)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("unexpected read") }

// stalledBody fails its reads and, like a draining transport body, blocks in
// Close until the response is aborted.
type stalledBody struct{ aborted chan struct{} }

var errStalledRead = errors.New("connection reset mid-body")

func (stalledBody) Read([]byte) (int, error) { return 0, errStalledRead }

func (b stalledBody) Close() error {
	select {
	case <-b.aborted:
	case <-time.After(10 * time.Second):
	}
	return nil
}

func TestReadErrorAbortsBeforeClose(t *testing.T) {
	body := stalledBody{aborted: make(chan struct{})}
	aborts := 0
	rsp := &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: WithResponseAbort(body, func() { aborts++; close(body.aborted) }),
	}
	var err error
	requireReturns(t, "parsing a failed read", func() { _, err = ParseGetInfoResponse(rsp) })
	if !errors.Is(err, errStalledRead) {
		t.Fatalf("parse error = %v, want the read error", err)
	}
	if aborts != 1 {
		t.Fatalf("abort ran %d times, want once", aborts)
	}
}

func TestNestedWithResponseAbortInvokesAllCallbacks(t *testing.T) {
	t.Run("immediate abort on 205", func(t *testing.T) {
		rsp, conn := readEndlessResponse(t, "HTTP/1.1 205 Reset Content\r\nContent-Type: application/json")
		innerAborts, outerAborts := 0, 0
		rsp.Body = WithResponseAbort(rsp.Body, func() { innerAborts++; _ = conn.Close() })
		rsp.Body = WithResponseAbort(rsp.Body, func() { outerAborts++ })
		var parsed *GetInfoResponse
		var err error
		requireReturns(t, "parsing a 205 with nested abort wrappers", func() { parsed, err = ParseGetInfoResponse(rsp) })
		if err != nil || parsed.StatusCode() != http.StatusResetContent {
			t.Fatalf("parsed 205 = (%+v, %v)", parsed, err)
		}
		if innerAborts != 1 || outerAborts != 1 {
			t.Fatalf("aborts = (inner=%d, outer=%d), want (1, 1)", innerAborts, outerAborts)
		}
	})

	t.Run("standalone stream close", func(t *testing.T) {
		rsp, conn := readEndlessResponse(t, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream")
		innerAborts, outerAborts := 0, 0
		rsp.Body = WithResponseAbort(rsp.Body, func() { innerAborts++; _ = conn.Close() })
		rsp.Body = WithResponseAbort(rsp.Body, func() { outerAborts++ })
		if _, err := ParseGetAuditStreamResponse(rsp); err != nil {
			t.Fatal(err)
		}
		if innerAborts != 0 || outerAborts != 0 {
			t.Fatalf("stream aborted prematurely: inner=%d outer=%d", innerAborts, outerAborts)
		}
		requireReturns(t, "closing nested abortable stream", func() { _ = rsp.Body.Close(); _ = rsp.Body.Close() })
		if innerAborts != 1 || outerAborts != 1 {
			t.Fatalf("aborts = (inner=%d, outer=%d), want (1, 1)", innerAborts, outerAborts)
		}
	})
}
