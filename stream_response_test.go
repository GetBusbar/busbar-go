package busbar

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type streamResponseDoer func(*http.Request) (*http.Response, error)

func (d streamResponseDoer) Do(req *http.Request) (*http.Response, error) {
	return d(req)
}

func TestWithResponseReturnsOpenEventStreams(t *testing.T) {
	type result struct {
		response *http.Response
		buffered []byte
		err      error
	}
	for _, tt := range []struct {
		name string
		call func(context.Context, *ClientWithResponses) result
	}{
		{"audit", func(ctx context.Context, client *ClientWithResponses) result {
			response, err := client.GetAuditStreamWithResponse(ctx, nil)
			if err != nil {
				return result{err: err}
			}
			return result{response.HTTPResponse, response.Body, nil}
		}},
		{"records", func(ctx context.Context, client *ClientWithResponses) result {
			response, err := client.GetRecordsStreamWithResponse(ctx, nil)
			if err != nil {
				return result{err: err}
			}
			return result{response.HTTPResponse, response.Body, nil}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			reader, writer := io.Pipe()
			defer reader.Close()
			defer writer.Close()
			client, err := NewClientWithResponses("https://example.test", WithHTTPClient(streamResponseDoer(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode:    http.StatusOK,
					Header:        http.Header{"Content-Type": {"text/event-stream"}},
					Body:          reader,
					Request:       req,
					ContentLength: -1,
				}, nil
			})))
			if err != nil {
				t.Fatal(err)
			}
			results := make(chan result, 1)
			go func() { results <- tt.call(ctx, client) }()
			var got result
			select {
			case got = <-results:
			case <-ctx.Done():
				t.Fatal("waiting for WithResponse to return before EOF")
			}
			if got.err != nil {
				t.Fatal(got.err)
			}
			if len(got.buffered) != 0 {
				t.Fatalf("WithResponse buffered %d bytes", len(got.buffered))
			}
			if err := got.response.Request.Context().Err(); err != nil {
				t.Fatalf("stream request context ended early: %v", err)
			}

			const event = "event: record\ndata: {}\n\n"
			written := make(chan error, 1)
			go func() {
				_, err := io.WriteString(writer, event)
				written <- err
			}()
			eventRead := make(chan error, 1)
			data := make([]byte, len(event))
			go func() {
				_, err := io.ReadFull(got.response.Body, data)
				eventRead <- err
			}()
			select {
			case err := <-eventRead:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("waiting for the first event before EOF")
			}
			if err := <-written; err != nil {
				t.Fatal(err)
			}
			if string(data) != event {
				t.Errorf("event = %q, want %q", data, event)
			}
			if err := got.response.Body.Close(); err != nil {
				t.Fatal(err)
			}
			if got.response.Request.Context().Err() != context.Canceled {
				t.Error("closing the stream did not cancel its request context")
			}
		})
	}
}

func TestStreamParsersDecodeJSONErrors(t *testing.T) {
	for _, tt := range []struct {
		name  string
		parse func(*http.Response) (*Error, error)
	}{
		{"audit", func(rsp *http.Response) (*Error, error) {
			parsed, err := ParseGetAuditStreamResponse(rsp)
			if err != nil {
				return nil, err
			}
			return parsed.JSON400, nil
		}},
		{"records", func(rsp *http.Response) (*Error, error) {
			parsed, err := ParseGetRecordsStreamResponse(rsp)
			if err != nil {
				return nil, err
			}
			return parsed.JSON400, nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const body = `{"code":"invalid_request"}`
			rsp := &http.Response{
				StatusCode:    http.StatusBadRequest,
				Header:        http.Header{"Content-Type": {"application/problem+json"}},
				Body:          io.NopCloser(strings.NewReader(body)),
				ContentLength: int64(len(body)),
			}
			parsed, err := tt.parse(rsp)
			if err != nil {
				t.Fatal(err)
			}
			if parsed == nil || parsed.Code != "invalid_request" {
				t.Errorf("unexpected error response: %+v", parsed)
			}
		})
	}
}

func TestStreamParsersRejectMissingBody(t *testing.T) {
	for _, tt := range []struct {
		name  string
		parse func(*http.Response) error
	}{
		{"audit", func(rsp *http.Response) error {
			_, err := ParseGetAuditStreamResponse(rsp)
			return err
		}},
		{"records", func(rsp *http.Response) error {
			_, err := ParseGetRecordsStreamResponse(rsp)
			return err
		}},
	} {
		for _, bodyCase := range []struct {
			name string
			body io.ReadCloser
		}{
			{"nil", nil},
			{"http.NoBody", http.NoBody},
		} {
			t.Run(tt.name+"/"+bodyCase.name, func(t *testing.T) {
				rsp := &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/event-stream"}},
					Body:       bodyCase.body,
				}
				err := tt.parse(rsp)
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("got err=%v, want io.ErrUnexpectedEOF", err)
				}
				var parseErr *ResponseParseError
				if !errors.As(err, &parseErr) || parseErr.StatusCode() != http.StatusOK {
					t.Fatalf("expected ResponseParseError with status 200, got %v", err)
				}
			})
		}
	}
}

func TestBufferedStreamErrorsCancelAfterResponseReuse(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(*ClientWithResponses, context.Context) (int, *Error, error)
	}{
		{"audit", func(client *ClientWithResponses, ctx context.Context) (int, *Error, error) {
			response, err := client.GetAuditStreamWithResponse(ctx, nil)
			if err != nil {
				return 0, nil, err
			}
			return response.StatusCode(), response.JSON400, nil
		}},
		{"records", func(client *ClientWithResponses, ctx context.Context) (int, *Error, error) {
			response, err := client.GetRecordsStreamWithResponse(ctx, nil)
			if err != nil {
				return 0, nil, err
			}
			return response.StatusCode(), response.JSON400, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, replacement := range []struct {
				name string
				body io.ReadCloser
			}{
				{"no body", http.NoBody},
				{"next response body", io.NopCloser(strings.NewReader("next response"))},
			} {
				t.Run(replacement.name, func(t *testing.T) {
					var requestContext context.Context
					rsp := &http.Response{
						StatusCode:    http.StatusBadRequest,
						Header:        http.Header{"Content-Type": {"application/problem+json"}},
						ContentLength: -1,
					}
					body := &requestReuseBody{
						Reader: strings.NewReader(`{"code":"invalid_request"}`),
						onClose: func() {
							rsp.StatusCode = http.StatusOK
							rsp.Body = replacement.body
						},
					}
					rsp.Body = body
					client, err := NewClientWithResponses("https://example.test", WithHTTPClient(streamResponseDoer(func(req *http.Request) (*http.Response, error) {
						requestContext = req.Context()
						return rsp, nil
					})))
					if err != nil {
						t.Fatal(err)
					}
					status, parsed, err := tc.call(client, t.Context())
					if err != nil {
						t.Fatal(err)
					}
					if status != http.StatusBadRequest || parsed == nil || parsed.Code != "invalid_request" {
						t.Fatalf("unexpected buffered error: status %d, body %+v", status, parsed)
					}
					if body.closes != 1 {
						t.Errorf("response body closed %d times, want once", body.closes)
					}
					if err := requestContext.Err(); err != context.Canceled {
						t.Errorf("request context error = %v, want canceled", err)
					}
				})
			}
		})
	}
}
