package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	protocol "github.com/mark3labs/mcp-go/mcp"
)

func TestInstrumentTool_EnforcesRateLimit(t *testing.T) {
	limiter := &rateLimiter{limit: 1}
	handler := instrumentTool("test", func(context.Context, protocol.CallToolRequest) (*protocol.CallToolResult, error) {
		return protocol.NewToolResultText("ok"), nil
	}, limiter, time.Second)
	if result, err := handler(context.Background(), protocol.CallToolRequest{}); err != nil || result.IsError {
		t.Fatalf("first call should succeed: %#v %v", result, err)
	}
	result, err := handler(context.Background(), protocol.CallToolRequest{})
	if err != nil || !result.IsError || !strings.Contains(getResultText(result), "rate limit") {
		t.Fatalf("second call should be rate limited: %#v %v", result, err)
	}
}

func TestInstrumentTool_EnforcesTimeout(t *testing.T) {
	limiter := &rateLimiter{limit: 1}
	handler := instrumentTool("slow", func(ctx context.Context, _ protocol.CallToolRequest) (*protocol.CallToolResult, error) {
		<-ctx.Done()
		return protocol.NewToolResultText("late"), nil
	}, limiter, 5*time.Millisecond)
	result, err := handler(context.Background(), protocol.CallToolRequest{})
	if err != nil || !result.IsError || !strings.Contains(getResultText(result), "timed out") {
		t.Fatalf("expected timeout result: %#v %v", result, err)
	}
}
