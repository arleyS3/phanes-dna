package mcp

import (
	"context"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/mark3labs/mcp-go/mcp"
)

// The MCP server is the entire product surface: if it cannot start, nothing
// works. This was found by dogfooding — `phanes-dna serve` panicked immediately
// with "Resource capabilities not enabled", because a resource was registered on
// a server built without resource capabilities. Nothing exercised startup, so
// 54% line coverage on this package said nothing about it.
func TestBuildServerRegistersToolsAndResourcesWithoutPanicking(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("open in-memory store: %v", err)
	}
	defer st.Close()

	// A panic here is the failure mode being guarded: AddResource panics when
	// the server was not built with resource capabilities.
	srv := buildServer(st, 1, ServerOptions{})
	if srv == nil {
		t.Fatal("buildServer returned nil")
	}
}

// Startup must not depend on optional configuration being present.
func TestBuildServerToleratesZeroOptions(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("open in-memory store: %v", err)
	}
	defer st.Close()

	cases := []struct {
		name    string
		options ServerOptions
	}{
		{name: "empty options", options: ServerOptions{}},
		{name: "negative timeout", options: ServerOptions{Timeout: -1}},
		{name: "zero rate limit", options: ServerOptions{RateLimitPerMinute: 0}},
		{name: "negative context budget", options: ServerOptions{ContextBudget: -5}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if srv := buildServer(st, 1, tc.options); srv == nil {
				t.Fatal("buildServer returned nil")
			}
		})
	}
}

// The telepathy resource handler must be callable without a panic even when no
// bundle has been pre-warmed yet, which is the state right after startup.
func TestTelepathyResourceHandlerOnColdStore(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("open in-memory store: %v", err)
	}
	defer st.Close()

	handlers := NewDNAHandlersWithOptions(st, 1, HandlerOptions{})

	// Either a result or an error is acceptable; a panic is not.
	if _, err := handlers.HandleReadTelepathyContext(context.Background(), mcp.ReadResourceRequest{}); err != nil {
		t.Logf("cold read returned an error, which is acceptable: %v", err)
	}
}
