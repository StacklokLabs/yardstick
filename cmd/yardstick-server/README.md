

## Prerequisites

- Go 1.24 or later
- [Task](https://taskfile.dev/) for running tasks

## Installation

1. Clone the repository:

   ```bash
   git clone https://github.com/StacklokLabs/yardstick.git
   cd yardstick
   ```

2. Install dependencies:

   ```bash
   task install
   ```

3. Build the server:

   ```bash
   task build
   ```

## Usage

### Command Line Options

```bash
./yardstick [options]
```

**Options:**
- `--transport`: Transport type (`stdio`, `sse`, or `streamable-http`) - default: `stdio`
- `--port`: Port number for HTTP-based transports - default: `8080`
- `--stateless`: Run the `streamable-http` transport in stateless mode - default: `false` (ignored by `stdio` and `sse`)

### Examples

**Stdio Transport:**
```bash
yardstick --transport stdio
```

**SSE Transport:**
```bash
yardstick --transport sse --port 8080
```

**Streamable HTTP Transport:**
```bash
yardstick --transport streamable-http --port 8080
```

### Fault Injection (`BACKEND_MODE`)

The server's behavior is driven entirely by environment variables (no CLI flags), so it works uniformly through `thv run -e`, a Kubernetes `MCPServer` CRD's env section, or a plain pod spec. These apply identically across all three transports.

**Env vars:**
- `BACKEND_MODE`: `echo` (default), `barrier`, `hang`, or `crash` (unknown values are rejected at startup)
- `BARRIER_N`: arrivals required to release a barrier window - default: `2`
- `HANG_AFTER_N`: non-lifecycle call count at which the server hangs - default: `1`
- `CRASH_AFTER_N`: non-lifecycle call count at which the server exits(1) - default: `1`
- `BARRIER_TIMEOUT_SECONDS`: safety timer that releases a barrier window early if it never fills - default: `10`

Only the mode-relevant threshold is validated at startup, but a set-but-unparseable value for any of the above (or for `STATELESS`) fails fast, and lifecycle traffic (`initialize`, `ping`, `server/discover`, `notifications/initialized`) never counts toward `HANG_AFTER_N`/`CRASH_AFTER_N` or joins a barrier window — so the fault fires on the Nth *real* backend call, not during connection setup. The active mode and thresholds are logged at startup, and a barrier release, hang, or crash writes one line to the server's output when it fires, so an injected fault is distinguishable from a real wedge in `docker logs`.

**Modes:**
- `echo` - normal operation, no fault injection; every call passes straight through.
- `barrier` - every call other than `initialize`/`ping` blocks until `BARRIER_N` concurrent calls have arrived (or the safety timeout fires), useful for testing concurrent-request handling. `BARRIER_N=1` degenerates to a passthrough (every window is complete on arrival).
- `hang` - the `HANG_AFTER_N`-th non-initialize/non-ping call blocks until the client gives up, simulating a wedged backend.
- `crash` - the `CRASH_AFTER_N`-th non-initialize/non-ping call terminates the process immediately, simulating a backend crash.

### Running with Docker

**Stdio Transport (default):**
```bash
docker run -it ghcr.io/stackloklabs/yardstick/server
```

**SSE Transport:**
```bash
docker run -p 8080:8080 -e MCP_TRANSPORT=sse -e PORT=8080 ghcr.io/stackloklabs/yardstick/server
```

**Streamable HTTP Transport:**
```bash
docker run -p 8080:8080 -e MCP_TRANSPORT=streamable-http -e PORT=8080 ghcr.io/stackloklabs/yardstick/server
```

**Streamable HTTP Transport (stateless):**
```bash
docker run -p 8080:8080 -e MCP_TRANSPORT=streamable-http -e PORT=8080 -e STATELESS=true ghcr.io/stackloklabs/yardstick/server
```

## Tools

### `echo` Tool

A deterministic echo tool for basic testing and validation. This tool also supports metadata echoing for testing metadata propagation through MCP implementations.

**Input Schema:**
```json
{
  "type": "object",
  "properties": {
    "input": {
      "type": "string",
      "description": "Alphanumeric string to echo back",
      "pattern": "^[a-zA-Z0-9]+$"
    },
    "delay": {
      "type": "string",
      "description": "Optional response delay using Go duration syntax, from 0s to 5m"
    }
  },
  "required": ["input"]
}
```

The optional `delay` field makes the server wait after validating the input and before returning the echo response.
All three transports (`stdio`, `sse`, and `streamable-http`) support delays from `0s` through **`5m`**, inclusive.
Use Go durations such as `250ms` or `2s`. Omit the field or use `0s` for no delay.
Negative, malformed, or longer delays return a tool error. Cancelling the request stops the wait.

Set client and proxy timeouts longer than the requested delay. For example, `yardstick-client` defaults to a
30-second timeout. Use `--timeout 6m` to allow a full `5m` delay plus time to connect and receive the response.

**Example Request with a response delay:**
```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "tools/call",
  "params": {
    "name": "echo",
    "arguments": {
      "input": "test123",
      "delay": "2s"
    }
  }
}
```

**Output (StructuredContent):**
```json
{
  "output": "input_string"
}
```

**Metadata Support:**
The `echo` tool accepts and echoes back the optional `_meta` field from tool call requests. Any metadata provided in the request's `_meta` field will be returned in the response's `_meta` field, enabling validation that:
- MCP clients correctly pass metadata in tool calls
- Servers properly return metadata in responses
- Proxies and routers preserve metadata throughout the request/response lifecycle
- Metadata can be used for request tracking, debugging, and observability

When metadata is present, it is also logged to the server's output for debugging purposes.

**Example Request with Metadata:**
```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "tools/call",
  "params": {
    "name": "echo",
    "arguments": {
      "input": "test123"
    },
    "_meta": {
      "progressToken": "task123",
      "requestId": "req-456",
      "clientInfo": "test-client-v1"
    }
  }
}
```

**Example Response with Metadata:**
```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "{\"output\":\"test123\"}"
      }
    ],
    "_meta": {
      "progressToken": "task123",
      "requestId": "req-456",
      "clientInfo": "test-client-v1"
    }
  }
}
```

## Metadata Field Support

The `echo` tool supports the optional `_meta` field as specified in the [MCP specification (2025-11-25)](https://modelcontextprotocol.io). The `_meta` field allows clients and servers to attach additional metadata to their interactions without exposing it to the LLM.

**Common use cases:**
- **Request tracking**: Using `progressToken` for progress notifications
- **Client context**: Passing client version, user information, or session data
- **Debugging**: Including trace IDs, debug levels, or diagnostic information
- **Testing**: Validating metadata propagation through complex MCP architectures

**Standard Fields:**
While the `_meta` field accepts any key-value pairs, the MCP specification defines some standard fields:
- `progressToken`: An opaque token for associating progress notifications with requests

## Development

### Running tests

```bash
task test
```

### Formatting code

```bash
task fmt
```

### Linting code

```bash
task lint
```

### Updating dependencies

```bash
task deps
```

## Performance Testing Use Case

This server is specifically designed for performance testing MCP implementations. The deterministic nature of the echo tool ensures that:

1. **No Response Caching**: Each request with a unique input produces a unique response
2. **Predictable Behavior**: Response time and content are consistent for the same input
3. **Load Testing**: Can handle thousands of concurrent requests with unique inputs
4. **Transport Comparison**: Allows testing performance across different transport types

Example performance test inputs:
- `test1`, `test2`, `test3`, ... for sequential testing
- `load001`, `load002`, `load003`, ... for load testing  
- `perf${timestamp}` for timestamp-based uniqueness

## Transport Details

### Stdio Transport
- Uses standard input/output for communication
- Ideal for subprocess-based MCP clients
- JSON-RPC messages via stdin/stdout

### SSE Transport  
- Server-Sent Events over HTTP
- Primary endpoint: `/sse` for establishing SSE connections (GET requests)
- Message handling: Same `/sse` endpoint with session ID query parameter for POST requests
- The SSE handler automatically creates session-specific endpoints for bidirectional communication
- Supports CORS for web clients
- Real-time streaming capabilities

**SSE Transport Flow:**
1. Client sends GET request to `/sse` to establish SSE connection
2. Server responds with SSE stream and sends an `endpoint` event with session-specific URL
3. Client sends messages via POST requests to the session endpoint (e.g., `/sse?sessionid=abc123`)
4. Server streams responses back via the SSE connection

### Streamable HTTP Transport
- HTTP POST requests to `/mcp` endpoint
- JSON-RPC over HTTP
- Supports CORS
- Request/response pattern
- Optional `--stateless` mode (see Command Line Options above)

## Error Handling

The server validates input and returns appropriate errors for:
- Non-alphanumeric characters in input
- Malformed JSON requests
- Invalid tool parameters
- Transport-specific errors
