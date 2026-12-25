# busbar-go


A typed Go client for the Busbar 1.6.0 Admin API (`/api/v1/admin`), over HTTP or HTTPS. It is a standalone SDK and is not linked into the Busbar distribution.

| | |
|---|---|
| **Kind** | SDK (Go client) |
| **Module** | `github.com/GetBusbar/busbar-go` |
| **Busbar** | Admin API, OpenAPI `info.version` 1.6.0 |
| **License** | Apache-2.0 |
| **Project** | [Busbar](https://github.com/GetBusbar/busbar) |

The client is generated from the typed OpenAPI 3.1 schema in [`openapi.json`](./openapi.json) with [`oapi-codegen`](https://github.com/oapi-codegen/oapi-codegen) v2. It includes typed response models such as `InfoView`. Open configuration values and response unions keep the shapes the schema defines.

```go
import busbar "github.com/GetBusbar/busbar-go"
```

## Versioning

- **SDK version:** the newest `v0.x.y` tag on this repo, listed on the
  [releases page](https://github.com/GetBusbar/busbar-go/releases). The SDK has its
  own semantic version, separate from the version of the Busbar server it talks to. This
  README does not state an SDK version on purpose. A Go module's version is a git tag,
  and there is no in-repo manifest to check a written number against.
- **Generated from:** busbar OpenAPI `info.version` `1.6.0`, the bundled [`openapi.json`](./openapi.json).

The SDK targets the Busbar 1.6.0 `/api/v1/admin` surface. `scripts/check-readme-versions.sh` checks that the spec version written above matches `openapi.json`. The script requires `jq`.

Go modules are published through git tags, so there is no package registry. `go get` fetches the module straight from this repo:

```bash
go get github.com/GetBusbar/busbar-go@latest   # or @vX.Y.Z to pin an exact release
```

> **Unreleased `v0.5.0` docs:** This branch documents the upcoming `v0.5.0` SDK for Busbar `1.6.0`, which authenticates with `Authorization: Bearer <token>` (replacing the retired `x-admin-token` header from `v0.4.0`). Until `v0.5.0` is tagged, `@latest` resolves to `v0.4.0`; to use the Busbar `1.6.0` client from this branch before release, pin a commit SHA (`go get github.com/GetBusbar/busbar-go@<commit>`).

### History

`v0.2.0` was a breaking release. The busbar `1.5.0` spec added `operationId`s, which renamed every generated symbol.

## Usage

The Admin API authenticates with `Authorization: Bearer <token>`. Attach the credential with a request editor, then call `GET /info` (see [`examples/info`](./examples/info)). The example uses a plaintext local development endpoint. In production, use an `https://` URL.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	busbar "github.com/GetBusbar/busbar-go"
)

func main() {
	client, err := busbar.NewClientWithResponses(
		"http://localhost:8081",
		busbar.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer YOUR_ADMIN_TOKEN")
			return nil
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := client.GetInfoWithResponse(ctx)
	if err != nil {
		log.Fatal(err)
	}
	if status := resp.StatusCode(); status != http.StatusOK {
		log.Fatalf("unexpected status %d", status)
	}
	if resp.JSON200 == nil {
		log.Fatal("HTTP 200 response did not include a JSON body")
	}

	// resp.JSON200 is *InfoView and exposes the Engine build and readiness.
	info := resp.JSON200
	fmt.Println("busbar version:", info.Version)
	fmt.Println("ready:", info.Readiness.Ready)
	fmt.Println("config generation:", info.ConfigGeneration)
}
```

`InfoView.ApiRevision` identifies the API revision. `InfoView.ConfigGeneration` tracks published configuration across restarts. For inventory and per-instance views, use `GetKindsWithResponse` and the generated `GetKindsKindInstances*` methods.

## Request and response safeguards

### HTTP client defaults

The default HTTP client has a 60-second timeout (`DefaultHTTPTimeout`), longer than the 30-second maximum `wait` of the audit and records long-poll reads. It enforces TLS 1.2+ and follows redirects only within the original origin (same scheme, host and port), so bearer credentials are never sent to another origin. If you pass your own client with `WithHTTPClient`, that client's redirect and timeout policy applies instead. For long-lived SSE streams, pass `NewStreamingHTTPClient()` with `WithHTTPClient`: it disables the overall request timeout while preserving the same-origin redirect policy and TLS 1.2+ transport defaults. Set a context deadline for each operation.

A custom doer that wraps an `http.Client` (for logging, metrics or retries) must also implement `ClosesRequestBody() bool` and return `true`. After `Do` returns, the transport may still be reading a request body that a request editor installed. Without that method, the SDK closes that body as soon as `Do` returns.

### Response size and parse errors

Buffered `WithResponse` calls and standalone response parsers accept bodies up to `MaxResponseBodyBytes` (64 MiB). They may read one extra byte to detect a body that is too large. For larger responses, use the raw client methods, then stream and close the response body yourself.

`ResponseParseError` keeps the HTTP response metadata and buffered `Body` bytes when a read or decode fails. Its message includes only the HTTP status code when one is available, so sensitive response payloads are not formatted into error strings, while `Body` lets callers recover one-time credentials if decoding fails after a write. Use `errors.Is` and `errors.As` to inspect the original error.

### Streaming responses (SSE)

`GetAuditStreamWithResponse` and `GetRecordsStreamWithResponse` return on HTTP 200 with `resp.HTTPResponse.Body` still open and unread. Read SSE events as they arrive and close the body when you are done. The request context stays active while you read. The typed response's `Body` byte slice is empty. Non-200 responses still go through the bounded response parser and decode the declared JSON errors.

The stream ends with a `close` event. Decode its `data` into `LiveStreamClose` and compare `Reason` with the `LiveStreamClose*` constants. The reason set is extensible.

### Record attribute filters

`GetRecordsParams` has no field for the dynamic `attr.<name>=<value>` filters. Pass `WithRecordAttributeFilter(name, value)` to `GetRecords` or `GetRecordsWithResponse`, one editor per attribute.

### Key updates (three-state fields)

`UpdateKeyReq` distinguishes "leave unchanged", "set" and "clear" for the group and expiry fields:

| Goal | Group | Expiry |
|---|---|---|
| Keep the current value | leave `Group` and `GroupNull` unset | leave `ExpiresAt` and `ExpiresAtNull` unset |
| Set a new value | non-nil `Group` | non-nil `ExpiresAt` (Unix seconds) |
| Clear the value | `GroupNull: true` | `ExpiresAtNull: true` |

Setting a pointer and its matching null flag together returns a JSON encoding error.

### Trust approval and revocation

Set `TrustKeyReq.ExpectedDigest` to the digest you reviewed in `GET /trust`. A nil pointer sends an explicit JSON null, so use nil only when the reviewed value was null. The server returns 428 if the digest is omitted and 409 if it is stale.

When you accept external JSON, check that the property is present before decoding into `TrustKeyReq`. Go decodes an omitted property and an explicit null to the same nil pointer.

### Key grants

For typed key mint and patch requests, use `CreateKeyReq.Set` or `UpdateKeyReq.Set` with the plane's `grant_field` from `GET /kinds`, and pass a pointer to the grant list. The generated key views expose grant fields through `Get`, which returns separate results for an absent grant, JSON null and an empty list.

### Extension fields in group and hook requests

For group and hook POST/PUT requests, the typed client and request builders include any entries you set in `AdditionalProperties`.

Decoding external JSON directly into a `JSONRequestBody` uses ordinary Go struct field matching and honors `Decoder.DisallowUnknownFields()`. To keep extension fields and exact generic numbers, decode into the matching base model instead, then convert it when you call the SDK. The base models are `PostGroupsJSONBody`, `PutGroupsNameJSONBody`, `PostHooksJSONBody` and `PutHooksNameJSONBody`.

If you store or forward request JSON yourself, marshal the base model so the extensions are included. Calling `json.Marshal` directly on the defined `JSONRequestBody` type encodes only its declared fields and drops `AdditionalProperties`.

```go
var group busbar.PostGroupsJSONBody
if err := json.NewDecoder(input).Decode(&group); err != nil {
    return err
}
req, err := busbar.NewPostGroupsRequest(server, nil, busbar.PostGroupsJSONRequestBody(group))
```

### Exact Count values

In Go, Count fields use `encoding/json.Number` so their exact decimal digits are kept. This covers fractional counts and integers beyond the exact integer range of `float64`. On the wire, a Count is still a JSON **number**, never a quoted string.

Use `count.String()` to inspect or keep the exact decimal value. Converting with `Float64()` can lose precision. Count has a scale of six decimal places. This representation does not compute prices and does not change money values supplied by the server.

### Config settings requests

`PutConfigSettingsJSONRequestBody` keeps the generated request union's JSON methods. Choose the constructor for the kind of edit:

- `FromPutConfigSettingsJSONBody0`: root settings.
- `FromPutConfigSettingsJSONBody1`: document or catalog edits.
- `FromPutConfigSettingsJSONBody2`: instance edits. These also need the current strong config ETag and an idempotency key in `PutConfigSettingsParams`.

### Standalone response parsers

When you call a standalone `Parse*Response` function, pass a response body whose `Close` returns without draining. If the response came from `http.ReadResponse`, wrap `resp.Body` with `WithResponseAbort` and pass a callback that closes the underlying connection. The parser calls that callback before closing a body that is too large or that arrives on a status without content, such as 205. When a standalone parser returns an open event stream, closing the stream also calls the callback first.

## Building & Testing

```bash
go build ./...
go test ./...
```

## Regenerating the client

The committed client (`client.gen.go`) is generated from `openapi.json`. To regenerate it:

```bash
make generate     # adapts Count fields, then runs the pinned oapi-codegen
make check-drift  # regenerates and compares the result with the committed client
```

`make generate` runs `GOWORK=off go generate ./...`, so an enclosing Go workspace cannot override the tool dependency pinned in `go.mod`. The local templates in `templates/` keep the SDK safeguards when the client is regenerated, including the three-state key patch and the config request union JSON methods.

### How generation adapts the schema

`internal/generate` reads the canonical `openapi.json` without modifying it. It applies `x-busbar-count-scale: 6` and the declared `x-busbar-exact-number` profile to a temporary derived schema:

- Numeric Count values become `json.Number`.
- Decimal-string fields, including ledger rate history, stay strings.
- Annotated 64-bit integers become `uint64` or `int64`, including unsigned settings limits.
- Audit, config history and record time bounds become `uint64`.
- Numeric wire forms stay numeric, and unannotated numeric fields keep their declared types.
- Optional `If-Match` headers are declared on hook attachment `PUT` and `DELETE` when the pinned schema omits them.

The generator stages and rewrites the Go source before it replaces `client.gen.go`.

Generated union accessors and response parsers also decode generic JSON values as `json.Number`. You can decode settings, edit them and encode them again without rounding large integers or exact decimals. Concrete typed numeric fields keep their declared types.

### Exporting the derived schema

To inspect the adapted schema, set `BUSBAR_GO_DERIVED_SCHEMA` to an output path. The export:

- rejects paths that are aliases of `openapi.json` or `client.gen.go`;
- replaces the destination entry with a private file, even when the destination is a symlink to another file.

## Security

See [SECURITY.md](./SECURITY.md) for how to report vulnerabilities.

## License

Apache-2.0. See [LICENSE](LICENSE).
