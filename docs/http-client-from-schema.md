# Design: build an HTTP client from instance settings and a dsconfig schema

Status: draft for review. An [MVP](#mvp) of part of it is in [`httpconfig/`](../httpconfig).

## Summary

A small Go package that takes a data source instance's settings and its dsconfig schema and returns a `*http.Client`. It reads fields by **role**, not by storage key, so two plugins that name the same setting differently behave the same way.

It is a library that a plugin can adopt on its own, one plugin at a time, to normalise how it connects. It builds on `grafana-plugin-sdk-go/backend/httpclient` and does not replace it.

```go
//go:embed dsconfig.json
var schemaJSON []byte

schema, err := dsconfig.ParseAndResolveSchemaJSON(schemaJSON) // needs the dsconfig/packs import
client, err := httpconfig.NewClient(ctx, schema, instanceSettings)
```

## Goals and non-goals

Goals:

- The same settings produce the same wire behaviour in every plugin that adopts it.
- No data migration. No stored key is renamed or rewritten.
- Adoption is per plugin, and checked against that plugin's current behaviour before it switches.

Non-goals:

- SQL data sources. A separate `sqlconfig` package may follow.
- Replacing the SDK client, its middleware chain, or the cloud SDKs.
- Defining how settings are edited or saved.

## MVP

`httpconfig/` is its own module, `github.com/grafana/dsconfig/httpconfig`, so only its users take its dependencies. It has `Resolve`, `Options` and `NewClient`, and no options yet.

To see the flow from an example schema with a bearer token to requests, against local test servers with fake credentials:

```console
cd httpconfig
GOWORK=off go run ./examples/quickstart
```

`./examples/sentry` walks through the same flow with a Sentry-shaped schema.

It covers the auth methods `none`, `basic` and `bearer`, the base URL, the request timeout, custom headers, TLS skip verify, the destination guard with its [request policy](#request-policy), and whatever the SDK options already carry (certificates, PDC, connection tuning).

Where it is narrower than the design below:

- No expression is evaluated. With a virtual selector, the `*.enabled` flags decide. A selector that writes anything other than those flags is an error, and so is a stored selector with a value.
- Only the base URL takes its schema default. A base URL is required, as `WithAllowedHosts` is future work.
- The request policy has one rule, the single destination. There are no allow or deny lists and no path or method rules.
- CA and client certificates are applied by the SDK, so they must be stored under its keys. `Spec.TLS` only carries `InsecureSkipVerify`.
- A connection setting is a field with an `auth.`, `tls.`, `transport.`, `endpoint.` or `http.` role, any field in `secureJsonData`, the root URL, or a key the SDK acts on. Indexed pairs are checked under their stored keys. Custom header pairs are applied, declared or not. There is no `WithHandledFields`.
- No `forwardOAuth`, `apiKey`, OAuth2, SigV4, Azure or Google auth, and no forwarding of incoming headers.
- No default response size limit of its own, no conformance suite and no feature flag.

## Where we are today

**The SDK reads fixed key names.** [`DataSourceInstanceSettings.HTTPClientOptions`](https://github.com/grafana/grafana-plugin-sdk-go/blob/main/backend/common.go) turns `basicAuth`, `timeout`, `tlsAuth`, `tlsAuthWithCACert`, `httpHeaderName1` and similar keys into `httpclient.Options`, and adds secure socks proxy (PDC) options. A setting stored under another name is the plugin's job.

**Plugins fill the gap differently.**

| Plugin | How it builds the client (`pkg/`) |
| --- | --- |
| Prometheus | SDK options, sets `ForwardHTTPHeaders` (`promlib/client/transport.go`) |
| Tempo | SDK options, sets `ForwardHTTPHeaders` (`tempo/tempo.go`) |
| Elasticsearch | SDK options, adds SigV4 middleware and the API key header itself (`elasticsearch/elasticsearch.go`) |
| Infinity | Own `http.Transport` and auth chain, own keys such as `auth_method` and `timeoutInSeconds` (`httpclient/httpclient.go`, `models/settings.go`) |

**Roles are only partly filled in.** Storage fields with a role, out of connection fields, in the `pkg/schema/dsconfig.json` of eight plugins:

| Category | All 8 | The 5 with an HTTP protocol |
| --- | --- | --- |
| Auth | 43 / 79 | 34 / 59 |
| TLS | 34 / 54 | 24 / 34 |
| Endpoint | 9 / 13 | 6 / 10 |
| Timeout | 5 / 14 | 4 / 7 |
| Proxy / PDC | 0 / 17 | 0 / 8 |
| **Total** | **91 / 177** | **68 / 118** |

The eight are PostgreSQL, MySQL, MSSQL, ClickHouse, Infinity, Prometheus, Elasticsearch and Tempo. The last five form the HTTP column. Method: merge `baseFields` packs as `resolve.go` does, skip virtual fields and array item fields, and put each field in a category by its storage key with a hand-written key list. Headers, query parameters and everything else are not counted. The categories are a judgement call, so read the numbers as approximate.

**One role, several meanings.** A generic builder cannot act on these safely:

| Role | Meanings in use |
| --- | --- |
| `endpoint.baseUrl` | full URL (`plugin_sdk_settings`), "host and port" (`sqleng_settings`) |
| `transport.timeoutSeconds` | request timeout (`plugin_sdk_settings`, Prometheus), connect timeout (`sqleng_settings.connectionTimeout`) |
| `tls.caCert` | PEM content (packs), path to a file (MSSQL `sslRootCertFile`) |
| `auth.discriminator` | the method selector (Infinity `auth_method`), one boolean flag (Elasticsearch `apiKeyAuth`) |

**Schemas are not available at run time yet.** In all eight plugins `dsconfig.json` is embedded only by `dsconfig_test.go`. An adopting plugin has to embed it in the binary and depend on `dsconfig` directly.

## Design

```mermaid
flowchart LR
  A[dsconfig schema] --> C[Resolve]
  B[instance settings:<br/>root, jsonData,<br/>secureJsonData] --> C
  C --> D[Spec:<br/>typed, explicit units]
  D --> E[SDK httpclient.Options]
  F[Authenticators:<br/>AWS, Azure, Google] --> E
  E --> G[SDK Provider.New]
  G --> H["*http.Client"]
```

`Resolve` is pure: no network, no environment, no clock. Everything about "which key means what" is in that step.

### API sketch

Package `github.com/grafana/dsconfig/httpconfig`, in its own module. It imports no cloud SDK. This is the full design. The [MVP](#mvp) has part of it.

```go
type Method string // "none", "basic", "forwardOAuth", "bearer", "apiKey", "oauth2ClientCredentials", ...

type Secret struct{ v string } // prints and marshals as "[redacted]"; Reveal() returns v

type Spec struct {
    BaseURL        *url.URL
    Auth           Auth          // Method plus its typed credentials
    TLS            TLS           // PEM bytes, server name, InsecureSkipVerify
    RequestTimeout time.Duration // zero means the SDK default
    Headers        []Header      // name and Secret value
}

func Resolve(s *dsconfig.Schema, in backend.DataSourceInstanceSettings, o ...Option) (Spec, error)

// Options is for plugins that add their own middleware before building.
func Options(ctx context.Context, s *dsconfig.Schema, in backend.DataSourceInstanceSettings, o ...Option) (httpclient.Options, error)

func NewClient(ctx context.Context, s *dsconfig.Schema, in backend.DataSourceInstanceSettings, o ...Option) (*http.Client, error)

// Authenticator adds a method the package does not implement itself.
type Authenticator func(ctx context.Context, spec Spec, opts *httpclient.Options) error

func WithAuthenticator(m Method, a Authenticator) Option
func WithMiddlewares(m ...httpclient.Middleware) Option

// WithHandledFields lists connection fields the plugin applies itself.
func WithHandledFields(ids ...string) Option

// WithoutResponseLimit removes the default response size limit.
func WithoutResponseLimit() Option

// WithAllowedHosts sets the destinations that may receive credentials,
// each a scheme, host and port. Future work.
func WithAllowedHosts(hosts ...string) Option

// WithDeniedHosts refuses destinations, even ones that are otherwise
// allowed. Future work.
func WithDeniedHosts(hosts ...string) Option
```

`Options` checks the JSON types of the settings, then starts from `in.HTTPClientOptions(ctx)`, so metric labels, proxy options and TLS version toggles stay as they are. It then **replaces** basic auth, TLS material, SigV4, headers and the request timeout with what `Spec` says. There is no silent fallback to the fixed key names for those. It calls `Provider.New`, not `httpclient.New`, so the SDK's default middlewares remain.

### Choosing the auth method

Prometheus and Elasticsearch already describe this: a virtual `authMethod` field whose `storage.computed.read` turns booleans into one value, and `effects` that write them back.

```text
root_basicAuth == true ? 'BasicAuth' : (jsonData_oauthPassThru == true ? 'OAuthForward' : 'NoAuth')
```

Four gaps stop a library from using it:

1. **No role.** Those virtual selectors do not carry `auth.discriminator`.
2. **No shared values.** Basic auth is `BasicAuth` in Prometheus and `basicAuth` in Infinity. No auth is `NoAuth` or `none`.
3. **No evaluator.** `schema.md` says expressions are stored, not evaluated, and the repo has no Go evaluator.
4. **Two reference styles.** Prometheus refers to field ids (`root_basicAuth`). Elasticsearch refers to paths (`root.basicAuth`).

Proposal:

- Add `authMethod` to `FieldOption`, mapping a plugin's stored value to the shared one. Stored values do not change. The one selector whose options carry it is the method selector, so provider-level selectors (AWS or Azure credential type) do not clash. `schema.json` is regenerated.

  ```json
  { "label": "Forward OAuth Identity", "value": "OAuthForward", "authMethod": "forwardOAuth" }
  ```

- Evaluate `read` with `cel-go` in a restricted environment: only declared non-secret fields are bound, absent values bind to the default or zero value, and `secureJsonData` is never bound. Paths are the canonical style. Ids stay accepted where they are valid identifiers.
- A stored selector (Infinity) is read directly. When legacy settings have no value, the fallback has to be in the schema as a `read` expression. Today Infinity derives it in Go, and forward OAuth wins over basic auth there. With the SDK client, basic auth wins when both are on. The schema has to state each plugin's order.
- A schema with no selector uses the `*.enabled` roles. Two of them true is a configuration error.
- A schema with no selector and no `*.enabled` role that declares one method uses it, and a missing credential is a configuration error. Declaring more than one is a configuration error.

### Roles to add

All additive. Because the vocabulary is closed, a plugin needs the new `dsconfig` version before it uses them.

| Role | For |
| --- | --- |
| `tls.clientAuth.enabled`, `tls.caCert.enabled` | `tlsAuth`, `tlsAuthWithCACert` |
| `tls.caCertPath` | file path, separate from PEM content |
| `endpoint.hostPort` | host and port without a scheme |
| `transport.connectTimeoutSeconds` | connect timeout, separate from request timeout |
| `auth.apiKey.enabled` | boolean flags such as `apiKeyAuth` |
| `auth.forwardOAuthToken.allowFallback` | use the configured basic credentials when a request carries no incoming identity |

PDC needs no role yet. The SDK reads `jsonData.enableSecureSocksProxy`, and the builder keeps that.

### Behaviour contract

| Area | Behaviour |
| --- | --- |
| Endpoint | A base URL is an absolute `http` or `https` URL. Anything else is a configuration error. Some plugins treat the base URL as optional: an instance without one has a nil `Spec.BaseURL` and needs an explicit `WithAllowedHosts` list. With neither, building the client is a configuration error. `WithAllowedHosts` is future work, so until then a base URL is required. |
| Auth | Exactly one method per instance. v1 covers `none`, `basic`, `bearer` and `forwardOAuth`. `apiKey` and OAuth2 follow. |
| Unapplied settings | `Resolve` returns a configuration error for any connection field that has a value and that it cannot apply, unless the plugin lists it as handled with `WithHandledFields`. Nothing is dropped silently. Settings the builder takes from the SDK options (PDC, dial, keep-alive and pool tuning) count as applied. Custom headers are applied without being declared. Whether a role is enough to mark a field as a connection setting is still to be settled. |
| TLS | Client certificate and CA apply only when their flag is on. PEM that does not parse is an error. Verification is skipped only when `transport.tlsSkipVerify` is true. |
| Proxy / PDC | The transport is always built by the SDK with `ProxyOptions`. Authenticators that fetch tokens must use the same proxy path. If the settings ask for PDC and the proxy is not available, building the client returns a configuration error. |
| Timeouts | `transport.timeoutSeconds` sets the request timeout. Dial, keep-alive and pool tuning keep SDK values. JSON types are validated before the SDK is called: a number may be given as a number or a numeric string, which the builder converts, and anything else is a configuration error. The builder never emits a zero timeout: a missing or zero value gets the default. |
| Response size | Responses have a default size limit, set in step 2. Removing it takes `WithoutResponseLimit`. |
| Retries | None. The SDK has no retry middleware. A later opt-in could retry idempotent requests and honour `Retry-After`. |
| Custom headers | The SDK's `httpHeaderName{n}` and `httpHeaderValue{n}` pairs, whether or not the schema declares them, and the pairs of any `http.header` field through its `storage` mapping. They go only to allowed destinations. A custom `Authorization` header, in any letter case, with `basic` or `bearer` auth is a configuration error; with `none` it is sent. With `forwardOAuth`, a custom header that is an identity header (`Authorization`, `X-Id-Token`, `X-Grafana-Id`) is a configuration error. So is a header that changes routing or framing: `Host`, `Connection`, `Content-Length`, `Keep-Alive`, `Proxy-Authorization`, `Proxy-Connection`, `TE`, `Trailer`, `Transfer-Encoding` or `Upgrade`. |
| User identity | See below. |
| Errors | Typed: configuration (names the field, never the value), missing user identity, destination not allowed. Transport errors keep the SDK's error source. |
| Health check | Building the client does no I/O. `CheckHealth` uses the same client as queries. Message and code taxonomy are left to the health-check error RFC ([#110](https://github.com/grafana/dsconfig/issues/110)). |

### Forwarded user identity

With `ForwardHTTPHeaders` set, the SDK forwards every HTTP header attached to the incoming plugin request. The builder should forward identity headers (`Authorization`, `X-Id-Token`, `X-Grafana-Id`) **only** when the method is `forwardOAuth`, and leave other forwarded headers as the plugin has them today. This needs either an SDK option or two small middlewares around `ContextualMiddleware`. Cookie forwarding follows the plugin's current cookie settings.

- Identity is applied per request from the request context and never stored on the client. Users share pooled connections, which is safe only because identity travels in each request.
- Any token the builder or an authenticator caches is keyed by at least data source UID, settings version, user and scopes.
- Auth schemes that bind identity to a connection are not supported for user identity.
- Some requests have no user, for example those from alerting. With `forwardOAuth` they fail before being sent, with the typed error. The exception is an instance that turns on a field with `auth.forwardOAuthToken.allowFallback`: those requests use the configured basic credentials. The fallback applies only when the request carries no incoming identity, meaning none of those identity headers. ClickHouse has such a setting today (`oauthPassThruAllowFallback`).

### Cloud SDK middleware

Cloud methods plug in as authenticators that live with the plugin or in a small adapter package.

| Method | Authenticator does |
| --- | --- |
| AWS | fills `opts.SigV4`, sets the service name, appends `awsauth.NewSigV4Middleware()` from `grafana-aws-sdk` |
| Azure | parses credentials, calls `azhttpclient.AddAzureAuthentication` with scopes and allowed endpoints from `grafana-azure-sdk-go` |
| Google | appends `tokenprovider.AuthMiddleware(provider)` from `grafana-google-sdk-go` |

A method with no registered authenticator is a configuration error, never an unauthenticated client.

## Security

- **Secrets** are held as `Secret`. They are never logged, put in errors, bound to expressions or used as metric labels.
- **Destination binding.** Credentials and secret headers are sent only to the scheme, host and port of the configured endpoint (and, for token exchange, the configured token URL). The check is a middleware that runs on every round trip, so it covers redirects. The builder must install it with `opts.ConfigureMiddleware`, keeping any function already set, and leave `Options.Middlewares` nil, adding its own middlewares (including `WithMiddlewares`) the same way. The guard then stays in place when a plugin overwrites `Middlewares` or calls `httpclient.New` directly. A gRPC client, or a separate client for token exchange, must have the binding applied to it explicitly.
- **Redirects** to another destination are refused. Same-destination redirects are followed, with Go's limit of 10.
- **Userinfo.** A base URL with userinfo (`user:password@`) is a configuration error, and a request or redirect URL with userinfo is refused, so it cannot take the place of the configured credentials.
- **Changed endpoint.** The library sees only current settings. It cannot tell which host a stored secret was saved for. Binding a secret to that host needs a check where settings are saved (open question).
- **Host restrictions.** The default allow list is the endpoint itself. A wider list has to be explicit. With no base URL there is no default, and the explicit list is what destination binding checks. Wider lists are future work: see [Request policy](#request-policy). The library does not block private address ranges, because data sources commonly live on private networks.
- **TLS skip verify** is explicit in `Spec` and visible to callers.

### Request policy

The destination guard asks one internal policy whether a request may be sent. The policy sees the whole `*http.Request`, on every round trip. It has one rule today: allow the scheme, host and port of the base URL. A URL with userinfo is refused whatever the rules say.

Later rules extend the policy on these terms. None of them is implemented.

- **Default deny.** A request that no rule allows is refused.
- **Deny beats allow.** A request that matches a deny rule is refused, whatever else allows it and whatever order the rules were added in.
- **Rules compose.** A host rule names destinations. Path and method conditions narrow a rule further, so that one allow rule can mean `GET` below one path of one destination, and a deny rule can cover a whole host or one method on one path.
- **Parsed components only.** A rule compares the scheme, host, port, path and method of the parsed request, never a raw string prefix: `https://api.example.test` is a string prefix of `https://api.example.test.other.test`.
- **Path normalisation comes first.** Before path rules are added, the design has to define how dot segments (also percent-encoded), encoded separators such as `%2F` and `%5C`, repeated slashes and trailing slashes are treated, so that the rule and the server read the same path. A path that can be read two ways is refused. Paths match on whole segments, so `/api` does not cover `/apis`.

Public options add rules, and the base URL stays the default allow rule. `WithAllowedHosts` allows further destinations, which then receive the credentials and custom headers too, and lets an instance without a base URL be built. `WithDeniedHosts` adds deny rules. Path and method rules would get options of their own.

## Conformance tests

The contract is tested as settings JSON in, wire behaviour out, with no mocks of the transport.

- Fake servers: HTTP, TLS, mTLS, SOCKS5 (PDC path), a redirector to a second host, and a blackhole for timeouts.
- Table of cases shared by all plugins: each method, each TLS mode, headers, timeout, missing user, redirect, bad PEM, PDC requested with no proxy available.
- **Golden legacy settings per plugin**: real shapes of stored settings, including old ones with absent or conflicting flags. The current client and the new one must send the same requests. Every intended difference is listed.
- Header forwarding reuses the SDK's `backend/headertest` suite.
- Schema lint: every connection field has a role or is listed as handled by the plugin, at most one method selector, every `read` expression compiles.

## Rollout

Each step is a separate, small PR. Adoption starts with the candidate plugins below, behind one feature flag.

1. `Resolve` and `NewClient` for `none`, `basic`, `bearer`, TLS, timeout and headers. The [MVP](#mvp) starts this.
2. Golden tests for Sentry, the response size limit and the conformance suite.
3. The feature flag and its shared helper. Then Sentry adopts.
4. New roles, `FieldOption.authMethod`, the schema lint, expression evaluation and `forwardOAuth`. Then Zipkin and Jaeger adopt, one at a time.
5. OpenTSDB adopts.
6. `apiKey` and the AWS authenticator, then Elasticsearch adopts.
7. OAuth2, the Azure and Google authenticators, then the deferred plugins.

ClickHouse connects through `clickhouse-go`, so it is not in this plan.

### Feature flag

One OpenFeature flag covers every plugin. There are no per-plugin flags, which would add one to maintain for each adopter.

- **Name** (proposed): `datasources.http-client-from-schema`. Data source flags are usually named `<plugin-id>.<flag-name>`, and no exception for a shared flag was found, so the name has to be agreed with the owner of that convention.
- **Declaration.** Boolean, off by default, declared before any code reads it. The backend reads it through `config.GrafanaConfigFromContext(ctx).OpenFeature()`, not the legacy `FeatureToggles()`, using one shared helper.
- **Per-plugin control.** The helper adds a `pluginId` attribute to the evaluation context, from `backend.PluginConfigFromContext(ctx).PluginID`, and the flag targets a list of IDs. Removing an ID switches that plugin back. No such attribute is sent today and this is untested end to end, so prove it before the first adoption.
- **Choosing the client.** The instance builds both clients and a `RoundTripper` picks one per request. A choice made at construction would not change cached instances.
- **Failure.** If the schema does not resolve, requests use the old client and the fallback is counted. If the flag cannot be evaluated, it is false.
- **Timing.** A flag change is not instant: allow about a minute, longer if the flag service has errors. New plugin code reaches users only when the plugin is released.

For each plugin:

- Before enabling, golden tests show the old and new clients send the same requests.
- Ramp from development to staging, canary and production.
- Watch, labelled old or new: error rate, 401 and 403 responses, latency, health check failures, fallback count and flag evaluation errors.

### Initial candidates

In adoption order. Each plugin also has to embed its schema, and map its selector options with `authMethod` if it has a selector.

| Plugin | Why | Gaps to close first |
| --- | --- | --- |
| 1. [Sentry](https://github.com/grafana/sentry-datasource/blob/6ae05f3a208d15c894fcf60125dd9255a6884b60/pkg/plugin/plugin.go#L50-L73) | The first target. One auth method, a bearer token, and no selector. | Golden tests and the flag. Its wrapper adds `Authorization` itself, so the plugin drops that on the new path. Intended differences: a `timeout` of 0 gets the default rather than no timeout, and a connection setting its schema does not declare, such as a root `url`, is refused. Custom headers are sent. |
| 2. [Zipkin](https://github.com/grafana/grafana-zipkin-datasource/blob/82075f2c69a5967a40706086f18c1851259506f5/pkg/zipkin/zipkin.go#L22-L31) | A simple client. Its selector already has `auth.discriminator`. | Its `read` expression uses the dotted pack id `plugin_sdk_settings.basicAuth`, which the proposed evaluator does not cover: it is neither a path nor a valid identifier. Rewrite it with paths. |
| 3. [Jaeger](https://github.com/grafana/grafana-jaeger-datasource/blob/960f40810f5f2ae45cabe299e58b2fdfad627bf4/pkg/jaeger/jaeger.go#L28-L37) | Same shape as Zipkin. | Its selector lacks the role. |
| 4. [OpenTSDB](https://github.com/grafana/grafana-opentsdb-datasource/blob/f44b9b5ea158afaa218921319dfac151bf9ba52b/pkg/opentsdb/opentsdb.go#L29-L38) | Plain SDK options and `httpclient.New`. No selector, so the `*.enabled` flags decide. | `oauthPassThru` and `keepCookies` are refused until supported. A `timeout` of 0 gets the default rather than no timeout. |
| 5. [Elasticsearch](https://github.com/grafana/grafana-elasticsearch-datasource/blob/58a72d6fc572b2144974ec6b292772f440d362e3/pkg/elasticsearch/elasticsearch.go#L91-L112) | API key and SigV4 (service `es`). Already has an OpenFeature `featureflags` package. | Needs the `auth.apiKey.enabled` role, and `auth.discriminator` moved from `apiKeyAuth` to its selector. |

Zipkin and Jaeger do not set `ForwardHTTPHeaders` today. If `forwardOAuth` starts forwarding the user's token for them, the golden tests list it as an intended difference.

Deferred:

- **Prometheus**: `promlib` is a shared module that other Prometheus data sources import.
- **Tempo**: the same options also build a gRPC client.
- **Infinity**: own transport and auth chain.
- **Graphite**: the code that runs today is part of Grafana itself (`pkg/tsdb/graphite`), and alerting depends on it.
- **Pyroscope**: high blast radius.

The candidates do not exercise OAuth2, Azure or Google auth.

## Alternatives considered

| Alternative | Why not (for now) |
| --- | --- |
| Shared library without the schema: the plugin fills a struct | Simpler, no evaluator. Each plugin still maps its own keys, which is where behaviour diverges. |
| Add more key names to the SDK's `HTTPClientOptions` | Grows a list per plugin and keeps meaning implicit. |
| Generate Go resolvers from the schema at build time | No CEL at run time, but adds a generator and generated code in each plugin. Worth revisiting. |
| Pick the method by inverting `effects` | No evaluator needed, but stored combinations that no option writes would match nothing. |
| Rename stored keys to one convention | Needs data migration and breaks provisioning files. |

## Open questions

1. **Run-time CEL or generated code** for `read` expressions? `cel-go` becomes a dependency of every adopter.
2. **Strict or compatible?** Conflicting flags and a missing user are errors here. The alternative is to copy each plugin's current behaviour and tighten later.
3. **Where is a secret bound to its host**, given the library cannot do it alone?
4. Should identity header filtering be an SDK change rather than middleware here?

## Related

- [`dsconfig/schema.md`](../dsconfig/schema.md): roles, `effects`, expression fields.
- [#86](https://github.com/grafana/dsconfig/pull/86) (closed, not merged): an earlier RFC that named HTTP client derivation as follow-up work.
- [#110](https://github.com/grafana/dsconfig/issues/110): normalised health-check errors.
