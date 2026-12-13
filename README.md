# Request Mock

Build before the backend is ready. A lightweight local mock HTTP server written in Go.

## Architecture

**Runtime:** Go local HTTP mock server.

`cmd/request-mock` handles CLI and listener setup; `internal/mock/config.go` validates bounded JSON/YAML, `handler.go` evaluates ordered routes and renders responses, and `watch.go` reloads validated configuration atomically. No upstream proxy or arbitrary code execution.

## Capabilities

Simulate APIs, status codes, latency, conditional responses and template values during development. Use loopback unless explicitly opting in to a remote bind.

## Get started

```sh
git clone https://github.com/mtcxdev/request-mock.git
cd request-mock
go mod download
go build -o request-mock ./cmd/request-mock
./request-mock init
./request-mock serve mock.yaml --watch
```

## Quick start

Go 1.23 or newer:

```sh
go mod tidy
go build -o request-mock ./cmd/request-mock
./request-mock init
./request-mock validate mock.yaml
./request-mock serve mock.yaml --watch
```

Then request http://127.0.0.1:8080/health. Examples are provided for conditional responses and payment simulations.

## Configuration

```yaml
server:
  host: 127.0.0.1
  port: 8080
  cors: ["http://localhost:3000"]
routes:
  - method: GET
    path: /users/:id
    response:
      status: 200
      body:
        id: "{{params.id}}"
        query: "{{query.search}}"
  - method: POST
    path: /payments
    match:
      json: {scenario: declined}
    response:
      status: 402
      delay: 200ms
      body: {error: declined}
  - method: POST
    path: /payments
    response:
      status: 201
      body: {status: succeeded}
```

Routes are evaluated in declaration order. Place conditional and specific paths before fallback routes. Methods are explicit (HEAD does not automatically inherit GET). Path segments are exact or named :parameters; trailing slash, encoded slash and wildcard patterns are not supported. Match conditions are ANDed: exact single-value headers, exact single-value query parameters, and top-level JSON object fields compared as serialized JSON (numeric lexical representations can differ). Malformed JSON never matches a JSON condition, but may match an unconditional route. No executable match expressions.

Response body is JSON (default null), or use text for plain text. Templates substitute params.NAME and query.NAME in string values only; absent values become empty strings. No expression evaluation, recursive template expansion, header interpolation, shell commands or filesystem access. Responses with status 204, 205 and 304 do not include bodies. Response headers cannot override framing or CORS policy.

## Commands

- request-mock init [file]: create starter YAML; never overwrite existing files.
- request-mock validate mock.yaml: validate configuration.
- request-mock routes mock.yaml [--json]: list routes.
- request-mock serve mock.yaml [--port 3000] [--watch] [--json]: run server. Polling reloads validated configuration every 500ms; invalid edits keep the last valid version. Changes to bind address require restart.
- request-mock --version

Bind is loopback by default. Non-loopback hosts require --allow-remote. This is a development tool, not a production server. No authentication or TLS. CORS is disabled unless origins are configured; preflight supports the documented HTTP methods and Content-Type/Authorization headers. Request logs omit dynamic paths, query strings, headers and bodies to reduce accidental secret exposure. JSON logs go to stderr.

Configuration and request bodies are limited to 1 MiB, generated responses to 2 MiB, routes to 256, delays to 10 seconds. Configuration parsing rejects unknown fields, anchors/aliases and duplicate mapping keys; JSON files additionally use a strict JSON decoder. No remote upstream proxy.

## Development

```sh
go mod tidy
go test -race ./...
go vet ./...
go build ./cmd/request-mock
```

Source implementation on main. Hosted race tests, vet and compilation passed after repairing malformed string literals. Formatting and go.sum generation remain release checks. No binary release yet. CI and a manual cross-platform build check are provided without retained build artifacts.

MIT licensed.

## Support development

This project is MIT licensed. All implemented functionality is available without a donation, paid tier or license check. If it helps you, consider [sponsoring mtcxdev on GitHub](https://github.com/sponsors/mtcxdev) to support maintenance, documentation and future improvements. Sponsorship is entirely optional.
