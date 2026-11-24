package busbar

import (
	"encoding/json"
	"testing"
)

func TestTrustKeyReqPreservesDigestPresence(t *testing.T) {
	const key = "instance/peer"
	var request TrustKeyReq
	if err := json.Unmarshal([]byte(`{"key":"instance/peer","expected_digest":null}`), &request); err == nil {
		t.Fatal("explicit null digest was accepted")
	}
	for _, body := range []string{`{"key":"instance/peer"}`, `{"expected_digest":"reviewed","key":"instance/peer"}`} {
		request = TrustKeyReq{}
		if err := json.Unmarshal([]byte(body), &request); err != nil || request.Key != key {
			t.Fatalf("decode %s: %+v, %v", body, request, err)
		}
		if request.ExpectedDigest == nil && body != `{"key":"instance/peer"}` {
			t.Fatal("lost supplied digest")
		}
	}
}
