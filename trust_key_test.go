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

func TestTrustKeyReqStagesDigestUpdates(t *testing.T) {
	digest := "before"
	request := TrustKeyReq{Key: "old", ExpectedDigest: &digest}
	for _, body := range []string{`{"expected_digest":null,"expected_digest":"after"}`, `{"expected_digest":false,"expected_digest":"after"}`, `{"expected_digest":"after","key":false}`} {
		if err := json.Unmarshal([]byte(body), &request); err == nil || request.Key != "old" || digest != "before" {
			t.Fatalf("invalid update %s changed guard: %+v, %v", body, request, err)
		}
	}
	if err := json.Unmarshal([]byte(`{"expected_digest":"after"}`), &request); err != nil || request.ExpectedDigest != &digest || digest != "after" {
		t.Fatalf("failed to update existing guard: %+v, %v", request, err)
	}
}
