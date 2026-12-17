package busbar

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestStreamEventModelsMatchSchema(t *testing.T) {
	spec, err := os.ReadFile("openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(spec, &document); err != nil {
		t.Fatal(err)
	}
	models := map[string]reflect.Type{
		"AuditEntry":      reflect.TypeFor[AuditEntry](),
		"UnitRecord":      reflect.TypeFor[UnitRecord](),
		"LiveStreamClose": reflect.TypeFor[LiveStreamClose](),
	}
	streams := 0
	for name, raw := range document.Components.Schemas {
		var schema struct {
			Events map[string]struct {
				Ref string `json:"$ref"`
			} `json:"x-busbar-events"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		if len(schema.Events) != 0 {
			streams++
		}
		for event, target := range schema.Events {
			model := strings.TrimPrefix(target.Ref, "#/components/schemas/")
			if _, ok := models[model]; !ok {
				t.Errorf("%s event %q carries %q, which has no SDK model", name, event, target.Ref)
			}
		}
	}
	if streams == 0 {
		t.Fatal("expected event stream schemas with x-busbar-events")
	}

	var closeSchema struct {
		Properties map[string]struct {
			KnownValues []string `json:"x-busbar-known-values"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(document.Components.Schemas["LiveStreamClose"], &closeSchema); err != nil {
		t.Fatal(err)
	}
	var fields []string
	closeType := models["LiveStreamClose"]
	for i := range closeType.NumField() {
		tag, _, _ := strings.Cut(closeType.Field(i).Tag.Get("json"), ",")
		fields = append(fields, tag)
	}
	slices.Sort(fields)
	slices.Sort(closeSchema.Required)
	if properties := slices.Sorted(maps.Keys(closeSchema.Properties)); !slices.Equal(fields, properties) || !slices.Equal(fields, closeSchema.Required) {
		t.Fatalf("LiveStreamClose fields %v, schema properties %v, required %v", fields, properties, closeSchema.Required)
	}
	known := []LiveStreamCloseReason{LiveStreamCloseSlowReader, LiveStreamCloseDraining, LiveStreamCloseUnavailable, LiveStreamCloseCursorExpired}
	var want []LiveStreamCloseReason
	for _, value := range closeSchema.Properties["reason"].KnownValues {
		want = append(want, LiveStreamCloseReason(value))
	}
	if !slices.Equal(known, want) {
		t.Fatalf("LiveStreamClose reasons %v, schema lists %v", known, want)
	}
}

func TestLiveStreamCloseDecodesCloseEvent(t *testing.T) {
	var event LiveStreamClose
	if err := json.Unmarshal([]byte(`{"reason":"draining","message":"node is shutting down"}`), &event); err != nil {
		t.Fatal(err)
	}
	if event.Reason != LiveStreamCloseDraining || event.Message != "node is shutting down" {
		t.Fatalf("decoded close event %+v", event)
	}
}
