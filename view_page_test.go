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

func TestDescribeDecodesWideRouteIDs(t *testing.T) {
	const routeID uint64 = 2147483648
	var describe Describe
	if err := json.Unmarshal([]byte(`{"runtime":{"plane":{"data_routes":[{"route":2147483648}],"routes":[{"route":2147483648}]}}}`), &describe); err != nil {
		t.Fatal(err)
	}
	if describe.Runtime == nil {
		t.Fatal("expected a runtime in the description")
	}
	plane := describe.Runtime.Plane
	if plane == nil || len(plane.DataRoutes) != 1 || len(plane.Routes) != 1 {
		t.Fatal("expected one data route and one admin route")
	}
	if got := plane.DataRoutes[0].Route; got != routeID {
		t.Errorf("data route ID = %d, want %d", got, routeID)
	}
	if got := plane.Routes[0].Route; got != routeID {
		t.Errorf("admin route ID = %d, want %d", got, routeID)
	}
}

func TestMetricAccessorsPreservePrecision(t *testing.T) {
	const want float64 = 16777217
	var sampleItem MetricFamily_Series_Item
	if err := json.Unmarshal([]byte(`{"labels":{},"value":16777217}`), &sampleItem); err != nil {
		t.Fatal(err)
	}
	if _, err := sampleItem.AsMetricHistogram(); err == nil {
		t.Fatal("sample payload unexpectedly decoded as MetricHistogram")
	}
	sample, err := sampleItem.AsMetricSample()
	if err != nil {
		t.Fatal(err)
	}
	var histogramItem MetricFamily_Series_Item
	if err := json.Unmarshal([]byte(`{"labels":{},"count":16777217,"sum":16777217,"buckets":[{"le":"+Inf","count":16777217}]}`), &histogramItem); err != nil {
		t.Fatal(err)
	}
	if _, err := histogramItem.AsMetricSample(); err == nil {
		t.Fatal("histogram payload unexpectedly decoded as MetricSample")
	}
	histogram, err := histogramItem.AsMetricHistogram()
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
