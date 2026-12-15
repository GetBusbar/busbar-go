# busbar-go (Go SDK)

[![codecov](https://codecov.io/gh/GetBusbar/busbar-go/branch/dev/graph/badge.svg)](https://codecov.io/gh/GetBusbar/busbar-go)

A typed Go client for the **Busbar Admin API** (`/api/v1/admin`).

Generated from the typed OpenAPI 3.1 schema in [`openapi.json`](./openapi.json)
with [`oapi-codegen`](https://github.com/oapi-codegen/oapi-codegen) v2, including
typed response models such as `InfoView`. Open configuration
values and response unions retain their schema-defined shapes.

```
import busbar "github.com/GetBusbar/busbar-go"
```

## Versioning

- **SDK version:** the newest `v0.x.y` tag on this repo, listed on the
  [releases page](https://github.com/GetBusbar/busbar-go/releases). The SDK carries its
  own semantic version, independent of the busbar server it talks to. No number is
  written down here on purpose: a Go module's version is a git tag, with no in-repo
  manifest to check a README claim against, so a hardcoded one would only ever be as
  fresh as the last person who remembered to edit it.
- **Generated from:** busbar OpenAPI `info.version` `1.6.0`, the bundled
  [`openapi.json`](./openapi.json).

It targets the Engine 1.6.0 `/api/v1/admin` surface. SDK updates on
`dev` record the qualified Busbar source revision that supplied the spec.
Release promotion and tagging require an explicit request through the internal
pipeline. See [RELEASING.md](./RELEASING.md).

`scripts/check-readme-versions.sh` checks the documented spec version against
`openapi.json`. Running this maintenance check requires `jq`.

Go modules publish via git tags — there is no registry token. `go get` fetches
straight from this repo:

```bash
go get github.com/GetBusbar/busbar-go@latest   # or @vX.Y.Z to pin an exact release
```

### History

`v0.2.0` was the breaking release: the busbar `1.5.0` spec added `operationId`s, which
renamed every generated symbol.

## Usage

The admin API authenticates with `Authorization: Bearer <token>`. Attach the
credential with a request editor, then call `GET /info` (see [`examples/info`](./examples/info)):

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

`InfoView.ApiRevision` identifies the API revision. `InfoView.ConfigGeneration`
tracks published configuration across restarts. For inventory and per-instance
views, use `GetKindsWithResponse` and the generated `GetKindsKindInstances*`
methods.

## Request and response safeguards

The default HTTP client applies a 30-second timeout (`DefaultHTTPTimeout`) and
follows redirects only within the original origin (scheme, host, and port),
keeping bearer credentials out of cross-origin requests. A client supplied with
`WithHTTPClient` owns its own redirect and timeout policy (use a custom client
without a fixed total timeout for long-lived SSE streams). Use a context
deadline for each operation.

Buffered `WithResponse` calls and standalone response parsers accept bodies up to
`MaxResponseBodyBytes` (64 MiB) and may read one extra byte to detect an oversized
body. For larger responses, use the raw client methods and stream and close the
response body.
`ResponseParseError` retains the HTTP response metadata on read or decode
failures. Its message reports the HTTP status code when available. Use
`errors.Is` and `errors.As` to inspect the original error.

`GetAuditStreamWithResponse` and `GetRecordsStreamWithResponse` return on HTTP
200 with an open, unread `resp.HTTPResponse.Body`. Read SSE events as they
arrive and close the body when finished. The request context remains active
while you read, and the typed response's `Body` byte slice is empty. Non-200
responses still use the bounded response parser and decode declared JSON errors.

To unbind a key's group, pass `UpdateKeyReq{GroupNull: true}`. Leaving both
`Group` and `GroupNull` unset preserves the existing binding; a non-nil `Group`
rebinds it. To clear expiry, pass `UpdateKeyReq{ExpiresAtNull: true}`. Leaving
both `ExpiresAt` and `ExpiresAtNull` unset preserves expiry, and a non-nil
`ExpiresAt` sets it in Unix seconds. Setting the pointer and its corresponding
null flag together returns a JSON encoding error.

For trust approval or revocation, set `TrustKeyReq.ExpectedDigest` to the digest
reviewed in `GET /trust`. A nil pointer sends an explicit JSON null. Use it only
when the reviewed value is null. The server returns 428 for an omitted digest
and 409 for a stale digest. When accepting external JSON, check that the
property is present before decoding into `TrustKeyReq`, since Go decodes an
omitted property and explicit null to the same nil pointer.

For typed key mint and patch requests, use `CreateKeyReq.Set` or
`UpdateKeyReq.Set` with the plane's `grant_field` from `GET /kinds`. Pass a
pointer to the grant list. The generated key views expose grant fields through
`Get`, with separate results for an absent grant, JSON null, and an empty list.

For group and hook POST/PUT requests, the typed client and request builders
include any entries you set in `AdditionalProperties`. Decoding external JSON
directly into a `JSONRequestBody` uses ordinary Go struct field matching and
honors `Decoder.DisallowUnknownFields()`. To retain extension fields and exact
generic numbers, decode into the corresponding base model
(`PostGroupsJSONBody`, `PutGroupsNameJSONBody`, `PostHooksJSONBody`, or
`PutHooksNameJSONBody`) and convert it when calling the SDK. When storing or
forwarding request JSON yourself, marshal the base model to include its
extensions. Direct `json.Marshal` on the defined `JSONRequestBody` type
encodes its declared fields and omits `AdditionalProperties`.

```go
var group busbar.PostGroupsJSONBody
if err := json.NewDecoder(input).Decode(&group); err != nil {
    return err
}
req, err := busbar.NewPostGroupsRequest(server, nil, busbar.PostGroupsJSONRequestBody(group))
```

Count fields use `encoding/json.Number` in Go to preserve their exact decimal
digits, including fractional counts and values beyond the exact integer range
of `float64`. The wire representation remains a JSON **number**, never a quoted
string. Use `count.String()` to inspect or retain that decimal value; converting
it with `Float64()` can lose precision. Count has six decimal places of scale;
this representation does not compute prices or change server-supplied money.

`PutConfigSettingsJSONRequestBody` retains the generated request union's JSON
methods. Use `FromPutConfigSettingsJSONBody0` for root settings,
`FromPutConfigSettingsJSONBody1` for document/catalog edits, or
`FromPutConfigSettingsJSONBody2` for instance edits. Instance edits require
the current strong config ETag and an idempotency key in
`PutConfigSettingsParams`.

When calling a standalone `Parse*Response` function, supply a response body
whose `Close` returns without draining. If you obtained the response with
`http.ReadResponse`, wrap `resp.Body` with `WithResponseAbort`, passing a
callback that closes the underlying connection. The parser invokes the
callback before closing an oversized body.

## Regenerating the client

The committed client (`client.gen.go`) is generated from `openapi.json`. To
re-derive it:

```bash
make generate     # adapts Count fields, then runs the pinned oapi-codegen
```

The Make target runs `GOWORK=off go generate ./...` to keep enclosing Go
workspaces from overriding the tool dependency pinned in `go.mod`. Local
templates in `templates/` preserve the SDK safeguards and
the three-state key patch and config request union JSON methods when
regenerating. Run `make check-drift` to regenerate and compare the client
with the committed version.

`internal/generate` reads the canonical `openapi.json` without modifying it.
Generation follows `x-busbar-count-scale: 6` and the declared
`x-busbar-exact-number` profile in a temporary derived schema. Numeric Count
values use `json.Number`. Decimal-string fields, including ledger rate history,
remain strings. Annotated 64-bit integers use `uint64` or `int64`, including
unsigned settings limits. The derived schema also maps audit, config history,
and record time bounds to `uint64`. Existing numeric wire forms
remain numeric, and unannotated numeric fields retain their declared types.
The generator stages and rewrites the Go source before replacing
`client.gen.go`. Set `BUSBAR_GO_DERIVED_SCHEMA` to export the adapted schema
for inspection. The export rejects aliases of `openapi.json` and
`client.gen.go`. It replaces the destination entry with a private file,
including when the destination is a symlink to another file.
Generated union accessors and response parsers also decode generic JSON values
as `json.Number`, so settings can be decoded, edited and re-encoded without
rounding large integers or exact decimals. Concrete typed numeric fields keep
their declared types.

## License

Apache-2.0 © Busbar, Inc.
