package mcp

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// A tools/call the SDK refuses itself (unknown tool, arguments outside the
// schema) never reaches addTool's span; traceRefusedCalls gives it one, so every
// call has exactly one.

// toolNames are the registered tools (TestRefusedCallsAreOneSpanEach pins the set
// against the server's own list).
var toolNames = map[string]bool{
	"get_transport": true, "get_container_track": true, "get_station": true, "list_subsystems": true,
	"list_equipment_units": true, "request_area_restriction": true, "lift_area_restriction": true,
}

type tracedKey struct{}

// markTraced tells traceRefusedCalls that the tool's handler opened the span.
func markTraced(ctx context.Context) {
	if traced, ok := ctx.Value(tracedKey{}).(*bool); ok {
		*traced = true
	}
}

// refusedToolUnknown labels a call of a tool name the server does not register:
// the caller chooses the name, so it never reaches telemetry.
const refusedToolUnknown = "unknown"

func traceRefusedCalls(known map[string]bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if method != "tools/call" || !ok || params == nil {
				return next(ctx, method, req)
			}
			start, traced := time.Now(), false
			res, err := next(context.WithValue(ctx, tracedKey{}, &traced), method, req)
			if traced {
				return res, err
			}
			name := params.Name
			if !known[name] {
				name = refusedToolUnknown
			}
			_, span := otel.Tracer(tracerName).Start(ctx, "mcp.tool "+name, trace.WithTimestamp(start),
				trace.WithAttributes(attribute.String("gen_ai.operation.name", "execute_tool"),
					attribute.String("gen_ai.tool.name", name)))
			span.SetStatus(codes.Error, "call refused before the tool ran")
			span.End()
			return res, err
		}
	}
}
