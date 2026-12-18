package busbar

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func finalSchemaResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestKeyRotationConflictPreservesKnownAppliedOutcome(t *testing.T) {
	response := finalSchemaResponse(`{"operation":"key.rotate","resource":"key:key-1","effect":"applied","recovery":"rotate_with_new_action","credential_recoverable":false,"error":{"code":"mutation_applied","message":"cache refresh failed"}}`)
	response.StatusCode = http.StatusConflict
	response.Header.Set("X-Request-Id", "rotate-request")
	parsed, err := ParsePostKeysIdRotateResponse(response)
	if err != nil || parsed.JSON409 == nil {
		t.Fatalf("409 rotation response: %v", err)
	}
	outcome, err := parsed.JSON409.AsMutationAppliedError()
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Effect != Applied || outcome.Resource != "key:key-1" ||
		outcome.Operation != "key.rotate" || outcome.Recovery != "rotate_with_new_action" || outcome.CredentialRecoverable != false || outcome.Error.Code != MutationApplied {
		t.Fatalf("409 lost known mutation effect: %#v", outcome)
	}
	if headers := parsed.Headers409; headers == nil || headers.XRequestId == nil || *headers.XRequestId != "rotate-request" {
		t.Fatalf("409 lost the request ID: %#v", headers)
	}
}

func TestKeyRotation503PreservesOrdinaryUnavailableError(t *testing.T) {
	response := finalSchemaResponse(`{"error":{"code":"unavailable","message":"preparation failed"}}`)
	response.StatusCode = http.StatusServiceUnavailable
	parsed, err := ParsePostKeysIdRotateResponse(response)
	if err != nil || parsed.JSON503 == nil {
		t.Fatalf("503 error response: %v", err)
	}
	if parsed.JSON503.Error.Code != "unavailable" || parsed.JSON503.Error.Message != "preparation failed" {
		t.Fatalf("503 error changed: %#v", parsed.JSON503)
	}
}
