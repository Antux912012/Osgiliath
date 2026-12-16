// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package agentic

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
)

const (
	mcpProtocolVersion = "2024-11-05"
	mcpServerName      = "osgiliath-mcp"
	mcpServerVersion   = "4.0.0"
)

// ToolHandler executes an MCP tool call with raw JSON arguments.
type ToolHandler func(ctx context.Context, args json.RawMessage) (any, error)

// ToolDefinition describes an MCP tool exposed to AI clients.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// MCPRequest represents an incoming JSON-RPC 2.0 request.
type MCPRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// MCPResponse represents an outgoing JSON-RPC 2.0 response.
type MCPResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *MCPError `json:"error,omitempty"`
}

// MCPError represents a JSON-RPC 2.0 error object.
type MCPError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// MCPServer routes JSON-RPC 2.0 requests to registered tools.
type MCPServer struct {
	mu       sync.RWMutex
	tools    []ToolDefinition
	handlers map[string]ToolHandler
	breaker  *CircuitBreaker
}

// NewMCPServer creates an MCP server with default Osgiliath tool schemas.
func NewMCPServer(breaker *CircuitBreaker) *MCPServer {
	s := &MCPServer{
		handlers: make(map[string]ToolHandler),
		breaker:  breaker,
		tools:    defaultToolDefinitions(),
	}
	return s
}

func defaultToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "cases_list",
			Description: "List tenant cases or patient intakes with minimum-necessary RBAC.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tenant_id": map[string]any{"type": "string"},
					"status":    map[string]any{"type": "string"},
					"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
				"required": []string{"tenant_id"},
			},
		},
		{
			Name:        "calendar_free_busy",
			Description: "Check free and busy slots across CRM, Outlook, Google, and CalDAV.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tenant_id":   map[string]any{"type": "string"},
					"resource_id": map[string]any{"type": "string"},
					"start_iso":   map[string]any{"type": "string"},
					"end_iso":     map[string]any{"type": "string"},
				},
				"required": []string{"tenant_id", "start_iso", "end_iso"},
			},
		},
		{
			Name:        "calendar_book_appointment",
			Description: "Book an appointment using a distributed lock to prevent double-booking.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tenant_id":       map[string]any{"type": "string"},
					"resource_id":     map[string]any{"type": "string"},
					"subject_id":      map[string]any{"type": "string"},
					"start_iso":       map[string]any{"type": "string"},
					"end_iso":         map[string]any{"type": "string"},
					"idempotency_key": map[string]any{"type": "string"},
				},
				"required": []string{"tenant_id", "resource_id", "start_iso", "end_iso", "idempotency_key"},
			},
		},
		{
			Name:        "rag_search",
			Description: "Search hybrid vector and BM25 knowledge base with verified citations.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tenant_id": map[string]any{"type": "string"},
					"query":     map[string]any{"type": "string"},
				},
				"required": []string{"tenant_id", "query"},
			},
		},
	}
}

// RegisterTool binds an execution handler to a named MCP tool.
func (s *MCPServer) RegisterTool(name string, handler ToolHandler) error {
	if name == "" || handler == nil {
		return errors.New("Tool name and handler are required.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[name] = handler
	return nil
}

// HandleRequest processes a single JSON-RPC 2.0 payload and returns the response bytes.
func (s *MCPServer) HandleRequest(ctx context.Context, payload []byte) []byte {
	var req MCPRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return marshalMCPResponse(MCPResponse{
			JSONRPC: "2.0",
			Error:   &MCPError{Code: -32700, Message: "Invalid JSON payload."},
		})
	}
	if req.JSONRPC != "2.0" {
		return marshalMCPResponse(MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &MCPError{Code: -32600, Message: "JSON-RPC version must be 2.0."},
		})
	}

	switch req.Method {
	case "initialize":
		return marshalMCPResponse(MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"serverInfo": map[string]string{
					"name":    mcpServerName,
					"version": mcpServerVersion,
				},
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
			},
		})
	case "tools/list":
		s.mu.RLock()
		toolsCopy := make([]ToolDefinition, len(s.tools))
		copy(toolsCopy, s.tools)
		s.mu.RUnlock()
		return marshalMCPResponse(MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": toolsCopy},
		})
	case "tools/call":
		return s.handleToolCall(ctx, req)
	default:
		return marshalMCPResponse(MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &MCPError{Code: -32601, Message: fmt.Sprintf("Method %s is not supported.", req.Method)},
		})
	}
}

func (s *MCPServer) handleToolCall(ctx context.Context, req MCPRequest) []byte {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		SessionID string          `json:"session_id,omitempty"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
		return marshalMCPResponse(MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &MCPError{Code: -32602, Message: "Tool call requires a valid name."},
		})
	}

	if s.breaker != nil {
		session := params.SessionID
		if session == "" {
			session = "default"
		}
		if err := s.breaker.Record(session, params.Name); err != nil {
			return marshalMCPResponse(MCPResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &MCPError{Code: -32001, Message: err.Error()},
			})
		}
	}

	s.mu.RLock()
	handler, ok := s.handlers[params.Name]
	s.mu.RUnlock()
	if !ok {
		return marshalMCPResponse(MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &MCPError{Code: -32601, Message: fmt.Sprintf("Tool %s is not registered.", params.Name)},
		})
	}

	res, err := handler(ctx, params.Arguments)
	if err != nil {
		return marshalMCPResponse(MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &MCPError{Code: -32000, Message: err.Error()},
		})
	}

	textBytes, _ := json.Marshal(res)
	return marshalMCPResponse(MCPResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": string(textBytes)},
			},
		},
	})
}

// ServeMCP reads newline-delimited JSON-RPC requests from r and writes responses to w.
func (s *MCPServer) ServeMCP(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	// Bound scanner buffer to 1 MiB to protect 8 GB RAM systems.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		resp := s.HandleRequest(ctx, line)
		if _, err := w.Write(append(resp, '\n')); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// HTTPHandler exposes the MCP server over HTTP POST.
func (s *MCPServer) HTTPHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Use POST for MCP requests.", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1024*1024))
		if err != nil {
			http.Error(w, "Cannot read request body.", http.StatusBadRequest)
			return
		}
		resp := s.HandleRequest(r.Context(), body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(resp)
	}
}

func marshalMCPResponse(resp MCPResponse) []byte {
	b, _ := json.Marshal(resp)
	return b
}
