package wall

import "github.com/modelcontextprotocol/go-sdk/mcp"

// Behavioral hints are independent of authorization. All Wall tools operate
// only on local persisted state; none fetch the external URLs they store.
func readToolHints() *mcp.ToolAnnotations {
	closed := false
	return &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}
}
func additiveToolHints(idempotent bool) *mcp.ToolAnnotations {
	closed, destructive := false, false
	return &mcp.ToolAnnotations{OpenWorldHint: &closed, DestructiveHint: &destructive, IdempotentHint: idempotent}
}
func mutableToolHints(idempotent bool) *mcp.ToolAnnotations {
	closed, destructive := false, true
	return &mcp.ToolAnnotations{OpenWorldHint: &closed, DestructiveHint: &destructive, IdempotentHint: idempotent}
}
