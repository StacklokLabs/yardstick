package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeResponseDelayTimer struct {
	ch      chan time.Time
	stopped bool
}

func (t *fakeResponseDelayTimer) Chan() <-chan time.Time {
	return t.ch
}

func (t *fakeResponseDelayTimer) Stop() bool {
	t.stopped = true
	return true
}

func TestParseResponseDelay(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		want      time.Duration
		wantError bool
	}{
		{name: "omitted", want: 0},
		{name: "zero", raw: "0s", want: 0},
		{name: "milliseconds", raw: "250ms", want: 250 * time.Millisecond},
		{name: "seconds", raw: "2s", want: 2 * time.Second},
		{name: "maximum", raw: "5m", want: maxResponseDelay},
		{name: "malformed", raw: "later", wantError: true},
		{name: "negative", raw: "-1s", wantError: true},
		{name: "too large", raw: "5m1s", wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseResponseDelay(tt.raw)
			if tt.wantError {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestWaitForResponseDelay_ZeroDoesNotCreateTimer(t *testing.T) {
	err := waitForResponseDelay(context.Background(), 0, func(time.Duration) responseDelayTimer {
		t.Fatal("zero delay must not create a timer")
		return nil
	})

	assert.NoError(t, err)
}

func TestWaitForResponseDelay_TimerAndCancellation(t *testing.T) {
	t.Run("timer fires", func(t *testing.T) {
		timer := &fakeResponseDelayTimer{ch: make(chan time.Time, 1)}
		created := make(chan time.Duration, 1)
		newTimer := func(delay time.Duration) responseDelayTimer {
			created <- delay
			return timer
		}

		done := make(chan error, 1)
		go func() {
			done <- waitForResponseDelay(context.Background(), 250*time.Millisecond, newTimer)
		}()

		select {
		case delay := <-created:
			assert.Equal(t, 250*time.Millisecond, delay)
		case <-time.After(time.Second):
			t.Fatal("timer was not created")
		}
		timer.ch <- time.Now()
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(time.Second):
			t.Fatal("response delay did not finish after the timer fired")
		}
		assert.True(t, timer.stopped)
	})

	t.Run("context cancellation wins", func(t *testing.T) {
		timer := &fakeResponseDelayTimer{ch: make(chan time.Time, 1)}
		created := make(chan struct{}, 1)
		newTimer := func(time.Duration) responseDelayTimer {
			created <- struct{}{}
			return timer
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		done := make(chan error, 1)
		go func() {
			done <- waitForResponseDelay(ctx, time.Second, newTimer)
		}()

		select {
		case <-created:
		case <-time.After(time.Second):
			t.Fatal("timer was not created")
		}
		cancel()
		select {
		case err := <-done:
			assert.ErrorIs(t, err, context.Canceled)
		case <-time.After(time.Second):
			t.Fatal("response delay did not stop after context cancellation")
		}
		assert.True(t, timer.stopped)
	})
}

func TestEchoHandlerWithTimer_DelaysResponse(t *testing.T) {
	timer := &fakeResponseDelayTimer{ch: make(chan time.Time, 1)}
	created := make(chan time.Duration, 1)
	newTimer := func(delay time.Duration) responseDelayTimer {
		created <- delay
		return timer
	}

	done := make(chan struct {
		result   *mcp.CallToolResult
		response EchoResponse
		err      error
	}, 1)
	go func() {
		result, response, err := echoHandlerWithTimer(
			context.Background(),
			&mcp.CallToolRequest{},
			EchoRequest{Input: "test123", Delay: "2s"},
			newTimer,
		)
		done <- struct {
			result   *mcp.CallToolResult
			response EchoResponse
			err      error
		}{result, response, err}
	}()

	select {
	case delay := <-created:
		assert.Equal(t, 2*time.Second, delay)
	case <-time.After(time.Second):
		t.Fatal("timer was not created")
	}
	select {
	case <-done:
		t.Fatal("handler returned before the response delay timer fired")
	default:
	}

	timer.ch <- time.Now()
	var got struct {
		result   *mcp.CallToolResult
		response EchoResponse
		err      error
	}
	select {
	case got = <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after the timer fired")
	}
	assert.NoError(t, got.err)
	assert.Nil(t, got.result)
	assert.Equal(t, "test123", got.response.Output)
	assert.True(t, timer.stopped)
}

func TestEchoHandlerWithTimer_ValidatesBeforeWaiting(t *testing.T) {
	for name, params := range map[string]EchoRequest{
		"invalid delay": {Input: "test123", Delay: "not-a-duration"},
		"invalid input": {Input: "test!", Delay: "5m"},
	} {
		t.Run(name, func(t *testing.T) {
			newTimer := func(time.Duration) responseDelayTimer {
				t.Fatal("invalid requests must not create a delay timer")
				return nil
			}
			result, response, err := echoHandlerWithTimer(t.Context(), &mcp.CallToolRequest{}, params, newTimer)
			require.NoError(t, err)
			require.NotNil(t, result)
			assert.True(t, result.IsError)
			assert.Empty(t, response.Output)
		})
	}
}

func TestEchoDelayExceedsHTTPWriteTimeout(t *testing.T) {
	const delay = 300 * time.Millisecond
	for _, name := range []string{"sse", "streamable-http"} {
		t.Run(name, func(t *testing.T) {
			server := mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "1"}, nil)
			mcp.AddTool(server, &mcp.Tool{Name: "echo"}, echoHandler)
			getServer := func(*http.Request) *mcp.Server { return server }

			startServer := func(handler http.Handler) string {
				srv := httptest.NewUnstartedServer(wrapMCPHandler(handler))
				srv.Config.WriteTimeout = 100 * time.Millisecond
				srv.Start()
				t.Cleanup(srv.Close)
				return srv.URL
			}

			var transport mcp.Transport
			if name == "sse" {
				url := startServer(mcp.NewSSEHandler(getServer, nil))
				transport = &mcp.SSEClientTransport{Endpoint: url}
			} else {
				url := startServer(mcp.NewStreamableHTTPHandler(getServer, nil))
				transport = &mcp.StreamableClientTransport{Endpoint: url, MaxRetries: -1}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
			session, err := client.Connect(ctx, transport, nil)
			require.NoError(t, err)
			defer session.Close()

			start := time.Now()
			result, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      "echo",
				Arguments: EchoRequest{Input: "abc", Delay: delay.String()},
			})
			require.NoError(t, err)
			assert.GreaterOrEqual(t, time.Since(start), delay)
			assert.False(t, result.IsError)
			assert.Equal(t, map[string]any{"output": "abc"}, result.StructuredContent)
		})
	}
}
