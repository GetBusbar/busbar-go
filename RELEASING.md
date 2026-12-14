# Releasing busbar-go

Release automation runs in the internal pipeline. GitHub Actions, scheduled regeneration,
and tag-triggered publication workflows are retired.

To update the client, take `openapi.json` from the intended qualified Busbar source revision,
run `make generate`, and validate the generated client with the repository's checks. Commit the
specification and generated client together on `dev`, recording the source revision.
The generator uses `.busbar-go-publication.lock` to serialize its schema check
and client publication. A refresh that replaces the schema while generation
is running must hold the same lock. Generation waits up to 30 seconds for the lock.
If a process is forcibly killed while holding it, remove the leftover lock
only after confirming that the lock owner has stopped.

When changing the pinned oapi-codegen version, regenerate the client in the
same change. The internal pipeline should regenerate and run
`git diff --exit-code -- client.gen.go` to check for drift.

Release promotion and tagging require an explicit release request through the internal pipeline.
A local commit or a GitHub push does not perform release validation or publication.
