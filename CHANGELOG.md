# Changelog

What changed for whoever writes a manifest, runs `luxd`, or builds on the
packages, one section per release. A `v*` tag without a section here is
refused before it is pushed.

## Unreleased

## v0.27.0 - 2026-12-22

### Changed

- **Old history is deleted after 13 months.** The rows of deleted objects,
  delivered events, and ended spend windows stayed in the database forever.
  Each now goes 13 calendar months after the deletion, the event, or the end of
  the window, and no setting changes that. The first deletion runs when the new
  version starts, so export any older history you want to keep before you
  upgrade. It takes a thousand rows at a time on one replica, a million rows
  took about ten seconds on a laptop, and it logs the counts in one line,
  `history: deleted old rows`. An event that still waits for your sink stays,
  as do the lifetime totals of a Key and usage rows, which
  `LUX_USAGE_RETENTION` alone decides about. Without `LUX_EVENTS_URL` no event
  counts as delivered, so events and the deleted objects they name stay.

## v0.26.0 - 2026-12-22

### Changed

- **Callers of the Responses API pay for what they use, which is more than
  before.** The usage of `POST /openai/v1/responses` on an OpenAI Provider was
  not read, so a request was charged an estimate of its input and nothing for
  its output. It is now charged the tokens the provider reports, and the
  limits and Budgets of a Key count the same.
- **Callers of Gemini Models that think pay for the thinking.** Gemini reports
  its thinking beside the answer, and only the answer was charged. Both are
  output now, as Google bills them, and the input that Gemini's own tools add
  is input.
- **A translated request without a usage report is charged for its input.** Some
  providers report none, and a stream can end before the report. Such a
  request was recorded with zero tokens and cost nothing. It is now charged the
  estimate of its input and marked `estimated`, as a request that is not
  translated already was.
- **A translated request asks for the reasoning its caller asked for, which
  can change its cost.** From `/openai` to an Anthropic Provider, the effort
  `none` was sent as `high` and now asks for the least, so it costs less, and
  `max` was sent as `high` and is now `max`, so it costs more. An effort the
  provider does not know leaves the choice to the Model, and `Lux-Loss` names
  it. From `/anthropic` to an OpenAI Provider, adaptive thinking without an
  effort was sent as `low` and now leaves the choice to the Model, which can
  cost more or less.
- **A usage rule that drops `key` must drop `labels` too.** Labels belong to the
  Key, so a monthly row without its Key kept the labels of one Key for the usage
  of several. `luxd` does not start with such a rule in `LUX_USAGE_RETENTION`.
  Before the upgrade, change `"drop": ["key"]` to `"drop": ["key", "labels"]`,
  or drop neither. Months already folded under the old rule stay as they are.

### Fixed

- **Many requests at once from one address are no longer refused.** Each
  request under way took a place in the limit on refused credentials, 60 a
  minute by default, so a client or a proxy with more than that in flight got
  `rate_limited`. Only a refused credential counts now.
- **A Model comes back after its Provider failed, whatever becomes of the
  request that tries it.** After five failures a target is left out for 30
  seconds and then tried with one request. When the caller of that request
  went away, or its body did not fit the target's dialect, the target stayed
  out on that replica until a restart. The next request now tries it.
  A program that brings its own `gateway.Router` learns of such an attempt by
  implementing `gateway.Releaser`.
- **A stream of the Responses API names the Model the caller asked for.** Its
  frames carried the provider's own name for it.
- **A model's refusal reaches a caller of another dialect.** A streamed refusal
  arrived as an empty, complete answer. Its words are now text, and the stop
  reason is `refusal`.
- **A translated stream that the provider ends early ends with an error.** The
  caller was told that the answer was complete.
- **A translated stream goes on past a tool that Anthropic runs itself, and
  past redacted thinking.** Both ended the stream.
- **A slow or unreachable issuer no longer holds up `/v1`.** Once the keys
  held for an issuer were due for a refresh, every request waited for it. One
  now waits and the others use the keys at hand.
- **A manifest is held to 65536 values.** A YAML or JSON manifest that expands
  past that many values, aliases included, is refused as `invalid_field` at
  the field that crosses the limit.
- **A Provider that failed three requests on one replica comes back there.** A
  replica that had seen three failures in a row kept the Provider out of
  selection until it was restarted, although the Provider answered again. The
  next good probe now brings it back on every replica. A Provider under
  `health.mode: passive` or `none` is left to its circuit, which tries it again
  after 30 seconds.
- **A request that finishes while `luxd` stops is metered and logged.** The
  usage rows, the spend counters and the request log were written for the last
  time when the stop signal arrived, and a request answered in the minute of
  draining after it was in none of them.
- **A Key or Budget is admitted again once its spending is back under the
  limit.** With several replicas, one that had refused a request kept the total
  it refused on until the window reset, even after another replica had settled
  a large estimate for much less. It now reads the total again within
  `LUX_METERING_FLUSH`.
- **Requests no longer wait for the health status to be written.** On the
  replica that publishes Provider health, every finished request wrote
  `status.health` to the store while the next ones waited, so a database that
  did not answer stopped the doors there. A request now writes nothing.
- **A Key keeps the Budget it was created on.** A Budget deleted at the moment
  a Key that draws on it was created left the Key without that limit, and the
  same for a Provider and a Model. One of the two is now refused: the Key or
  Model with `not_found`, or the delete with `budget_in_use` or
  `provider_in_use`.
- **The event worker no longer reads the whole journal every second.** With
  `LUX_EVENTS_URL` set, it read every event ever written to count the ones that
  wait for delivery, so the load on the database grew with the installation's
  age. It now asks for the count alone.
- **`luxd` starts while another replica deletes a Provider.** A Provider deleted
  while the starting replica read the stored credentials made the start fail.
- **`lux serve` stays up while the gateway is rolled out.** A reconnect that met
  a 502, 503, 504 or 429 ended the command. It now waits and connects again. The
  same answer to the first connect still ends it.
- **`lux serve` notices a gateway that is gone.** When the network changed or a
  gateway stopped without closing the connection, the command waited for
  minutes while the Provider was already unreachable. It now connects again
  after one heartbeat window without an answer.
- **Deleting a tunneled Provider ends its tunnel on every replica.** The agent
  stayed attached when another replica than its own served the delete. It is now
  told `provider_deleted` at its next heartbeat.
- **A caller's own key stays at the gateway when a Provider has no value yet.**
  The header named in `spec.credential.header` is removed from the caller's
  request also while the Provider's credential is not set.
- **A streamed request gets an error when the upstream's answer breaks off
  before the stream began.** On a translated route, an upstream that answered a
  stream request with one JSON body and cut it, or sent more than the body
  limit, left the caller with status 200 and an empty stream. The answer is now
  `502 upstream_error`.
- **A failed model list stays in `status.health.lastError` until one succeeds.**
  The next good probe erased it 30 seconds later, and a list that ran into the
  Provider's timeout was never written there, so a catalog could be old with
  nothing to say so.
- **One replica at a time checks and lists Providers, also when they are slow.**
  Providers that did not answer kept the replica in charge from renewing its
  lease, so a second one did the same work and events such as
  `provider.unreachable` were raised twice. Probes also run eight at a time
  now, so one Provider that hangs no longer delays the check of the others.
- **`GET /v1/usage` counts every hour once while usage is folded into months.**
  A query that ran during the fold could count a folded hour twice.
- **Replicas that write the same usage rows at once no longer fail each
  other.** One of the two writes was refused by Postgres and tried again, and
  its rows were lost when the replica was stopping.
- **A spent Key or Budget costs one write per window and always raises its
  event.** Every refused request wrote to the store, and `key.exhausted` or
  `budget.exhausted` was lost for the whole window when the caller hung up or
  the store failed at the first refusal. A replica now writes once, and the
  next refusal raises the event if the first could not.
- **A replica's memory no longer grows with the Keys it has served.** It kept
  up to 1000 request records for every Key until it restarted. With the archive
  on it now keeps none, since `GET /v1/requests` reads the archive, and without
  it 50,000 in all: above that the Keys used longest ago lose theirs.
- **A created or rotated Key always answers with its value.** When the store
  failed right after the write, the answer was `store_unavailable` and the
  value, which is shown once, was lost. The answer now carries the value and
  leaves out `status.usage` and `status.state`.
- **A Model pointed at another Provider is available as that Provider is.** It
  kept the availability of the Provider it named before until one of its new
  Providers changed state.
- **`GET /v1/requests` answers every request of its range, once.** With the
  archive on, requests around the top of an hour could be missing from a range
  that began or ended there, and requests whose write was tried again could be
  listed twice. Objects already in the bucket are not rewritten.
- **A `passthrough` Key stays under the Provider's `baseURL`.** A path with a
  `.` or `..` segment is `not_found`. An escaped slash in a passthrough path
  now reaches the provider as the caller wrote it instead of as a separator.
- **`max_keys` holds for Keys created at the same moment.** Creates that ran
  together each counted the Keys before the others were written.

## v0.25.1 - 2026-12-12

### Changed

- Built with Go 1.27.5 and `golang.org/x/net` v0.64.0, which fix GO-2026-7037,
  GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051, and GO-2026-7052.
  The build image is now pinned to a Go 1.27.5 image. Its pin had stayed on Go
  1.27.1 since September, so the earlier toolchain updates never reached the
  released binary.

## v0.25.0 - 2026-11-16

### Changed

- **Provider health and tunnel status tables use the published states.** The lifecycle tables for status.health.state and status.tunnel.state are now written over the values the Provider status carries ("Healthy", "Connected", and so on), without a second lower-case spelling and converters between them. Published values are unchanged. The formal models spell the states the same way. The converters `HealthPhaseOf`, `HealthStateOf` and `TunnelPhaseOf` and the types `HealthPhase` and `TunnelPhase` are removed from the internal lifecycle package; nothing outside the module could import them.

## v0.24.0 - 2026-11-16

### Changed

- **Records refuse steps their lifecycle does not have.** An object row is live, then deleted, then pruned. A journal event is pending, then acknowledged, then removed. A Provider's health, its tunnel status and each tunnel session follow a written table of states too. Every writer checks its table, and a step the table lacks changes nothing and is refused. Tests drive each writer through every pair of states and every pair of racing writers, on the memory store and on Postgres. The tables are rendered into Lean proofs and TLA+ models that the quality gate checks, together with a model of the lease that keeps health, discovery, event delivery and usage on one replica.

### Fixed

- **Acknowledging an event that is already acknowledged no longer rewrites the time it was acknowledged at.** The second call is refused, and the event worker logs a warning when another replica acknowledged the event first.
- **A failed model list no longer writes back an old health state.** Discovery replaced the whole `status.health` member with the state it had read earlier, so a change the health job made in between could be undone until the next change. It now replaces `status.health.lastError` alone.

## v0.23.0 - 2026-11-15

### Changed

- Built with Go 1.27.4, which fixes GO-2026-6859.

- **The production egress policy no longer admits a telemetry collector.** Telemetry stays off until `OTEL_EXPORTER_OTLP_ENDPOINT` is set.

- **The example Models give an input window and an output limit.**
  `stub-openai`, `stub-anthropic`, `stub-gemini` and `stub-lux` in
  `deploy/examples` carry `contextWindow` 200000 and `maxOutputTokens`
  4096, so each door's model list gives them as it does for a real
  model. A client that reads a model's figures from that list, such as
  an agent runtime, can use the stand-ins without naming the figures
  itself.
- **`make run` and `make run-file` return once the doors list the
  example Models.** They wait until the control plane reads every Model
  available, and run the gateway with `LUX_HEALTH_INTERVAL=5s`, so a
  client that starts on the printed exports finds the Models in the
  lists at once rather than up to 30 seconds later. Each takes a few
  seconds longer to return.

## v0.22.0 - 2026-11-06

### Added

- **`docs/local.md` runs Lux on one machine from a clone.** `make run`, a
  request through each of the four doors, a streamed one, the control
  plane, the usage and request records, and the events, each command
  with what it prints, and what `make run-file` does differently.
- **`docs/authorizer.md` is the contract for an authorization endpoint.**
  The question `luxd` asks, every action and the routes that ask it, the
  answer and how long it is kept, what fails closed, the built-in owner
  policy, and the reserved probe. `docs/plane.md` keeps the runnable
  program.
- **The lux door is documented.** `docs/api.md` gives the routes of
  `/lux/v1`, the request and answer of `POST /lux/v1/generate`, its
  stream's events, `count_tokens`, and when a Model joins the door's list.

### Changed

- **Lux reads and writes JSON with `encoding/json/v2`.** What it sends to
  model providers and identity providers is byte for byte what it sent
  before: members in the same order, `null` for a list that was never set, and U+2028
  and U+2029 escaped. The `manifest/v1` types encode as they did under
  either JSON package, so a program that writes them gets the omission rules
  their documentation gives. Manifests, provider answers, discovery
  documents and the operator's retention rules are read as leniently as
  before: a repeated member (the last wins), invalid UTF-8 and any letter
  case in a member name are accepted.
- **The API's own answers follow v2's defaults.** An empty list is `[]`
  rather than `null`, `<`, `>` and `&` are written as they are, members of
  a map come in no fixed order, and error details carry v2's wording.
  `GET /v1/openapi.json` differs from the committed document only in those
  three characters. `POST /v1/usage/redact` refuses text after the JSON
  object, and a request member must be spelled as documented.
- **A list cursor for a filter whose labels hold `<`, `>` or `&` is
  refused once.** The cursor's digest covers the filter's JSON, which no
  longer escapes them; ask for the first page again.
- **`SECURITY.md` scopes its not-found commitment to references in a
  manifest.** A reference in a manifest to an object its subject may not
  see is `not_found` whether the object exists or not. A direct read of
  an object that exists and that the subject may not read is
  `forbidden`, as before; the sentence promised more than the gateway
  does. Vulnerabilities are reported through GitHub's private
  vulnerability reporting or by email, and the organization's security
  policy sets the response times.
- **`docs/security.md` says what the gateway sees, how long it keeps it,
  and what it does not defend.** It now states that file mode's `/v1` on
  the internal listener takes no token, that `POST /v1/usage/redact`
  reaches neither archived request records nor another replica's memory,
  and that nothing removes delivered events, deleted objects or expired
  spend counters.
- **`lux` reads the control plane of a gateway in the file mode.** A `/v1`
  command with no `LUX_TOKEN` or `LUX_TOKEN_FILE` now sends no bearer
  instead of stopping, so `lux list`, `lux get` and the other reads work
  against the read-only `/v1` that `LUX_MANIFEST_DIR` serves on the
  internal listener, in a shell that holds `LUX_KEY` too. A Key is never
  sent to `/v1`. A gateway that wants a token refuses the request, exit 1
  where it was 2, and `lux` adds a line naming `LUX_TOKEN` and
  `LUX_TOKEN_FILE`, after `LUX_KEY opens a door, not /v1.` when a Key is
  set. `lux serve` still needs a token.
- Requires `latere.ai/x/pkg` v0.113.0 and `latere.ai/x/sdk-go` v0.33.0.

### Fixed

- **`lux usage -help` lists the intervals the server takes.** `-interval`
  is `none`, the default, one row over the range, or `hour`, `day` or
  `month`; the help offered `total`, which `GET /v1/usage` refused.

## v0.21.1 - 2026-11-05

### Fixed

- **An `X-Request-Id` with a space is no longer echoed.** Both planes keep
  an id only when it is printable and at most 128 bytes, and mint one
  otherwise.

- **A client is rate limited by one address however it is written.** An
  IPv4-mapped address and its plain IPv4 form draw from one bucket.

- **A list filter that names labels admits only rows that carry every one
  of them.**

## v0.21.0 - 2026-11-05

### Added

- **A release can deploy itself.** The release workflow has a `deploy` job
  between the conformance run and the publish stage, which applies
  `deploy/prod` with the gateway image pinned by digest, waits for the
  rollout and runs `tools/smoke/release.sh` against the live origin. It
  runs only where the repository variable `LUX_RELEASE_DEPLOY` is set, so a
  fork publishes every artifact and deploys nothing, and it runs only after
  the conformance suite has passed against the release's own digests.
  `deploy/prod` holds the maintainer's production manifests and
  `deploy/prod-bootstrap` the identity the job deploys with. Neither is in
  the deploy archive, which still carries the base, the component, the
  overlays, the bootstrap template and the examples.

### Changed

- **Releases are built, signed and published by the shared release stages
  in latere-ai/ci.** The signatures on the `lux` and `lux-stubs` images
  now name latere-ai/ci's `image-build.yml` run for this repository, and
  the signature on `checksums.txt` names its `image-publish.yml`;
  SECURITY.md gives the commands that check a release, and the ones for
  releases up to v0.20.0. `checksums.txt` now lists the bills of
  materials beside the archives. The gateway image's bill of materials is
  `sbom-lux.spdx.json`, named after the image, where it was
  `sbom-luxd.spdx.json`, and a release no longer carries
  `sbom-module.spdx.json`, the bill of materials for the whole module
  graph; the per-image ones list the modules compiled into `luxd` and
  `lux-stubs`. The gateway image must now also report the version its tag
  pins before it is published.

## v0.20.0 - 2026-10-24

### Added

- **An anthropic Provider can hold no API key.** With
  `credential.federation`, naming an Anthropic federation rule,
  organization, service account and optionally workspace, the gateway
  presents its own workload identity at Anthropic's token endpoint and
  sends the short-lived token it gets back as `Authorization: Bearer`,
  kept in memory and exchanged again before it expires; a 401 makes the
  next request exchange again. The identity token comes from
  `LUX_WORKLOAD_IDENTITY_KUBERNETES=1`, a token minted for the pod's own
  service account for every exchange with the audience
  `LUX_WORKLOAD_IDENTITY_AUDIENCE` names, or from
  `LUX_WORKLOAD_IDENTITY_FILE`. A Provider switched to federation drops
  the key it stored, and one is refused on a gateway with neither
  variable. `luxd check` exchanges for a federated Provider when it
  probes it.

## v0.19.1 - 2026-10-24

### Fixed

- **Declaring a Model over a discovered one works through the API.** An
  apply of a discovered Model's name under `If-None-Match: *` was refused
  `already_exists`, so an operator could not take over a model discovery
  listed. The Model the API writes is now declared, and it replaces the
  discovered one in place, keeping its id, as spec 005 states.

## v0.19.0 - 2026-10-23

### Added

- **A Provider can keep the models it lists switched off until you choose
  them.** With `spec.discovery.startDisabled: true`, every Model
  discovery creates for the Provider starts with `spec.disabled`, so no
  door serves it and no model list carries it. Declare a Model of the
  same name to serve one; a Model discovery already created keeps its
  own `spec.disabled` whichever way the flag turns.

## v0.18.3 - 2026-10-22

### Fixed

- **An `anthropic` Provider's models are discovered.** Discovery and the
  health probe listed models without `anthropic-version`, which the
  Anthropic API requires on every route, so the list was refused and an
  Anthropic Provider showed no discovered models. Both now send the
  Provider's static headers and, unless those name one,
  `anthropic-version: 2023-06-01`, as a forwarded request does.

## v0.18.2 - 2026-10-21

### Fixed

- **Built with Go 1.27.3,** which fixes GO-2026-6809, a flaw in the
  standard library's certificate verification that this code can reach.

## v0.18.1 - 2026-10-20

### Added

- With `OTEL_EXPORTER_OTLP_ENDPOINT` set, `luxd` also exports the Go
  runtime's metrics: memory, goroutines, GOGC, GOMAXPROCS and scheduling
  latency, as `go.memory.*`, `go.goroutine.count`, `go.config.gogc`,
  `go.processor.limit` and `go.schedule.duration`, through
  `latere.ai/x/pkg` v0.106.0.

## v0.18.0 - 2026-10-18

### Added

- `GET /v1/requests` filters by a request's own labels with
  `request_label=<name>=<value>`, repeatable, every pair matched against
  the record's `requestLabels`, the pairs a caller sent in `Lux-Labels`.
  A harness that labels each call with the run it belongs to reads a
  run's records without keeping their request ids. It is a second filter
  beside `label`, which still reads the Key's labels, and it narrows what
  the authorizer's filter already lets the caller read: the `usage.read`
  resource is unchanged. A pair outside the `Lux-Labels` syntax, or more
  names than the eight a request keeps, is `invalid_field` at
  `request_label`; two values for one name are an empty list.
  `GET /v1/usage` refuses the parameter, since a request label is never
  an aggregate dimension. A cursor is bound to the pairs, and one issued
  for a query without them keeps working. The archive is partitioned by a
  Key label, so a query by request label alone reads every partition and
  its pages may hold fewer records than `limit` while `next_cursor` is
  present. `lux requests -request-label k=v` sends it. For the packages:
  `metering.RecordQuery.RequestLabels`, `gateway.MaxRequestLabels`,
  `gateway.ValidRequestLabel`, and `gateway.RequestLabelSyntax`.
- A Key can name the doors it opens with `spec.doors`, a list of
  `openai`, `anthropic`, `gemini`, and `lux`. A request on any other door
  is refused with the new code `door_not_allowed`, 403, in that door's
  error shape, on every route of the door, its model list included,
  before any Model, Provider, window, or upstream is read, and recorded
  as a refused request. A Key without the member opens every door, and
  renders as it did before, so an authorizer or a client built against
  an earlier release reads it unchanged; the authorizer's proposal
  carries the list when it is set. An empty list, an unknown door, and a
  door named twice are `invalid_field`. A change to the list reaches each
  replica at its next read of the journal. `lux keys create -doors`
  writes it. For the packages: `v1.KeySpec.Doors`,
  `v1.KeySpec.OpensDoor`, and `gateway.CodeDoorNotAllowed`.

## v0.17.3 - 2026-10-18

### Fixed

- A picture a tool returns reaches the model when a request is translated
  to OpenAI chat completions or Responses, as every request through the
  Anthropic door to an OpenRouter model is. It was dropped and recorded as
  `tool_result.image` loss. The Responses door also takes a
  `function_call_output` whose output is a list of text and image parts.
  (latere.ai/x/pkg v0.101.0)

## v0.17.2 - 2026-10-17

### Fixed

- The release is published. v0.17.1 was tagged, but its release workflow
  stopped before publishing anything: the step that records the next
  release's fixture read the control plane right after the conformance
  suite had spent its rate for the minute, and the 429 failed the step.
  The step now waits out the refusal. v0.17.2 carries everything v0.17.1
  lists.

## v0.17.1 - 2026-10-17

### Changed

- The conformance suite waits out the control plane's rate. A
  `rate_limited` refusal under `/v1` is sent again after its
  `Retry-After`, for at most a minute of waiting per request, so a run
  against a server at the default `LUX_REQUESTS_PER_MINUTE` of 600
  passes where it failed once its requests passed the rate. A door's
  `rate_limited` is still the answer `case007RateLimited` asserts and is
  never sent again. The `fixture` group reads every release from v0.1.0
  to v0.17.0 again.

### Fixed

- An Anthropic model routed to an `openai` Provider that serves it under
  the `anthropic` vendor, such as `anthropic/claude-sonnet-4.5` on
  OpenRouter, keeps its prompt-cache breakpoints. A request on the
  `/anthropic` or `/lux` door is translated with each breakpoint as
  `cache_control` on the part it follows; before, every breakpoint was
  dropped and reported in `Lux-Loss`, and an agent paid full input price
  on every turn. A Qwen model served under the `qwen` vendor, such as
  `qwen/qwen3.6-plus`, keeps its breakpoints the same way, because
  Alibaba, which serves it, caches only what is marked. Other models on
  an `openai` Provider are sent as before: their providers cache a
  repeated prefix on their own.
- The cache writes an `openai` Provider reports in
  `prompt_tokens_details.cache_write_tokens`, as OpenRouter does, are
  metered and priced as cache writes. They were counted as fresh input.

## v0.17.0 - 2026-10-10

### Changed

- A Key's `spec.zeroRetention` is written only when it is true. v0.16.0
  wrote `zeroRetention: false` on every Key, in a read, in the store,
  and in the proposal an authorizer is asked about, so an authorizer or
  a client built against v0.15.0 that holds a Key to the members it
  knows refused every Key, whether it used the member or not. A Key
  that does not ask is now the same on the wire as in v0.15.0. Read a
  Key without the member as one that does not ask; a typed client that
  requires the member needs that change. `false`, written in a manifest,
  is still accepted. The OpenAPI document no longer lists the member as
  required.

## v0.16.0 - 2026-10-10

### Added

- A Key can ask that none of its requests reach an upstream that may
  keep them, with `spec.zeroRetention: true`, and a Provider declares
  how its upstream keeps nothing of a request with `spec.zeroRetention`:
  `{}` when the upstream keeps nothing of any request, or
  `requestFields`, merged into such a request's body after
  `spec.requestFields` and winning on every member both name, for an
  upstream that takes the option per request, such as OpenRouter's
  `provider: {zdr: true}`. A request on a zero-retention Key reaches
  only declaring Providers and falls over only among them. A Model with
  no declaring target refuses it with the new code
  `zero_retention_unavailable`, 403, before any upstream is called;
  declaring targets that cannot be tried now answer
  `provider_unavailable`. An opaque route on such a Key is served only
  toward a Provider that declares `{}`. A body the fields cannot be
  written into is `invalid_request`. Requests on other Keys are routed
  and sent as before. The request record (`zeroRetention` in
  `GET /v1/requests`), the request log line (`zero_retention`), and each
  `lux.upstream` span (`lux.zero_retention`) say whether a request was
  on such a Key. A change to the flag reaches each replica at its next
  read of the journal. The catalog's `openrouter` Provider declares
  `provider: {zdr: true}`, and `docs/security.md` walks the case. For
  the packages: `v1.KeySpec.ZeroRetention`, `v1.ProviderSpec.ZeroRetention`
  and `v1.ZeroRetention`, `gateway.CodeZeroRetentionUnavailable`,
  `gateway.AttrZeroRetention`, and `ZeroRetention` on `gateway.Record`
  and `metering.Record`, which a platform's own `Recorder` copies across.

### Changed

- Every Key renders `spec.zeroRetention`, `false` unless set, as it
  renders its other booleans, so a Key read back after the upgrade
  carries one member more than it was applied with, and the six
  accepted Keys of the golden corpus change that way. A manifest without
  the member keeps the default. The conformance suite's previous-release
  group reads a Key from an earlier release with the member at its
  default.

### Fixed

- A request toward a Provider with `spec.requestFields` is refused
  `invalid_request` when any value of its `Content-Encoding` header, or
  any coding a value lists, is other than `identity`. Only the first
  header line was read, so a body under a second line naming `gzip`
  reached the upstream without the fields.

## v0.15.0 - 2026-10-09

### Changed

- A Key can list up to six Budgets in `spec.budgets`, up from four. A
  platform that gives each API key it issues a Budget of its own, beside
  an organization's balance, an agent's two limits, and a session's own
  Budget, needs five; the sixth is spare. A Key listing five or six was
  refused `invalid_field` at `spec.budgets` and is now accepted, and a
  seventh is refused as a fifth was. Every listed Budget is still a gate
  of its own at the door, held from memory on each request, and
  `budget.draw` is asked once per entry only when the Key is written.
  `v1.MaxKeyBudgets` is `6`. A Key listing more than four can be written
  once every replica runs this release: a replica on an earlier one
  refuses to write it, and serves one another replica wrote. In the
  golden corpus the refused case `key-budgets-five` is now
  `key-budgets-seven`, and the accepted Key `agent-session` lists six
  Budgets, four of them new accepted cases.

### Security

- Built with Go 1.27.2 and golang.org/x/net v0.60.0, which fix GO-2026-6611, GO-2026-6612, GO-2026-6613 and GO-2026-6617.

## v0.14.1 - 2026-10-08

### Fixed

- A Model whose every price is zero is served when the Key's Budget or
  spend limit is used up. A hard window lets the request that crosses
  its amount run, so a spent Budget is often past its amount, and from
  then on every request on the Key was refused `budget_exhausted`, or
  `spend_exceeded` for the Key's own limit, a free one included. A
  request costs nothing when the Model's `input`, `output`,
  `cachedInput`, and `cacheWrite` prices are all zero, the same prices
  the meter bills from; such a request is now admitted whatever the
  window has left, counted, and recorded at a cost of `0`. Rate limits,
  `currency_mismatch`, and every check before them still apply to it. A
  request for a priced Model on a spent window is refused as before,
  with the same code, detail, and `Retry-After`. An unpriced Model is
  not free and is refused as before. The new `metering.Free` reports
  whether a pricing is free, for a plane with a Limiter of its own.

## v0.14.0 - 2026-10-06

### Fixed

- A model added to a Key's `spec.models` is served on the next request
  through any replica. A replica that cached the Key before the change
  used to refuse that model with `model_not_allowed` until its journal
  tail or `LUX_KEY_CACHE` caught up, so a call made right after the
  change through another replica than the one that applied it was
  refused. Before it refuses `model_not_allowed`, a door now reads the
  Key from the store once and decides on what the store holds. A Key
  that truly lacks the model costs one store read per refused request;
  a change that takes access away still reaches every replica within
  `LUX_KEY_CACHE`, and the door's model list still follows the cache.
  The reread runs when the door's `KeyLookup` also implements the new
  `gateway.KeyRefresher`, which `serve.KeyCache` does; a plane that
  composes the gateway with a `KeyLookup` of its own and without
  `Refresh` refuses on what `ByHash` answered, as before.
- A provider's refusal is readable in the log and safe in the detail.
  The `lux.request` log line gains `upstream_status`, the last provider
  answer's HTTP status and `0` when no provider answered, so a query
  tells a provider's `400` from a refusal Lux made itself; the field was
  never on the line, which is why it read empty. The caller already
  received a provider's `4xx` reason in `Lux-Error-Detail` as it does a
  `429` or a `5xx`, the status and the first KiB of the provider's body.
  That excerpt now has the Provider's credential replaced with
  `[redacted]` and any other credential-shaped string, such as a bearer
  token, a JWT, or an `sk-` key, replaced with `***` before it is cut,
  so an upstream that echoes what it was sent no longer hands a
  credential to the caller.

## v0.13.0 - 2026-10-04

### Added

- A Provider takes `spec.requestFields`, a JSON object the gateway
  merges into every request body it sends that Provider, after any
  translation, with the Provider's value winning on each member it
  names: an object merges member by member, and any other value, a list
  included, replaces the caller's whole. A caller can then neither leave
  an upstream option out nor turn it off; for OpenRouter,
  `provider: {zdr: true}` restricts every request to endpoints with zero
  data retention. The merge reaches model routes and opaque routes alike,
  so toward such a Provider an opaque body is read whole rather than
  streamed, and a request whose body is sent under a `Content-Encoding`
  is refused `invalid_request`. `model`, `stream`, and `stream_options`
  cannot be set (`reserved_prefix`), a member cannot be null, and the
  object is at most 16384 bytes encoded (`invalid_field`). The field is
  not secret: every read and the authorizer's proposal carry it. A
  Provider without it is sent what it was sent before, byte for byte.
  `docs/security.md` walks the OpenRouter case.

## v0.12.1 - 2026-10-04

### Fixed

- A request that carries an image is reserved for as an image on every
  model route. Through a door to a target of the same dialect, where the
  body is forwarded as it is, the gateway took the reservation from the
  body's length, so a page of a scan sent as base64, about a thousand
  tokens to the model, was reserved for as tens of thousands and spent a
  Key's `tokensPerMinute` for a whole minute: the next call of the Key
  was refused with `rate_limited` until the minute passed. The
  reservation is now the estimator's over the decoded request there too,
  as it was on a translated route, and a body the codec refuses is still
  reserved for by its length.

## v0.12.0 - 2026-10-02

### Fixed

- `GET /v1/requests` pages a query that leaves `to` open, as `lux
  requests -since` does: a cursor carries the range its first page
  resolved, and a follow-up page that repeats the first page's
  parameters, or sends the cursor alone, reads that range where it was
  refused `invalid_field` at `cursor` once the clock had moved. A cursor
  sent with another filter, `from`, or `to` is still refused. Cursors
  issued before this release do not decode and are refused; start again
  from the first page.
- `GET /v1/requests` read from a request log archive costs about the
  same on every page, where a page deep in a long range could read for
  over a minute. The reader lists only the days and hours of the range
  that hold objects, where it listed every hour of it, and a page ends
  after a bounded number of bucket calls with the records it has found,
  where it read on until `limit` records matched. A filter that matches
  few records, such as one owner's, therefore answers pages that hold
  fewer records than `limit`, or none, while `next_cursor` is present;
  follow `next_cursor` until it is absent, as `lux requests` does.
- An archive with more than 1,000 request log partitions is read once
  per partition: a partition listing that ran over one page of 1,000
  continued from the last partition's name, listed that partition again,
  and answered its records twice.

## v0.11.0 - 2026-09-29

- Every door's model list and model read carry the figures a Model
  declares, after the members the dialect's clients already read, so a
  client can size its context and account its spend from the gateway
  instead of a table of its own: the context window, the output limit,
  the input modalities, and the four prices per 1,000,000 tokens as
  decimal strings with their `currency` and `per`. `/openai` and `/lux`
  name them `context_window`, `max_output_tokens`, `input_modalities`
  and `pricing` (`input`, `output`, `cached_input`, `cache_write`);
  `/anthropic` uses Anthropic's own `max_input_tokens` and `max_tokens`
  beside the same `input_modalities` and `pricing`; `/gemini` uses
  Google's own `inputTokenLimit` and `outputTokenLimit` and lists no
  price. A price the manifest quotes per 1 or per 1,000 tokens is listed
  per 1,000,000. A figure the Model does not declare is left out, and so
  are a discovered Model's modalities, which are the kind's default; an
  entry without figures is unchanged byte for byte.
- A request to a path no route answers and no door holds, such as `POST
  /v1/messages` at the root or `POST /v1/models/v1/messages` under the
  base `/v1/models`, which is what an SDK sends when its base URL leaves
  the door out, is refused with the new code `door_not_found`, 404,
  whose message names the doors `/openai`, `/anthropic`, `/gemini`, and
  `/lux`, where it was `not_found` with "There is no such object.". The
  envelope, the status, and the detail naming the path are unchanged; a
  client that matched `not_found` for such a path matches
  `door_not_found` now. A path under a door that its route table does
  not list is still `not_found`, and so is any unrouted path on the file
  mode's internal listener.
- The example catalog in `deploy/catalog` gives 63 of its 94 Models
  their `contextWindow`, `maxOutputTokens` and `modalities.input`, taken
  from OpenRouter's public model list on 2026-09-27; the README says how
  a Model is matched there.
- A request translated to an `anthropic` target that names no
  `max_tokens` is sent 4096, or the Model's `maxOutputTokens` when that
  is lower. It was sent the Model's `maxOutputTokens` whenever one was
  set, so declaring a model's whole output limit made every such request
  ask for all of it, which the upstream counts against its output rate
  limit. `maxOutputTokens` is now a ceiling on the default and the model
  list's figure; a caller that wants more names `max_tokens`.
- For a request no route answers, the `route` field of the `lux.request`
  and `lux.api` log lines and the `lux.route` span attribute are now
  `unmatched`, the value `latere.ai/x/pkg/otel` defines as
  `UnmatchedRoute`, where they were empty: a path the door table has no
  row for, and a path under `/v1` that is not in the control plane's
  route table. A log or trace query that selected those requests by an
  empty route selects them by `unmatched` now. `gateway.Handler` writes
  the same value for a platform that mounts it. The usage record and the
  request log keep an empty route.
- In the file mode, a request to the public listener's `/v1`, and a
  write the internal listener refuses as `read_only`, report `unmatched`
  as their route, where they reported `/v1/`, the pattern of the
  listener's mount.
- `latere.ai/x/pkg` v0.89.0. The public listener's `http.route` values
  and server span names are unchanged. Through the translation it
  brings, a reasoning model served over OpenAI Responses keeps its
  reasoning across turns:
  - On `/openai`'s `POST /v1/responses`, `include:
    ["reasoning.encrypted_content"]` is honored: a Responses target is
    asked for it with `store: false`, the reasoning items it returns
    reach the caller as they came, in the body and in the stream, and
    the ones the caller sends back are replayed to the target byte for
    byte. Toward an `anthropic` or `openai` Chat target such an item is
    dropped and `Lux-Loss` names `opaque` where it named `reasoning`,
    and the include is `reasoning_replay` on a Chat target where it was
    `include`. In the stream, a reasoning item's
    `response.output_item.done` is written when the next event arrives.
  - On `/lux`, a request with `reasoning_replay: true` asks a Responses
    target for the same, and each reasoning item comes back as a block
    `{"type": "opaque", "opaque": {"dialect", "kind", "raw"}}`; sent back
    in a later request, the block is replayed to a Responses target as
    it came and dropped toward any other target with `opaque` in
    `Lux-Loss`. A caller that never asks sees no such block.

## v0.10.0 - 2026-09-27

- With `OTEL_EXPORTER_OTLP_ENDPOINT` set, the public listener exports
  OpenTelemetry's HTTP server metrics, `http.server.request.duration`
  and the request and response body sizes, for every request but
  `/livez` and `/readyz`, refused and rate-limited ones included. Each
  point carries `http.route`: the door's template
  (`/openai/v1/chat/completions`,
  `/gemini/v1beta/models/{model}:generateContent`), the control plane's
  (`/v1/keys/{name}`), `/`, or `/version`, written without
  `LUX_BASE_PATH`, and none for a request no route answers, so no model
  or object name becomes a series. The metrics go to the collector and
  are not on `/metrics`; the internal listener exports none.
- Each request to the public listener now has one server span, named by
  its method and route, and a response carries its trace id in
  `X-Trace-Id` while tracing is on. `lux.request` and `lux.api` are
  internal children of that span with their attributes unchanged, so a
  trace query that selects them by span kind `server` selects the new
  span instead. The server span carries no client address, peer
  address, or user agent.
- `gateway.RouteTemplate(method, path)` returns the door table's route
  template for a request, or `""` when the table has no row for it: the
  label a listener in front of the doors can record a request under.
  `gateway.Handler` opens `lux.request` as an internal child when the
  request's context already carries a span the process opened, such as
  a server span of `latere.ai/x/pkg/otel`'s `Handler`; a plane that
  mounts the handler without one still gets `lux.request` as the
  request's server span.
- `latere.ai/x/pkg` v0.86.0.

## v0.9.0 - 2026-09-26

- `LUX_BASE_PATH_MODE=replace` serves the control plane with the base
  path in the place of its `/v1`, so behind a shared origin every address
  carries one version segment: under `/v1/models`, `/v1/models/v1/keys`
  is `/v1/models/keys`, the Model kind is `/v1/models/models/{name}`, and
  the OpenAPI document is `/v1/models/openapi.json`. The doors,
  `/.well-known/lux` and `/version` keep their addresses under the base,
  so an SDK's base URL does not change, and `/livez` and `/readyz` answer
  on the internal listener alone. The served OpenAPI document names every
  route where it answers, and `/.well-known/lux` names the public URL
  itself as `api`. `replace` needs `LUX_BASE_PATH`. The default, `prefix`,
  is the mount `LUX_BASE_PATH` has had since v0.6.0, so an installation
  that upgrades serves the same addresses until it sets the new value.
  `luxd check` and the start-up line report the mode.
- `client.Client` has `BaseReplacesV1` and `Discover`: `Discover` reads
  from `/.well-known/lux` whether the installation's base path stands in
  the place of `/v1`, and with `BaseReplacesV1` set a request path under
  `/v1` is sent without that segment. Only the relation between the
  document's `api` and its doors is read, never a host, so a client that
  reaches the installation at another address keeps its own. The `lux`
  command and the tunnel agent (`lux serve`, `client/tunnel`) discover it
  when their URL carries a path, so they reach an installation under
  either mode from its public URL. Code that joins `BaseURL` and
  `client.ObjectPath` itself does not see the mode.
- The conformance suite reads the base path from the doors and every
  route relative to the discovered control plane, so the same cases run
  against either mode, and it recognizes the Model item route by its end
  rather than by a `/v1/models/` prefix, which under a base path matched
  every route.
- Fixed: a `LUX_DB_URL` naming `default_query_exec_mode=exec`, with no
  `LUX_DB_POOL_URL` beside it, failed every object write, every Key fence,
  every usage write and roll-up, and every list or usage query filtered by
  labels, with `cannot find encode plan` or SQLSTATE 22P02. In that mode
  the server describes no parameter, so the driver encoded the label maps
  from their Go type, which it cannot, and sent the JSON documents as
  `bytea`, which a `jsonb` column refuses. The store now binds every JSON
  value as text, which each connection mode sends as it is. A pool named
  by `LUX_DB_POOL_URL` was not affected, since the store selects that
  pool's mode itself.

## v0.8.0 - 2026-09-25

- A Model can be disabled: `spec.disabled: true` refuses every call to it
  on every door with `model_disabled`, 403, whether the Key names it
  literally or by a glob, and leaves it out of every model list; its
  one-entry read answers `model_disabled` too, and a passthrough route
  reaches no Provider through it. It takes effect at once on the replica
  that took the apply and within a second on the others. The Keys that
  name it are unchanged, and setting it back to `false` serves them
  again. Discovery and health never change it.
- `luxd check`'s request-log line passes against object stores that
  require a `Content-Length` on an empty upload, such as DigitalOcean
  Spaces: `latere.ai/x/pkg` is v0.82.1, whose S3 client sends
  `Content-Length: 0` for an empty object.
- Usage retention: `LUX_USAGE_RETENTION` takes a JSON list of rules matched
  on a Key's labels, the first match applying. A rule keeps a row's hourly
  detail for `hourly` (at least `24h`, or `forever`), then folds it into
  one row per month without the dimensions it `drop`s (`owner`, `key`,
  `labels`), kept for `monthly` after the month ends. The replica holding
  the usage lease rolls rows up every hour, and `GET /v1/usage` reads the
  monthly rows beside the hourly ones with the same totals. Unset keeps
  every hourly row, as before. New metric `lux_usage_rolled_up_total`; the
  Postgres schema gains the `usage_monthly` table and two indexes
  (migration 1000005).
- `POST /v1/usage/redact` with `{"owner": "<issuer>|<subject>"}` takes one
  owner out of every usage row, summing each row into the row without an
  owner, and out of the replica's recent records. It is the new
  `usage.redact` action; the built-in owner policy allows it to
  administrators alone.
- `LUX_REQUESTLOG_PARTITION_LABEL` names a Key label whose value becomes a
  segment of every request log object key after the prefix, `_` for a Key
  without it, so a bucket lifecycle rule can expire each partition on its
  own. `GET /v1/requests` from the archive reads every partition, and only
  one when its `label` filter names the partition label.

## v0.7.2 - 2026-09-24

- A store behind `LUX_DB_POOL_URL` now writes objects that carry labels. Over the
  pooler the driver inferred each statement's parameter types from Go
  types and could not encode a manifest's labels or its JSON columns, so
  every Provider, Model, Key and Budget write with labels answered 503
  `store_unavailable`. It now asks the server the types once per statement
  and still prepares no named statement, and the Postgres conformance suite
  runs through that mode as well.

## v0.7.1 - 2026-09-24

- `docker compose up` with no `LUX_VERSION` set pulls the newest release.
  `compose.yaml` defaulted both images to `latest`, a tag no release
  publishes, so the pull failed; it now defaults to the newest release tag,
  which each release moves forward.

## v0.7.0 - 2026-09-24

- Exported names spell in American English: `gateway.ErrTunnelled` is now
  `gateway.ErrTunneled`, and the provider stub's `Behaviour`, `Behaviours` and
  `ParseBehaviour` are `Behavior`, `Behaviors` and `ParseBehavior`. Code that
  names them needs the new spelling; error codes and the wire are unchanged.
- The catalog is held in memory on every replica: the doors resolve a
  Model, its Providers, and a Provider's credential without a store read.
  The credential stays sealed in memory and is opened per request. A change
  through `/v1` is served at once by the replica that took it and within a
  second by every other. A Model's availability, which the health job
  publishes, is read again at every health tick, and everything else no
  event names by a full re-read every `LUX_CATALOG_RELOAD` (default
  `30s`). `/readyz` waits for
  the first load. New metrics `lux_catalog_age_seconds`,
  `lux_catalog_reloads_total` and `lux_catalog_objects`, and the alert
  `LuxCatalogStale`.
- A replica keeps serving through a store outage: a cached Key or Budget is
  served for `LUX_KEY_CACHE_GRACE` (default `5m`) past its window while the
  store does not answer, and refused `store_unavailable` after. `0` turns
  this off. Such a lookup counts as `stale` in `lux_key_cache_hits_total`,
  and the alert `LuxKeyCacheServingStale` fires on it. Spend made during
  the outage reaches the Budgets and the usage rows once the store answers.
- Discovery raises `model.updated` with reason `discovery` when a
  discovered Model's labels or modalities change.
- A Key can list up to four Budgets in `spec.budgets`, and every call must
  fit each of them: an organization's balance, a member's weekly limit and
  their monthly limit hold together. When several refuse at once, each
  raises its own `budget.exhausted` and `Retry-After` is the latest reset
  among them, absent when one never resets. `spec.budget` still names one
  Budget and cannot be set beside `spec.budgets`. `budget.draw` is asked
  per entry, and `key.create`'s resource and `key.created`'s data carry
  `budgets`. `lux keys create -budget a,b` writes the list.
- A Budget's window can start where you choose: `spec.anchor`, an RFC 3339
  instant, aligns a duration window to it instead of the epoch (so `168h`
  can reset on Mondays) and starts `month` on its day and time of day,
  clamped to the month's last day. It is immutable and refused under
  `none`. `lux budgets create -anchor` sets it.
- `Budget.spec.restartedAt` restarts the current window from that instant:
  spend counts from zero, the reset stays where it was, and the exhaustion
  announcement re-arms.
- A Budget or Key spend window that is exhausted, raised and exhausted
  again in one window announces again: the marker now carries the amount.
  After the upgrade, a window that had already announced announces once
  more.
- `status.keys` of a Budget and the `budget_in_use` check read that Budget's
  Keys alone. The Postgres schema gains two indexes for it (migration
  1000004).

## v0.6.0 - 2026-09-23

- `LUX_OIDC_AUDIENCE` takes a comma list of names. A token is accepted when
  its `aud` contains any of them; the first is the primary, the one
  `/.well-known/lux` reports. An empty entry and a repeated name refuse to
  start. A single name is read as before.
- `LUX_BASE_PATH` moves the whole public listener under one prefix, such as
  `/v1/models` behind an origin shared with other services: the doors, the
  control plane, `/.well-known/lux`, the probes and the build identity. Set,
  it must equal the path of `LUX_PUBLIC_URL`. `GET /v1/openapi.json` then
  names every path under the prefix and the public URL as its server; unset,
  nothing changes.
- A local issuer: with `LUX_LOCAL_ISSUER_KEY`, a PKCS#8 ECDSA P-256 or RSA
  private key, the server verifies tokens it signs itself, issued as
  `LUX_PUBLIC_URL`, and `luxd token` mints one for the control plane. No
  OpenID Connect issuer is needed to run the core on your own.
  `LUX_LOCAL_ISSUER_KEYS` holds further keys that verify during a rotation.
  `LUX_OIDC_ISSUERS` may not list `LUX_PUBLIC_URL` while a local key is set.
- `LUX_BOOTSTRAP_DIR` applies a directory of manifests into the store at
  start, reading Provider credentials and Key values from the variables the
  manifests name. Objects already as written are left alone, an existing Key
  is never touched, and the control plane stays writable. Each created or
  updated object raises one event with the new reason `bootstrap`; a sink
  that checks reasons against a list should add it. It needs
  `LUX_ADMIN_SUBJECTS`, whose first entry owns what it creates, and is
  refused beside `LUX_MANIFEST_DIR`.
- `deploy/catalog/` is a priced example catalog: 94 Models over seven
  Providers, each Provider reading its API key from the conventional
  variable, with a dated price snapshot.
- `luxd check`: the `issuers` row names the whole audience list, the
  `public url` row names where the listener is mounted, and two rows appear
  when their variables are set: `local issuer` and `bootstrap`, the dry run
  of the start-up apply.
- `docs/install.md` starts from a checkout: one provider key, a local
  issuer key and a bootstrap directory reach a first completion with no
  issuer and no cluster. The cluster walk follows as before.

## v0.5.0 - 2026-09-19

- Permanent Key fences close names to delayed creates, rotations and policy
  expansion. Explicit `key.fence` and `key.fence.read` permissions control the
  new endpoints; installation journals one `key.fenced` event atomically.
  **Rollback restriction:** upgrade all writers before activating fences. Once
  used, older binaries cannot participate in the deployment or a rollback.
  Fencing must be followed by verified disable and cache drainage for revocation.
- Delayed Key/Budget reads cannot repopulate invalidated caches or extend their
  lifetime. Canceled memory transactions roll back. Key updates preserve the
  original TTL deadline, including Keys created by older releases.
- Exact Key disable remains available after reference permissions or issuance
  ceilings are withdrawn, references are removed, or the Key expires. It retains
  normal update authorization and version checks.

## v0.4.1 - 2026-09-19

- Key mutation proposals include a credential input mode and, for a supplied
  hash, a second hash as its commitment. Provisioning authorizers can refuse
  substituted or generated credentials without receiving the stored verifier.

## v0.4.0 - 2026-09-19

- `client/tunnel` exposes the existing HTTP/2 tunnel agent for platform CLIs.
  It serves one session with a refreshing token source, typed close/refusal
  errors, streaming and clean cancellation. The caller controls reconnects.

- A disabled Key may have no model selectors, allowing provisioning before model
  access is assigned. Enabling it still requires at least one selector.

- `LUX_AUTHORIZE_LIST_ITEMS=1` checks each listed object's read permission.
  Filtered pagination no longer drops visible objects after a partially filled
  page. Model references now carry labels, and discovered Models inherit and
  refresh Provider labels so external authorizers can enforce object tenancy.

- Authorizers receive sanitized proposed state for every create and update.
  Cached decisions distinguish changed claims and proposals. Services can
  assign a new object's immutable owner with `Lux-Owner`, subject to both
  ordinary create permission and the new `owner.assign` action. The writer
  remains the audit actor and Key quotas count the assigned owner.

- `LUX_DB_POOL_URL` optionally sends serving queries through a transaction
  pooler while migrations keep using the direct `LUX_DB_URL`. Pools no
  longer keep an idle connection, and pooled serving disables pgx's
  prepared-statement caches.

- A release's clean-runner check no longer fails on the blank line
  `lateregate release` writes under a version heading; the release body
  and the CHANGELOG section are trimmed the same way before they are
  compared.

## v0.3.0 - 2026-09-17

- A personal access token can now be narrower than the person holding
  it, and `luxd` answers inside it. Such a token carries the grants its
  holder chose, RFC 9396's `authorization_details`, each naming actions
  and either one object or every object of a kind. A key narrowed to
  some Models or some Keys is refused everywhere else with reason
  `grant`, 403, and a key granted nothing at all reaches nothing: an
  absent grant list is not full access.

  A grant never widens. The owner policy answers first and the grants
  narrow that answer, so a grant on an object the person may not touch
  still reaches nothing, and a token that is not a personal access token
  is decided exactly as before.

  With `LUX_AUTHORIZER_URL` set, the decision is the operator's and the
  claim reaches it in `claims` with every other claim of the token, as
  it always has. An endpoint written on `latere.ai/x/pkg/authz/server`
  applies the same narrowing by taking the shared library's new version;
  an endpoint written by hand applies `authz.Restrict` to its own
  answer, and until it does, a narrowed key is as wide at that endpoint
  as the person who holds it. The shared library is `latere.ai/x/pkg`
  v0.75.0.

  The example front of `docs/plane.md` reads the claim and forwards it
  the same way, so a platform built by copying it accepts a narrowed key
  instead of refusing it at the door.

- The first control plane request after a restart no longer waits for an
  issuer's key set. `luxd` already read every issuer's keys at start to
  refuse one it cannot verify against; the verifier now keeps that read,
  so the fetch is paid for at start-up and not by whoever arrives first.

- `latere.ai/x/lux/authorizer`'s vocabulary carries the heading a person
  reads for each resource kind: Providers, Models, Keys, Budgets, Usage.
  A console that offers a person a narrowed key groups the actions by
  function and hard codes no heading of its own. The action table is
  unchanged.

- A release no longer ends with a failed job. The last step of the
  pipeline used to open a pull request for the next conformance
  fixture, which the GitHub organization refuses to let an Action
  create, so every release finished red with the work already done. The
  step now pushes the branch `conformance/fixture-<tag>` and stops: the
  fixture directory is on that branch, ready to merge, and the release
  run is green. The same bytes are still attached to the release as
  `fixture-<tag>.tar.gz`, and no job of a release writes to `main`.

- A release now refuses to cut while the repository's CI is red. When a
  run is red, `lateregate release` says who acts: `latere.ai/x/ci-gate`
  v0.40.0.

- A discovery document fetched for one issuer is refused when its own
  `issuer` field names a different one. The shared library is
  `latere.ai/x/pkg` v0.74.0, whose OIDC discovery, `authkit/jwt`, now
  checks the document against the URL it answered rather than trusting
  whatever it claims, `ErrBadDiscovery` with reason `issuer`. A fetch
  that fails outright, with no cached key set behind it, now reads
  `ReasonIssuerUnavailable` (`issuer_unavailable`) instead of no reason
  at all. Nothing changes for an issuer whose document names itself.

- A bearer naming a key `luxd` does not hold is refused as an unknown
  key rather than as a bad signature. The shared library is
  `latere.ai/x/pkg` v0.73.0, whose verifier picks the one key the
  token's `kid` names instead of trying every key of the issuer's set,
  so a token whose `kid` is in no listed key set is refused before its
  signature is read, after one key set refresh in case the issuer has
  published a new key. A token carrying a `kid` the set does hold and a
  signature some other key made is still a bad signature. Both stay
  `unauthenticated`, 401, with the finding in the developer detail
  alone, so nothing changes for a caller; the detail sentence changes
  for whoever reads it.

- The release pipeline verifies the images it published. The clean-runner
  job iterated the binary names and asked `ghcr.io` for `<owner>/luxd`,
  a repository no release of Lux pushes to, so `v0.1.0` and `v0.2.0` both
  ended in `DENIED` there with every artifact already published, signed,
  and attested. The job now maps the binary to its repository the way the
  build job does, `lux` for `luxd` and `lux-stubs` for the stubs. Nothing
  changes in what a release carries. `TestEveryImageReferenceNamesAPublishedRepository`
  resolves the values a shell variable holds before reading a reference,
  which the guard over literal names could not see.

## v0.2.0 - 2026-09-16

- `latere.ai/x/lux/authorizer` exports the action table itself.
  `authorizer.Vocabulary()` is the twenty-four actions `luxd` asks as
  one `authz.Vocabulary`, each paired with the resource kind it acts on,
  so a control plane that decides for Lux imports the table instead of
  rebuilding it from `Actions()` and `Kind()` row by row or keeping a
  copy of the strings. `Actions`, `Kind`, and `Known` keep their
  signatures and are now three readings of that one value. An endpoint
  written in Go with `latere.ai/x/pkg/authz/server` passes it as
  `Options.Vocabulary` and declares no page action, because every Lux
  list answers a decision whose `filter` narrows the gateway's own list.
  The shared library is `latere.ai/x/pkg` v0.70.1.

- `luxd` refuses an action it does not declare before the request leaves
  the gateway. The authorizer client carries the vocabulary, so a string
  outside the table costs no round trip and no authorizer is asked to
  name it. Nothing changes for an installation: every action the gateway
  sends is one of the table's.

- The minimal authorizer of `docs/plane.md` is that scaffold and a
  policy. The bearer, the body bound, the decode, the check that an
  action and its `resource.kind` are the gateway's, the reserved probe
  id, and the answer are `latere.ai/x/pkg/authz/server`'s; what the page
  prints is the permission model and a listener. Two answers changed for
  anyone running a copy of it: an action outside the table is now a 400
  rather than a 200 deny, and the probe is denied by the scaffold before
  the policy is reached. `luxd` reads either refusal as
  `authorizer_unavailable` and fails closed, as it always has.

## v0.1.0 - 2026-09-16

- A Key can be created from the SHA-256 of its value.
  `Key.spec.valueSHA256` takes the hash as 64 lower-case hex characters
  and stands in for `spec.value` on a create, for an importer whose
  source kept hashes alone: the credentials its holders already present
  keep opening the doors after the move, with no re-issue. The gateway
  stores the hash as the one a supplied value would have produced, so
  the value behind it authenticates on every door and `status.prefix`
  is `sup_` and the hash's first eight characters. The field is
  write-only, as `spec.value` is: no response, event, record, or log
  line returns it and a resolved manifest carries it absent. It is
  refused beside `spec.value` or `spec.valueFrom`, on an update, and in
  file mode; a hash another Key already holds is `invalid_field` at
  `spec.valueSHA256`. A rotate mints a `lux_` value and the hash stops
  matching. The gateway cannot check the bounds of a value it never
  sees, so a value shorter than the 32 bytes `spec.value` requires is
  the importer's own decision.

- The `/v1` client is an importable package, `latere.ai/x/lux/client`.
  A program that applies Providers, Models, Keys, and Budgets to a core,
  a plane that drives the core it runs or a tool that migrates objects
  into one, constructs a `client.Client` with a base URL and a
  `TokenSource` and calls `Apply`, `Get`, `List`, `Delete`, `Rotate`,
  `Self`, `Usage`, `Requests`, `Models`, and `WellKnown` rather than
  assembling requests of its own. Every method answers with the response
  bytes as they arrived beside the status and the request id, a list
  follows `next_cursor` to the end or to a count of items, and a refusal
  decodes into a `*client.Error` carrying the code, the fixed sentence,
  the paths, the developer detail, and the request id. The `lux`
  command drives the same package.

- The gateway image is published as `ghcr.io/<owner>/lux:<tag>`; `luxd`
  is the binary inside it and the Deployment's name, not the repository
  a release pushes to. The stub image stays `ghcr.io/<owner>/lux-stubs`.
  `compose.yaml`, the quick start, `docs/install.md`, and the deploy
  archive's pinned reference name the new repository, and
  `TestGatewayImageIsLux` refuses any reference to the old one.

- `docs/api.md`, `docs/security.md`, and `docs/observability.md` are the
  operator pages for the API, security, and observability, and the docs hub
  routes to them instead of to the specs. `api.md` orients a caller in the
  `/v1` control plane, the dialect doors, authentication, and the error
  shape, then points at the OpenAPI document (`api/openapi.yaml`, served at
  `GET /v1/openapi.json`) as the authoritative reference. `security.md` is
  what the gateway protects and what you must do to run it safely: the KEK,
  TLS, `LUX_TRUSTED_PROXIES`, the authorizer, key rotation, and verifying
  releases. `observability.md` is the `/metrics` names and labels, the
  health probes, the log fields, traces, and the shipped alerts. The specs
  stay named as the contributor design record.
- A hard spend or Budget limit refuses the request that follows a settled
  answer even while that answer's spend is being flushed to the store: the
  metering counters keep a flushed delta in a replica's own total for the
  whole store round-trip, so a Key's `spend_exceeded` or a Budget's
  `budget_exhausted` no longer races the flush and admits one request over
  the limit.
- `docs/configuration.md` is the operator reference for every `LUX_*`
  variable `luxd` reads: its meaning, default, and when it is required,
  grouped by area, with the meanings the repository scaffold spec owns. A
  root `.env.example` carries the same set as a file to copy, its required
  variables uncommented with a placeholder and its optional ones commented
  with their default; `LUX_SECRETS_KEK` says how to generate a key rather
  than shipping one. Both are generated from `internal/config` and held
  current by a test that fails if either omits a variable the binary reads
  or names one it does not, so they cannot drift from the code.
- `go test -bench` benchmarks measure the gateway's own overhead per
  request, in process against a stub upstream and isolated from the
  provider and the network: one per route class over the handler
  (`gateway`), `Resolve` per kind (`manifest`), cost and window
  arithmetic (`metering`), and the limiter's reserve-and-settle cycle
  (`internal/serve`). A percentile latency-and-throughput harness in
  `gateway` reports p50/p75/p90/p95/p99, requests per second, and bytes
  per request per route class, opt-in behind `LUX_LATENCY` and never a
  pass/fail gate. `docs/performance.md` says what they measure and how to
  run them; the design is `specs/023-performance-and-benchmarks.md`.
- `benchmarks/compare/` measures `luxd`'s proxy overhead against LiteLLM's on
  loopback against a shared mock upstream, over 10 independent trials per
  condition (passthrough and translated shapes, non-streaming and streaming):
  `run.sh` drives the closed-loop load matrix, the load driver writes tidy
  per-trial CSV, and `render.py` aggregates each condition to a median and a
  95% confidence interval and draws the latency-percentile and throughput
  figures (log scale, with CI bands and error bars). `RESULTS.md` reports the
  numbers with their CIs and embeds the charts; `docs/performance.md` reports
  the in-repo benchmarks over `-count=10` with `benchstat`. The whole harness
  is opt-in and never enters `go build`, `go test`, the coverage gate, or CI.
- `compose.yaml` and [`docs/quickstart.md`](docs/quickstart.md): try
  `luxd` on your machine with no checkout and no build, `docker compose
  up` against the published `luxd` and `lux-stubs` images and a few
  `curl`s to mint a token, declare a Provider, a Model, and a Key, and
  send one request through a door. It is `make run` without the
  toolchain, on the memory store, and points at the stub issuer over the
  compose network with the built-in owner policy. The images are cut by
  the release pipeline; until the first tag, the doc gives the commands
  to build them from a checkout.
- `/metrics` carries `lux_tunnel_sessions`, the number of tunnel
  sessions the scraped replica holds, on every installation: the gauge
  moves with a session opening and closing where the tunnel is on, and
  reads zero where it is off, so an expression over it tells a replica
  holding no session from one that is not being scraped. It has no
  labels; a session's Provider is already a series of
  `lux_provider_health`.
- `/metrics` carries `lux_provider_health`, a gauge with one series per
  Provider and state, `1` on the state the replica acts on and `0` on
  the other three, so `lux_provider_health{state="Unreachable"}` names
  the Providers whose targets are out of selection and the shipped
  `LuxProviderUnreachable` alert fires on them. A Provider deleted from
  the catalog leaves the metric at the health job's next tick.
- `latere.ai/x/lux/authorizer`: the vocabulary an authorization endpoint
  is written against, importable. It carries the actions `luxd` asks,
  one constant each, the resource shape it sends per action with the
  builders that render them, and the `limits` an allow may carry, as
  `WireLimits` for the endpoint that answers and `DecodeLimits` for the
  reading `luxd` does. A platform that kept a copy of the twenty-four
  strings and of the six wire names deletes it and imports this
  instead; the promise is the root packages', additive within a module
  major, so an action never changes its string and a `limits` member
  never changes its name. Nothing changes on the wire, and the minimal
  authorizer of `docs/plane.md` now decides by the package rather than
  by string literals.
- `LUX_DB_URL` selects the Postgres store: desired state, the Key
  hashes, the sealed credentials, the spend windows, the leases, the
  journal, the tunnel registry, and the usage aggregates become rows
  every replica shares and a restart keeps. `luxd serve` applies the
  embedded migrations at start after holding the stored schema to three
  rules: a dirty schema or one of another major refuses to start naming
  the version, one ahead within the major starts with one `WARN` line
  and serves, and one behind is migrated. The pool is sized by
  `LUX_DB_MAX_CONNS` (default 8), and the start-up line names the
  endpoint and the schema version, never the URL. `luxd check`'s
  `store`, `migrations`, and `db conns` rows read the database: `SELECT
  1` inside the readiness budget, the stored and embedded schema
  versions, and the cluster's `max_connections` less its reserved slots
  beside what the replicas open, a `warn` when the replicas together
  exceed it and a `fail` when one alone does; over a database whose
  schema is not applied yet the rows over the objects say so rather
  than fail. `luxd rewrap` runs over the store's rows and refuses a
  schema not at its own version. A database that does not answer at
  start is exit 1 naming the endpoint; one that goes away while serving
  fails readiness and serves again when it is back. The postgres tier
  runs the whole store suite, two `luxd` processes over one database,
  and `luxd check` against the cluster.
- A whole answer's spend is settled before its body reaches the caller,
  so the request a caller sends the moment it has the answer meets the
  Budget and spend the answer moved; before, a fast caller could slip
  one more request past a Budget the previous answer had exhausted.
- `lux-stubs`: an eighth listener, the index, whose `GET /` answers one
  document naming the URL of every other stub of the run and the
  credential the stub providers require, so a suite or a script handed
  that one address reaches the rest without parsing the startup lines
  or guessing a port; `-index-addr` binds it and the line
  `lux-stubs: index <url>` names it. `GET /_received` on a stub
  provider now names the recorded headers `headers`, the wire name a
  reader in another process decodes, and a streamed chat answer carries
  its finish reason on the last content event rather than in a frame of
  its own. With `LUX_TEST_STUBS_URL` pointed at the index, the
  conformance suite runs its stub-backed cases instead of skipping
  them.
- The doors' translation between dialects, their error envelopes and
  stream error frames, their model lists, the count emulation, the
  reading of every dialect's usage members, and the two member edits a
  passthrough body admits are `latere.ai/x/pkg/llmdialect/bridge`'s,
  imported by `gateway`, so a program that holds bytes in one
  provider's dialect and wants them in another imports the bridge with
  no gateway running. Nothing a caller of a door sees changes: the same
  bytes, headers, envelopes, codes, and records, held by the door tests
  and by the bridge's goldens, which are the doors' own bytes.
- Building a platform on the gateway: `docs/plane.md` is the page for a
  team that sells or governs model access. It says how a platform
  composes the gateway, either by running `luxd` and writing the
  webhooks or by importing `manifest`, `gateway`, and `metering` into
  its own binary; where each of its own concerns goes, row by row; what
  a minimal authorization endpoint looks like, as a program that
  compiles and runs (`examples/authorizer`); how a sandbox running
  untrusted code calls a model without holding a credential, and which
  credential each hop of that composition carries; the one command that
  proves a front still serves the contract; and what the gateway
  promises a platform and what it does not. `examples/plane` is a
  server of the second kind, built from the three packages with a
  store, an identity, and a control plane of its own, and the
  conformance suite runs against it.
- Release and installation: a `v*` tag runs the release pipeline,
  `.github/workflows/release.yml`, which requires the tag's commit to
  have passed `verify`, builds `luxd` and `lux` for `linux` and
  `darwin` on `amd64` and `arm64`, pushes the `luxd` and `lux-stubs`
  images by digest, signs them with cosign, attaches an SPDX bill of
  materials and a build provenance attestation to each, runs the
  conformance suite against the two digests, and only then tags them
  and creates the GitHub release with the CHANGELOG section as its
  body, `checksums.txt` signed as a blob, a deploy archive with the
  image pinned by digest, and the fixture the next release's suite
  reads. Images publish under the account that pushed the tag, so a
  fork's tag publishes under the fork's.
- `deploy/`: a kustomize base hardened as the threat model says, a
  `kind` overlay for a laptop cluster and a `generic` one for two
  replicas over Postgres, an HPA component, and the bootstrap Secret
  template for the four values no repository should carry. The
  Deployment rolls one replica at a time and never surges, so a rollout
  never asks the store for more connections than the running replicas
  hold.
- `luxd check`: the second role of the server binary prints one line
  per requirement of the installation, `ok`, `warn`, or `fail` with one
  sentence, in a fixed order from `version` to `tunnels`, and exits 1
  when any line failed. It dials the issuers, the authorizer with the
  probe every authorizer denies, the event sink with one signed
  `check.ping`, the request log archive with one empty object it
  deletes again, and every Provider, and changes nothing, so it is safe
  against a serving installation.
- `docs/install.md` walks an installation from nothing to a request
  through a door on a kind cluster, and CI runs its fenced blocks on
  every push against the checkout and after every release against the
  published artifacts, so the document cannot go stale.
- `Dockerfile.release` and `Dockerfile.stubs` copy the binaries the
  pipeline built onto the same runtime stage the developer image uses,
  now pinned by digest.

- `lux serve`: a session's carriers and heartbeat have ended when the
  session ends, so nothing of a session that closed writes to stderr
  after the command printed its close reason or connected again.
- The conformance suite: `test/conformance` runs the acceptance
  criteria of the manifest contract, the `/v1` API, the doors, the
  Keys, the identity boundary, and the usage records against any
  server, as `go test latere.ai/x/lux/test/conformance -run
  TestContract` with `LUX_TEST_URL` and `LUX_TEST_TOKEN` in the
  environment, or through `conformance.Run` with a `Config` whose
  `Token` mints through the caller's own issuer. It holds every `/v1`
  answer to the server's own `GET /v1/openapi.json`, names every object
  it creates `conf-<run>-*` under the label `conformance=<run>` and
  deletes them at teardown, mints one Key and no issuer token, skips
  the cases that need `LUX_TEST_STUBS_URL` by name when it is unset,
  and reads a `file` mode server's `/v1` at `LUX_TEST_INTERNAL_URL`.
- The usage routes: `GET /v1/usage` answers usage aggregated over a
  range, grouped by up to three of key, model, provider, owner, door,
  status, and a key label, in hour, day, or month buckets or one total,
  and filtered by key, model, provider, owner, and label, each taking a
  name or an id. `GET /v1/requests` answers the records themselves,
  newest first, with the same filters plus status, error, and stream,
  paged by `limit` (default `50`, at most `1000`) and `cursor`, and
  says in `source` whether they came from this replica's own recent
  records (`memory`) or from the archive. Both need a bearer, ask
  permission once with the action `usage.read`, and narrow the answer
  to what the permission service allows, so a query outside it comes
  back empty rather than refused; both are in the OpenAPI document.
- Tunnelled runtimes: a model server on a developer's or an operator's
  machine becomes a `Provider` with `spec.tunnel: true`, no `baseURL`
  and no credential, and is reached through one outbound HTTP/2
  connection its agent opens, so no inbound port, public name, or
  certificate is needed. With `LUX_TUNNEL_ENABLED=1` the gateway serves
  `POST /v1/providers/{id-or-name}/tunnel`, the session, which asks
  `provider.tunnel` at connect and lives as long as the bearer that
  opened it, refreshed by a heartbeat carrying a fresh token, and
  `POST /v1/providers/{id-or-name}/tunnel/carry`, the carriers the
  agent parks and the gateway hands requests to; a session ends with
  `superseded`, `token_expired`, `provider_deleted`, or `draining`, each
  telling the agent what to do next. Under the owner policy any
  subject may create, update, delete, and tunnel a `Provider` it owns
  with `tunnel: true`. Discovery lists the runtime's models at connect
  and on the interval, health reads the registry, so a tunnel that is
  gone is `Unreachable` and `status.tunnel.state` `Disconnected` within
  `LUX_TUNNEL_REGISTRY_TTL` (default `30s`, between `5s` and `5m`), and
  the doors, routing, limits, and metering treat a tunnelled Provider
  as any other. With several replicas, `LUX_TUNNEL_FORWARD_ADDR` is the
  address other replicas reach this one's internal listener at and
  `LUX_TUNNEL_FORWARD_SECRET` the comma separated bearers of
  `POST /internal/tunnel/{id}`, the first sent, every one accepted, so
  a rotation is a rolling deploy; the address without the secret, or
  either without the tunnel on, refuses to start. `lux_tunnel_sessions`
  is the sessions a replica holds. The agent side is a package the
  `lux serve` command of spec 014 wraps.
- Usage and metering: every request through a door ends in one usage
  record, the gateway's record with the cost the Model's `pricing` gives
  its tokens, an integer count of micro-units and never a float: one
  rounding, half up, over the whole sum, per 1, 1000, or 1000000 tokens,
  in any currency. Cached input is billed once at its own price,
  reasoning tokens are recorded and not billed, a count route, an
  opaque route, and a Model without a price are `priced: false`, and a
  request refused before it reached a provider has a record too. The
  records fold into hourly rows per key, model, provider, owner, door,
  status, and currency, which the store keeps and the usage API reads
  grouped by up to three dimensions, including a Key label, over
  hours, days, months, or a total, never summing two currencies; each
  replica also keeps the last 1000 records per key for the request
  list. `LUX_METERING_FLUSH` (default `1s`, between `100ms` and `1m`) is
  how often a replica writes its spend counters and its aggregates,
  `lux_tokens_total{direction}` and `lux_spend_microunits_total{currency}`
  follow the records, and `lux_metering_flush_lag_seconds` grows while
  the store refuses a flush. The two usage routes above read all of
  this.
- Keys and limits: a Key's value is `lux_` and forty characters from a
  secure source, shown once and stored as a hash, and a platform may
  supply its own value of 32 to 4096 bytes instead, which opens the
  doors by its exact bytes and is shown as `sup_` and eight hex
  characters of its hash. Each replica caches a Key lookup for
  `LUX_KEY_CACHE` (default `10s`), positive or negative, at most 100 000
  entries, drops an entry the moment the journal reports the Key updated,
  rotated, or deleted, and empties the cache after a file-mode `SIGHUP`;
  every lookup counts in `lux_key_cache_hits_total{result}`. A Key's
  `requestsPerMinute` and `tokensPerMinute` are token buckets per
  replica, so an installation with `n` replicas admits at most `n` times
  the configured rate; the token bucket is charged the request's
  estimate before it runs and settled to the measured count after, and a
  request refused later gives its whole reservation back. A spend limit
  and a Budget count in fixed windows in the store, and a replica refuses
  on its own view plus the store's last flushed total, so with `R`
  replicas, a flush of `F` seconds, `T` requests a second per replica,
  and a largest request cost `C`, a hard limit is exceeded by at most
  `(R − 1) × F × T × C + C`. An unpriced model or an opaque route is
  refused `model_unpriced` under any spend limit or Budget unless the Key
  sets `allowUnpriced`; a soft Budget never refuses; an exhausted window
  raises `key.exhausted` or `budget.exhausted` exactly once, across
  every replica. `status.state`, `status.usage`, and a Budget's `status`
  render from the counters at read time; `status.lastUsedAt` is written at
  most once a minute per Key. `LUX_DEFAULT_REQUESTS_PER_MINUTE` and
  `LUX_DEFAULT_TOKENS_PER_MINUTE` (default `0`, no limit) are the rates a
  Key gets when it names none. The `metering` package holds the window
  arithmetic, the counter key scheme, and a replica's deltas over the
  store; the doors that read all of this mount with the API.
- The request path: the `gateway` package is the data plane as one
  `http.Handler` for the four doors, `/openai`, `/anthropic`, `/gemini`,
  and `/lux`, each serving its dialect's own API under its prefix. A
  request presents a Key in any of the forms the SDKs use, names a
  model, and is answered by the provider that serves it: byte for byte
  when the door's dialect and the provider's are the same, translated
  through `latere.ai/x/pkg/llmdialect` when they differ with every
  field the provider cannot take named in `Lux-Loss`, streamed as it
  arrives either way. Every refusal is one fixed code in the door's own
  error shape with `Lux-Error` beside it, raised before a byte reaches a
  provider; `GET /v1/models` on a door is the Key's own model list in
  that dialect's shape; a token count no provider answers is estimated
  and says so with `Lux-Estimated: true`. Every request ends in one
  record and counts in `lux_requests_total`,
  `lux_request_duration_seconds`, and `lux_time_to_first_byte_seconds`.
  The handler is not mounted yet: the Key lookup, the windows, the
  routing, the upstream client, and the record's cost are the specs
  that follow, and `luxd serve` gains the doors when they land.
- Providers: a Provider's credential is sealed the moment it is applied,
  envelope encryption under the keys in `LUX_SECRETS_KEK`, one to eight
  keys of which the first wraps and every one opens, and `luxd serve`
  refuses to start without a key that opens every stored credential,
  naming a bad key by its position and never by its value; the file mode
  reads its credentials from the environment and needs no key. Rotation
  is `LUX_SECRETS_KEK=new,old`, then `luxd rewrap`, which re-wraps every
  stored data key under the new key and prints one line, then
  `LUX_SECRETS_KEK=new`; until the Postgres store lands the role says so
  and exits. Discovery reads every Provider's model list on
  `LUX_DISCOVERY_INTERVAL` (default `1h`), and at once when a Provider
  is created or re-addressed, and declares each name as a Model
  `<provider>/<name>` with `status.source: discovered`; a declared Model
  of the same name wins, a failed list changes nothing, and a name the
  schema refuses is a warning in `status.discovered.warnings`. Health
  probes every Provider's model list on `LUX_HEALTH_INTERVAL` (default
  `30s`), publishes `status.health` and every Model's
  `status.available`, and raises `provider.unreachable` and
  `provider.healthy` once per transition. Every request toward a
  provider goes through one client per Provider: pinned to its base URL,
  no proxy, no redirects, TLS 1.2 or later, HTTP/2, no compression added,
  a private address refused at dial unless `LUX_UPSTREAM_ALLOW_PRIVATE=1`,
  and `spec.concurrency` in-flight requests at most.
- The store: `luxd serve` holds desired state, Key hashes, credential
  rows, spend counters, leases, the event journal, and the tunnel
  registry in memory by default and says so at start in one line, and
  `LUX_MANIFEST_DIR` selects the file mode, a directory of manifests read
  at start and on `SIGHUP`, one object per `.yaml` or `.json` file, with
  a Provider's credential and a Key's value read from the variables the
  manifests name and the API read-only. `LUX_DB_URL` and
  `LUX_DB_MAX_CONNS` are read and checked; the Postgres store itself
  lands in a later release, and setting the URL is refused at start
  until it does.
- Identity for the control plane: `luxd` accepts a bearer from any
  OpenID Connect issuer listed in `LUX_OIDC_ISSUERS`, signed `RS256` or
  `ES256`, with `aud` containing `LUX_OIDC_AUDIENCE` (default `lux`),
  and refuses to start on an issuer it cannot read or whose key set has
  no usable key. Permission is asked of the authorizer at
  `LUX_AUTHORIZER_URL` with `LUX_AUTHORIZER_TOKEN`, in the twenty-four
  actions of the identity spec with one flat `resource` per action and
  every claim of the token forwarded verbatim; a deny is `forbidden`,
  any answer that is no decision is `authorizer_unavailable`, and a
  refused reference in a manifest reads as `not_found`. Without an
  authorizer the built-in owner policy applies, with `LUX_ADMIN_SUBJECTS`
  as its administrators. `LUX_AUTHORIZER_TIMEOUT` bounds one decision;
  `LUX_OIDC_INSECURE_ISSUERS` admits an `http://` issuer off loopback
  for a test. The `/v1` routes that use all of this are not mounted
  yet; the specs say when.
- The manifest contract: `manifest` and `manifest/v1` decode a
  `Provider`, `Model`, `Key`, or `Budget` from YAML or JSON with one
  schema, refuse an unknown field with its path, validate every field
  rule, fill every default, and resolve the references through a
  `Lookup`; the golden corpus under `manifest/testdata/v1/` is the
  contract's fixture. Fields of note: a Model name is any number of
  `/`-joined segments; money is at most 12 integer digits and renders
  in its shortest form; a Key's effective expiry is `status.expiresAt`.
- The repository: the `luxd` binary serving its probes on two listeners,
  typed configuration from `LUX_*` variables, the quality gate, and the
  design specs. Nothing routes a model request yet; the specs say what
  will.
- The design: Lux is an LLM gateway that serves every provider's API at
  one address; the API group is `lux.latere.ai/v1beta1`; four kinds, a
  `Provider` for an upstream with its dialect, base URL, and write-only
  credential, a `Model` for a routable name with targets, weights,
  fallback, and pricing, a `Key` for the credential a workload holds with
  its model selectors, limits, and expiry, and a `Budget` for a spend
  window several keys draw from. A provider credential never leaves the
  gateway. Identity comes from any OpenID Connect issuer and permission
  from an authorizer endpoint the operator writes, with a built-in owner
  policy. Dialect translation between OpenAI, Anthropic, Gemini, and the
  lux-native dialect goes through `latere.ai/x/pkg/llmdialect`.
- Routing: a request to a Model goes to one of its targets by
  `priority`, then by `weight`, with a weight of `0` kept for when every
  weighted target at that priority has failed; a target whose provider
  is `Unreachable` or whose circuit is open is not tried. `fallback:
  onError` moves a request to the next target on a connection failure, a
  timeout, or a `408`, `429`, or `5xx` before any byte reached the
  caller, once per target and with no pause between; `fallback: never`
  answers the first failure. Five such failures in a row open a target's
  circuit for 30 seconds, after which one request probes it, and the
  `lux_circuit_open` gauge shows an open circuit by provider and upstream
  model. `gateway.NewTargetRouter` is the router for a platform that
  mounts the handler; the doors mount in `luxd serve` with the API.
- The API: `luxd serve` mounts the four doors and the control plane
  under `/v1` on the public listener. Apply a `Provider`, `Model`, `Key`,
  or `Budget` with `PUT /v1/{kind}s/{name}`, a manifest in JSON or YAML
  with or without its envelope, `201` on create and `200` on update,
  with `ETag` and `If-Match`, `If-None-Match: *` for create-once; read by
  id or name; list with `label`, `owner`, `limit`, `cursor`, and for
  Models `source` and `provider`, paged by `next_cursor`; delete, with
  `budget_in_use` and `provider_in_use` while something still names the
  object; `POST /v1/keys/{id-or-name}/rotate` for a new value. A Key's
  value is in the create and rotate responses and nowhere else; a
  supplied one shows as `sup_`. Every request carries a bearer from an
  issuer in `LUX_OIDC_ISSUERS` and asks the authorizer its route's
  action; every refusal is one JSON envelope with a code from the one
  error table of both planes, the fixed sentence in `message`, the
  developer detail in `details.detail`, and `Lux-Request-Id` on every
  response with a caller's `X-Request-Id` echoed. `GET /v1/self` is the
  caller as the server sees it, `GET /.well-known/lux` the server before
  any token, and `GET /v1/openapi.json` the document generated from the
  Go types, committed as `api/openapi.yaml`. `LUX_PUBLIC_URL` is now
  required in every mode; `LUX_REQUESTS_PER_MINUTE` (default `600`) is
  the rate per subject and `LUX_UNAUTHENTICATED_REQUESTS_PER_MINUTE`
  (default `60`) the rate of refused credentials per client address on
  both planes, behind the proxies `LUX_TRUSTED_PROXIES` names;
  `LUX_MAX_MANIFEST_BYTES` (default `65536`) bounds a manifest;
  `LUX_UPSTREAM_TIMEOUT` and `LUX_MAX_BODY_BYTES` now reach the resolver
  and the doors. In file mode `/v1` is read-only on the internal
  listener and needs no bearer. `/metrics` on the internal listener
  serves one registry with every family.
- Request log and events: every mutation through `/v1` and every state
  change worth knowing about, a Provider becoming unreachable or healthy
  again, a Key or a Budget reaching its spend, a Model discovered or
  removed by discovery, is journalled and, with `LUX_EVENTS_URL` and
  `LUX_EVENTS_SECRET` set, delivered to that URL as one JSON body per
  event with `Lux-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256 of
  "<t>.<body>">`, at least once and in order per object, retried from a
  second to five minutes for 24 hours and then dropped with an error
  line; a sink named later is not sent what happened before it was set,
  and a sink deduplicates on `id`. With `LUX_REQUESTLOG_EXPORTER=s3`
  every usage record is also archived as NDJSON objects in
  `LUX_S3_BUCKET` at `LUX_S3_ENDPOINT` under `LUX_S3_PREFIX` (default
  `lux/`), keyed by UTC hour, replica, and ULID, in batches of 5000
  records or every 30 seconds, from a buffer of 50 000 records that
  drops the oldest when the bucket does not keep up; `LUX_S3_REGION`
  (default `us-east-1`), `LUX_S3_ACCESS_KEY`, and `LUX_S3_SECRET_KEY`
  are the client's, with no credential chain. `lux_events_pending` and
  `lux_requestlog_dropped_total` say how much waits and how much was
  lost. `GET /v1/requests` reads the archive as `source: archive` once
  the API takes the reader.
- The `lux` command: one binary that speaks the `/v1` API from a shell
  or from an agent. `lux apply -f` sends the documents of one or more
  files in order and stops at the first refusal, and
  `--credential-from-env NAME` sends a Provider's credential from the
  environment and never from a file; `lux get`, `lux list`, and
  `lux delete` address the four kinds by name or id, `lux keys rotate`
  mints a new value, `lux usage` and `lux requests` read the two usage
  routes, `lux whoami` says who the token belongs to, and `lux models`
  asks the lux door which models a Key may call. `lux keys create`,
  `lux providers create`, `lux models create`, and `lux budgets create`
  build a manifest from flags, and `--dry-run` prints it instead of
  sending it. Output is the server's own JSON, or `-o yaml`, `-o table`,
  and `-o wide` rendered locally. Exit 0 is done; 1 is a refusal or an
  unreachable server, with the server's sentence on stderr and the code,
  the paths, the detail, and the request id under `-v`; 2 is a wrong
  command with nothing sent. `LUX_URL` with `LUX_TOKEN` or
  `LUX_TOKEN_FILE`, read on every request, reaches `/v1`; `LUX_KEY`
  reaches a door, with `LUX_BASE_URL` and `LUX_API_KEY` as an SDK's
  fallbacks. The skill at `skills/lux/SKILL.md` teaches an agent the
  command, and `docs/cli.md` is its `-help`, command by command.
  `lux serve` arrives with the tunnel.
- Observability: `luxd` reads the standard `OTEL_*` variables and, with
  `OTEL_EXPORTER_OTLP_ENDPOINT` set, exports traces, metrics, and logs
  over OTLP/HTTP with W3C propagation and a parent-based sampler; with
  it unset nothing leaves the process. Every request is one
  `lux.request` span with one `lux.upstream` child per provider tried,
  or one `lux.api` span with its `lux.authorizer` and `lux.store`
  children, and no span carries a subject, an owner, a Key id, a Key
  prefix, or a caller address. Logs are JSON on stderr with `service`,
  `version`, and `replica` on every line, `trace_id` and `span_id` on a
  line written inside a span, one `INFO` line per request with the
  fixed fields of the observability spec's two rows, and any minted Key
  value truncated to its twelve-character prefix wherever it is
  written. `/metrics` adds `lux_output_tokens_per_second{provider,model}`,
  `lux_upstream_requests_total{provider,status}`, and
  `lux_upstream_duration_seconds{provider}`; the metric table, the
  bucket boundaries, and the span and log field sets are the spec's, and
  `deploy/base/prometheusrule.yaml` carries the ten alerts an
  installation starts with.
- `lux serve` attaches a model runtime on your own machine to a
  gateway: it applies a `Provider` with `spec.tunnel: true` from
  `--dialect`, `--as`, `--include`, `--exclude`, and `--label`, then
  holds one outbound session open and serves what the gateway sends
  against `--upstream`, whose address never leaves the machine. It
  reconnects with backoff from one second to thirty while the gateway
  can be reached, sends a token the `--token-file` gains in a
  heartbeat rather than reconnecting, exits 0 on `SIGINT` and
  `SIGTERM` with the session closed cleanly, and exits 1 when the
  gateway ends the session for good.
- Test stubs and tiers: `lux-stubs` serves a stub provider per dialect,
  the stub issuer and authorizer of `latere.ai/x/pkg`, and a stub sink
  that verifies `Lux-Signature`, each on its own loopback address. A stub
  provider answers as a function of the request and fails on demand by
  upstream model name (`fail-500`, `fail-429`, `hang`, `redirect`,
  `tokens-<in>-<out>`, and the rest of the table) or by the
  `Lux-Stub-Fail` header. `make run` starts the stubs and `luxd` on
  ports derived from the checkout, applies `deploy/examples/`, and
  prints `LUX_URL`, `LUX_TOKEN`, and `LUX_KEY`; `make run-file` is the
  same in the file mode; `make run-down` stops both. `make test-e2e`
  runs the integration tier, `luxd` and `lux-stubs` as processes, and
  `make test-postgres` the postgres tier, which refuses to run without
  `LUX_DB_URL`; `verify.yml` runs both on every push.
