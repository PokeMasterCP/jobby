package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const mcpLatestProtocolVersion = "2025-03-26"

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

func registerMCPRoutes(mux *http.ServeMux, store *appStore) {
	mux.HandleFunc("POST /mcp", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, jsonRPCResponse{
				JSONRPC: "2.0",
				Error:   &jsonRPCError{Code: -32700, Message: "Unable to read request body."},
			})
			return
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			writeJSON(w, http.StatusBadRequest, jsonRPCResponse{
				JSONRPC: "2.0",
				Error:   &jsonRPCError{Code: -32700, Message: "Empty JSON-RPC body."},
			})
			return
		}

		if trimmed[0] == '[' {
			var reqs []jsonRPCRequest
			if err := json.Unmarshal(trimmed, &reqs); err != nil || len(reqs) == 0 {
				writeJSON(w, http.StatusBadRequest, jsonRPCResponse{
					JSONRPC: "2.0",
					Error:   &jsonRPCError{Code: -32700, Message: "Invalid JSON-RPC batch."},
				})
				return
			}
			responses := make([]jsonRPCResponse, 0, len(reqs))
			for _, req := range reqs {
				if resp, hasResp := handleMCPRequest(r.Context(), store, req); hasResp {
					responses = append(responses, resp)
				}
			}
			if len(responses) == 0 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			writeJSON(w, http.StatusOK, responses)
			return
		}

		var req jsonRPCRequest
		if err := json.Unmarshal(trimmed, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, jsonRPCResponse{
				JSONRPC: "2.0",
				Error:   &jsonRPCError{Code: -32700, Message: "Parse error: invalid JSON."},
			})
			return
		}

		resp, hasResp := handleMCPRequest(r.Context(), store, req)
		if !hasResp {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("GET /mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "POST, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error":     "Send JSON-RPC 2.0 MCP requests via POST /mcp.",
			"transport": "streamable-http",
			"endpoint":  "/mcp",
		})
	})

	mux.HandleFunc("DELETE /mcp", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func isNotification(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func handleMCPRequest(ctx context.Context, store *appStore, req jsonRPCRequest) (jsonRPCResponse, bool) {
	if req.JSONRPC != "2.0" || req.Method == "" {
		if isNotification(req.ID) {
			return jsonRPCResponse{}, false
		}
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32600, Message: "Invalid JSON-RPC 2.0 request."},
		}, true
	}

	if strings.HasPrefix(req.Method, "notifications/") {
		return jsonRPCResponse{}, false
	}

	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := mcpLatestProtocolVersion
		if params.ProtocolVersion == "2024-11-05" || params.ProtocolVersion == "2025-03-26" || params.ProtocolVersion == "2025-06-18" {
			version = params.ProtocolVersion
		}
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": version,
				"capabilities": map[string]any{
					"tools":     map[string]any{"listChanged": false},
					"resources": map[string]any{"subscribe": false, "listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    "jobby",
					"version": "1.0.0",
				},
				"instructions": "Jobby is a private personal job application tracker. Use list_applications and get_summary to inspect open roles, and submit_application / update_application / update_application_status to manage roles. Valid statuses: applied, in_contact (Interviewing), offer, rejected_after_contact (Rejected), rejected_no_contact (No response), withdrawn. Valid work_location: remote, local.",
			},
		}, true

	case "ping":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}, true

	case "tools/list":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": mcpToolsList()},
		}, true

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonRPCError{Code: -32602, Message: "Invalid tools/call parameters."},
			}, true
		}
		result, rpcErr := executeMCPTool(ctx, store, params.Name, params.Arguments)
		if rpcErr != nil {
			return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}, true
		}
		return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, true

	case "resources/list":
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"resources": mcpResourcesList()},
		}, true

	case "resources/read":
		var params struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.URI == "" {
			return jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonRPCError{Code: -32602, Message: "Missing resource URI."},
			}, true
		}
		content, rpcErr := readMCPResource(ctx, store, params.URI)
		if rpcErr != nil {
			return jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}, true
		}
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"contents": []map[string]any{
					{
						"uri":      params.URI,
						"mimeType": "application/json",
						"text":     content,
					},
				},
			},
		}, true

	default:
		if isNotification(req.ID) {
			return jsonRPCResponse{}, false
		}
		return jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)},
		}, true
	}
}

func mcpToolSuccess(payload any) map[string]any {
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		encoded = []byte("{}")
	}
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": string(encoded)},
		},
		"isError": false,
	}
}

func mcpToolError(message string) map[string]any {
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": message},
		},
		"isError": true,
	}
}

func mcpStatusSchema() map[string]any {
	return map[string]any{
		"type":        "string",
		"enum":        []string{"applied", "in_contact", "offer", "rejected_after_contact", "rejected_no_contact", "withdrawn"},
		"description": "Application status: applied, in_contact (Interviewing), offer, rejected_after_contact (Rejected), rejected_no_contact (No response), withdrawn.",
	}
}

func mcpToolsList() []mcpTool {
	return []mcpTool{
		{
			Name:        "get_summary",
			Description: "Get pipeline summary counts (open, applied, interviewing, offers, closed), due portal checks, recent velocity, response rate, median open salary, and workspace settings.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "list_applications",
			Description: "Query job applications with optional filters for status, open/due/quiet state, work location, organization, salary floor, text search, sort order, and limit.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"status": map[string]any{
						"type":        "string",
						"enum":        []string{"open", "closed", "applied", "in_contact", "offer", "rejected_after_contact", "rejected_no_contact", "withdrawn"},
						"description": "Filter by stage group ('open' or 'closed') or a single status.",
					},
					"open_only": map[string]any{
						"type":        "boolean",
						"description": "When true, return only open applications (applied, in_contact, offer).",
					},
					"due_only": map[string]any{
						"type":        "boolean",
						"description": "When true, return only open applications currently due for a portal check.",
					},
					"quiet_only": map[string]any{
						"type":        "boolean",
						"description": "When true, return only Applied roles past the quiet close-out threshold.",
					},
					"work_location": map[string]any{
						"type": "string",
						"enum": []string{"remote", "local"},
					},
					"income": map[string]any{
						"type":        "string",
						"enum":        []string{"listed", "75000", "100000", "125000", "150000"},
						"description": "Filter for listed salaries or minimum max-salary threshold.",
					},
					"organization_id": map[string]any{
						"type":        "integer",
						"description": "Filter by exact organization ID.",
					},
					"organization_name": map[string]any{
						"type":        "string",
						"description": "Case-insensitive substring match against organization name.",
					},
					"q": map[string]any{
						"type":        "string",
						"description": "Search words matched across organization name, role title, ATS status, and notes.",
					},
					"sort": map[string]any{
						"type":        "string",
						"enum":        []string{"newest", "applied", "salary", "checked"},
						"description": "Sort order (default newest).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Optional max number of applications to return.",
					},
				},
			},
		},
		{
			Name:        "get_application",
			Description: "Get full details for a single job application by ID, including its complete status history.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "integer", "description": "Application ID."},
				},
			},
		},
		{
			Name:        "submit_application",
			Description: "Submit a new job application to Jobby. Automatically creates or reuses the organization by name (case-insensitive) and records initial status history.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"organization_name", "role_title", "work_location"},
				"properties": map[string]any{
					"organization_name": map[string]any{"type": "string", "description": "Company or organization name."},
					"role_title":        map[string]any{"type": "string", "description": "Job role title."},
					"work_location":     map[string]any{"type": "string", "enum": []string{"remote", "local"}, "description": "Work arrangement: remote or local."},
					"status":            mcpStatusSchema(),
					"ats_status":        map[string]any{"type": "string", "description": "Optional internal status text shown in the company's ATS portal (up to 100 characters)."},
					"posting_url":       map[string]any{"type": "string", "description": "Optional full http:// or https:// job posting URL."},
					"careers_url":       map[string]any{"type": "string", "description": "Optional full http:// or https:// organization career portal URL."},
					"salary_min":        map[string]any{"type": "integer", "description": "Optional minimum annual salary in whole USD (supply together with salary_max)."},
					"salary_max":        map[string]any{"type": "integer", "description": "Optional maximum annual salary in whole USD (>= salary_min)."},
					"applied_at":        map[string]any{"type": "string", "description": "Optional application date in YYYY-MM-DD format."},
					"notes":             map[string]any{"type": "string", "description": "Optional free-form notes (recruiter info, referrals, role summary, etc.)."},
				},
			},
		},
		{
			Name:        "update_application",
			Description: "Partially update fields on an existing application. Only supplied fields are changed; pass null or empty string for optional fields to clear them.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id":                map[string]any{"type": "integer", "description": "Application ID."},
					"organization_name": map[string]any{"type": "string"},
					"role_title":        map[string]any{"type": "string"},
					"status":            mcpStatusSchema(),
					"ats_status":        map[string]any{"type": []string{"string", "null"}, "description": "Internal status text shown in the company's ATS portal (up to 100 characters), or null/empty to clear."},
					"work_location":     map[string]any{"type": "string", "enum": []string{"remote", "local"}},
					"posting_url":       map[string]any{"type": []string{"string", "null"}},
					"careers_url":       map[string]any{"type": []string{"string", "null"}},
					"salary_min":        map[string]any{"type": []string{"integer", "null"}},
					"salary_max":        map[string]any{"type": []string{"integer", "null"}},
					"applied_at":        map[string]any{"type": []string{"string", "null"}, "description": "Date in YYYY-MM-DD format or null to clear."},
					"notes":             map[string]any{"type": []string{"string", "null"}},
				},
			},
		},
		{
			Name:        "update_application_status",
			Description: "Move an application to a new status and record the transition in its timeline.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id", "status"},
				"properties": map[string]any{
					"id":     map[string]any{"type": "integer", "description": "Application ID."},
					"status": mcpStatusSchema(),
				},
			},
		},
		{
			Name:        "mark_application_checked",
			Description: "Record that an application's career portal was checked right now.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "integer", "description": "Application ID."},
				},
			},
		},
		{
			Name:        "delete_application",
			Description: "Permanently delete a job application by ID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "integer", "description": "Application ID."},
				},
			},
		},
		{
			Name:        "list_organizations",
			Description: "List organizations with their career portal URLs and total/open application counts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"open_only":      map[string]any{"type": "boolean", "description": "Only return organizations with at least one open application."},
					"missing_portal": map[string]any{"type": "boolean", "description": "Only return organizations with open applications but no saved careers_url."},
					"q":              map[string]any{"type": "string", "description": "Case-insensitive organization name search."},
				},
			},
		},
		{
			Name:        "update_organization",
			Description: "Update an organization's name and/or career portal URL.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id":          map[string]any{"type": "integer", "description": "Organization ID."},
					"name":        map[string]any{"type": "string", "description": "Updated organization name."},
					"careers_url": map[string]any{"type": []string{"string", "null"}, "description": "Career portal http(s) URL, or null/empty to clear."},
				},
			},
		},
	}
}

func executeMCPTool(ctx context.Context, store *appStore, name string, rawArgs json.RawMessage) (map[string]any, *jsonRPCError) {
	if len(bytes.TrimSpace(rawArgs)) == 0 {
		rawArgs = []byte("{}")
	}

	switch name {
	case "get_summary":
		summary, err := store.getSummaryAPI(ctx)
		if err != nil {
			return mcpToolError(err.Error()), nil
		}
		return mcpToolSuccess(summary), nil

	case "list_applications":
		var args struct {
			Status           string `json:"status"`
			OpenOnly         bool   `json:"open_only"`
			DueOnly          bool   `json:"due_only"`
			QuietOnly        bool   `json:"quiet_only"`
			WorkLocation     string `json:"work_location"`
			Income           string `json:"income"`
			OrganizationID   int64  `json:"organization_id"`
			OrganizationName string `json:"organization_name"`
			Query            string `json:"q"`
			Sort             string `json:"sort"`
			Limit            int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpToolError("Invalid arguments for list_applications."), nil
		}
		if args.Sort == "newest" {
			args.Sort = ""
		}
		apps, err := store.listApplicationsAPI(ctx, applicationQuery{
			Status:           args.Status,
			OpenOnly:         args.OpenOnly,
			DueOnly:          args.DueOnly,
			QuietOnly:        args.QuietOnly,
			WorkLocation:     args.WorkLocation,
			Income:           args.Income,
			OrganizationID:   args.OrganizationID,
			OrganizationName: args.OrganizationName,
			Query:            args.Query,
			Sort:             args.Sort,
			Limit:            args.Limit,
		})
		if err != nil {
			return mcpToolError(err.Error()), nil
		}
		return mcpToolSuccess(map[string]any{"count": len(apps), "applications": apps}), nil

	case "get_application":
		var args struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.ID < 1 {
			return mcpToolError("Provide a valid positive application id."), nil
		}
		app, err := store.getApplicationAPI(ctx, args.ID)
		if err != nil {
			return mcpToolError(formatMCPError(err)), nil
		}
		return mcpToolSuccess(app), nil

	case "submit_application":
		var req applicationCreateRequest
		if err := json.Unmarshal(rawArgs, &req); err != nil {
			return mcpToolError("Invalid arguments for submit_application."), nil
		}
		app, err := store.createApplication(ctx, req)
		if err != nil {
			return mcpToolError(formatMCPError(err)), nil
		}
		return mcpToolSuccess(app), nil

	case "update_application":
		var idHolder struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &idHolder); err != nil || idHolder.ID < 1 {
			return mcpToolError("Provide a valid positive application id."), nil
		}
		var patch applicationPatchRequest
		if err := json.Unmarshal(rawArgs, &patch); err != nil {
			return mcpToolError("Invalid arguments for update_application."), nil
		}
		app, err := store.patchApplication(ctx, idHolder.ID, patch)
		if err != nil {
			return mcpToolError(formatMCPError(err)), nil
		}
		return mcpToolSuccess(app), nil

	case "update_application_status":
		var args struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.ID < 1 {
			return mcpToolError("Provide a valid positive application id and status."), nil
		}
		app, err := store.updateApplicationStatus(ctx, args.ID, args.Status)
		if err != nil {
			return mcpToolError(formatMCPError(err)), nil
		}
		return mcpToolSuccess(app), nil

	case "mark_application_checked":
		var args struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.ID < 1 {
			return mcpToolError("Provide a valid positive application id."), nil
		}
		app, err := store.markApplicationChecked(ctx, args.ID)
		if err != nil {
			return mcpToolError(formatMCPError(err)), nil
		}
		return mcpToolSuccess(app), nil

	case "delete_application":
		var args struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.ID < 1 {
			return mcpToolError("Provide a valid positive application id."), nil
		}
		if err := store.deleteApplication(ctx, args.ID); err != nil {
			return mcpToolError(formatMCPError(err)), nil
		}
		return mcpToolSuccess(map[string]any{"deleted": true, "id": args.ID}), nil

	case "list_organizations":
		var args struct {
			OpenOnly      bool   `json:"open_only"`
			MissingPortal bool   `json:"missing_portal"`
			Query         string `json:"q"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpToolError("Invalid arguments for list_organizations."), nil
		}
		orgs, err := store.listOrganizationsAPI(ctx, args.OpenOnly, args.MissingPortal, args.Query)
		if err != nil {
			return mcpToolError(err.Error()), nil
		}
		return mcpToolSuccess(map[string]any{"count": len(orgs), "organizations": orgs}), nil

	case "update_organization":
		var idHolder struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &idHolder); err != nil || idHolder.ID < 1 {
			return mcpToolError("Provide a valid positive organization id."), nil
		}
		var patch organizationPatchRequest
		if err := json.Unmarshal(rawArgs, &patch); err != nil {
			return mcpToolError("Invalid arguments for update_organization."), nil
		}
		org, err := store.patchOrganization(ctx, idHolder.ID, patch)
		if err != nil {
			return mcpToolError(formatMCPError(err)), nil
		}
		return mcpToolSuccess(org), nil

	default:
		return nil, &jsonRPCError{Code: -32602, Message: fmt.Sprintf("Unknown tool: %s", name)}
	}
}

func formatMCPError(err error) string {
	switch {
	case errors.Is(err, errNotFound):
		return "Record not found."
	case errors.Is(err, errConflict):
		return "An organization with this name already exists."
	default:
		return formatValidationMessage(err)
	}
}

func mcpResourcesList() []mcpResource {
	return []mcpResource{
		{
			URI:         "jobby://summary",
			Name:        "Job Search Summary",
			Description: "Current pipeline counts, open role summary, portal check progress, and metrics.",
			MimeType:    "application/json",
		},
		{
			URI:         "jobby://applications/open",
			Name:        "Open Job Applications",
			Description: "All currently open job applications (applied, interviewing, offer).",
			MimeType:    "application/json",
		},
		{
			URI:         "jobby://applications/due",
			Name:        "Portal Checks Due",
			Description: "Open job applications currently due for a career portal check.",
			MimeType:    "application/json",
		},
		{
			URI:         "jobby://organizations",
			Name:        "Organizations Directory",
			Description: "All tracked organizations with career portal URLs and application counts.",
			MimeType:    "application/json",
		},
	}
}

func readMCPResource(ctx context.Context, store *appStore, uri string) (string, *jsonRPCError) {
	var payload any
	var err error
	switch uri {
	case "jobby://summary":
		payload, err = store.getSummaryAPI(ctx)
	case "jobby://applications/open":
		apps, e := store.listApplicationsAPI(ctx, applicationQuery{OpenOnly: true})
		payload, err = map[string]any{"count": len(apps), "applications": apps}, e
	case "jobby://applications/due":
		apps, e := store.listApplicationsAPI(ctx, applicationQuery{DueOnly: true})
		payload, err = map[string]any{"count": len(apps), "applications": apps}, e
	case "jobby://organizations":
		orgs, e := store.listOrganizationsAPI(ctx, false, false, "")
		payload, err = map[string]any{"count": len(orgs), "organizations": orgs}, e
	default:
		return "", &jsonRPCError{Code: -32002, Message: fmt.Sprintf("Resource not found: %s", uri)}
	}
	if err != nil {
		return "", &jsonRPCError{Code: -32603, Message: err.Error()}
	}
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", &jsonRPCError{Code: -32603, Message: "Failed to encode resource."}
	}
	return string(encoded), nil
}
