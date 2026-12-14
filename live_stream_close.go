package busbar

// LiveStreamClose is the `data` of the `close` event, the last event of a
// GetAuditStream or GetRecordsStream SSE stream. It says why the stream ended;
// reconnect with `Last-Event-ID` set to the last event read.
//
// The schema is referenced only from the streams' event metadata, so the
// generator does not emit it. TestStreamEventModelsMatchSchema keeps this
// declaration in step with openapi.json.
type LiveStreamClose struct {
	// Message is core-written English; never parse it.
	Message string `json:"message"`

	// Reason is why the stream ended. Expect values beyond the known constants.
	Reason LiveStreamCloseReason `json:"reason"`
}

// LiveStreamCloseReason is an extensible reason for a LiveStreamClose.
type LiveStreamCloseReason string

// Known LiveStreamCloseReason values.
const (
	// LiveStreamCloseSlowReader: the reader took no event for the stream's
	// longest wait while one page was queued ahead of it.
	LiveStreamCloseSlowReader LiveStreamCloseReason = "slow_reader"
	// LiveStreamCloseDraining: the node is shutting down; reconnect to it, or
	// to another node.
	LiveStreamCloseDraining LiveStreamCloseReason = "draining"
	// LiveStreamCloseUnavailable: the chain did not answer; reconnect to read
	// on from the last event.
	LiveStreamCloseUnavailable LiveStreamCloseReason = "unavailable"
	// LiveStreamCloseCursorExpired: the stream's position is no longer
	// retained; the events after it are lost.
	LiveStreamCloseCursorExpired LiveStreamCloseReason = "cursor_expired"
)
