package busbar

import (
	"encoding/json"
	"testing"
)

func TestViewPagePreservesWideAsOf(t *testing.T) {
	const timestamp uint64 = 1793836800123
	var page ViewPage
	if err := json.Unmarshal([]byte(`{"as_of":1793836800123}`), &page); err != nil {
		t.Fatal(err)
	}
	if page.AsOf != timestamp {
		t.Errorf("as_of = %d, want %d", page.AsOf, timestamp)
	}
}

func TestParseInstancesResponsePreservesWideStateSince(t *testing.T) {
	const timestamp uint64 = 2147483648
	response, err := ParseGetKindsKindInstancesResponse(finalSchemaResponse(`{"items":[{"state":{"since":2147483648}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if response.JSON200 == nil || len(response.JSON200.Items) != 1 {
		t.Fatal("expected one instance in the response")
	}
	if since := response.JSON200.Items[0].State.Since; since != timestamp {
		t.Errorf("state.since = %d, want %d", since, timestamp)
	}
}

func TestMetricAccessorsPreservePrecision(t *testing.T) {
	const want float64 = 16777217
	var item MetricFamily_Series_Item
	if err := json.Unmarshal([]byte(`{"value":16777217,"count":16777217,"sum":16777217,"buckets":[{"le":"+Inf","count":16777217}]}`), &item); err != nil {
		t.Fatal(err)
	}
	sample, err := item.AsMetricSample()
	if err != nil {
		t.Fatal(err)
	}
	histogram, err := item.AsMetricHistogram()
	if err != nil {
		t.Fatal(err)
	}
	if len(histogram.Buckets) != 1 {
		t.Fatal("expected one histogram bucket")
	}
	for name, value := range map[string]*float64{
		"value": sample.Value, "count": histogram.Count,
		"sum": histogram.Sum, "bucket count": histogram.Buckets[0].Count,
	} {
		if value == nil {
			t.Errorf("%s is nil", name)
		} else if *value != want {
			t.Errorf("%s = %v, want %v", name, *value, want)
		}
	}
}
