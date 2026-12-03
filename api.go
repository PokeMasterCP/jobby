package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

func registerAPIRoutes(mux *http.ServeMux, store *appStore) {
	mux.HandleFunc("GET /api/v1", handleAPISchema)
	mux.HandleFunc("GET /api/v1/schema", handleAPISchema)

	mux.HandleFunc("GET /api/v1/summary", func(w http.ResponseWriter, r *http.Request) {
		summary, err := store.getSummaryAPI(r.Context())
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, summary)
	})

	mux.HandleFunc("GET /api/v1/applications", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		query := applicationQuery{
			Status:       strings.TrimSpace(q.Get("status")),
			OpenOnly:     parseBoolParam(q.Get("open_only")),
			DueOnly:      parseBoolParam(q.Get("due_only")),
			QuietOnly:    parseBoolParam(q.Get("quiet_only")),
			WorkLocation: strings.TrimSpace(q.Get("work_location")),
			Income:       strings.TrimSpace(q.Get("income")),
			Query:        normalizeSingleLine(q.Get("q")),
			Sort:         strings.TrimSpace(q.Get("sort")),
			Limit:        parsePositiveIntParam(q.Get("limit")),
		}
		if orgIDRaw := q.Get("organization_id"); orgIDRaw != "" {
			if id, err := strconv.ParseInt(orgIDRaw, 10, 64); err == nil && id > 0 {
				query.OrganizationID = id
			}
		} else if orgRaw := strings.TrimSpace(q.Get("organization")); orgRaw != "" {
			if id, err := strconv.ParseInt(orgRaw, 10, 64); err == nil && id > 0 {
				query.OrganizationID = id
			} else {
				query.OrganizationName = orgRaw
			}
		}

		apps, err := store.listApplicationsAPI(r.Context(), query)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":        len(apps),
			"applications": apps,
		})
	})

	mux.HandleFunc("POST /api/v1/applications", func(w http.ResponseWriter, r *http.Request) {
		var req applicationCreateRequest
		if err := decodeJSONBody(w, r, 64<<10, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		app, err := store.createApplication(r.Context(), req)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, app)
	})

	mux.HandleFunc("GET /api/v1/applications/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseRecordID(r)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Application not found."})
			return
		}
		app, err := store.getApplicationAPI(r.Context(), id)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, app)
	})

	mux.HandleFunc("PATCH /api/v1/applications/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseRecordID(r)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Application not found."})
			return
		}
		var patch applicationPatchRequest
		if err := decodeJSONBody(w, r, 64<<10, &patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		app, err := store.patchApplication(r.Context(), id, patch)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, app)
	})

	mux.HandleFunc("PUT /api/v1/applications/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseRecordID(r)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Application not found."})
			return
		}
		var req applicationCreateRequest
		if err := decodeJSONBody(w, r, 64<<10, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		patch := applicationPatchRequest{
			OrganizationName: optionalField[string]{Set: true, Value: req.OrganizationName},
			RoleTitle:        optionalField[string]{Set: true, Value: req.RoleTitle},
			Status:           optionalField[string]{Set: true, Value: req.Status},
			ATSStatus:        optionalField[string]{Set: true, Value: req.ATSStatus},
			WorkLocation:     optionalField[string]{Set: true, Value: req.WorkLocation},
			PostingURL:       optionalField[string]{Set: true, Value: req.PostingURL},
			AppliedAt:        optionalField[string]{Set: true, Value: req.AppliedAt},
			Notes:            optionalField[string]{Set: true, Value: req.Notes},
		}
		if req.CareersURL != "" {
			patch.CareersURL = optionalField[string]{Set: true, Value: req.CareersURL}
		}
		if req.SalaryMin != nil {
			patch.SalaryMin = optionalField[int64]{Set: true, Value: *req.SalaryMin}
		} else {
			patch.SalaryMin = optionalField[int64]{Set: true, Null: true}
		}
		if req.SalaryMax != nil {
			patch.SalaryMax = optionalField[int64]{Set: true, Value: *req.SalaryMax}
		} else {
			patch.SalaryMax = optionalField[int64]{Set: true, Null: true}
		}
		app, err := store.patchApplication(r.Context(), id, patch)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, app)
	})

	mux.HandleFunc("POST /api/v1/applications/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseRecordID(r)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Application not found."})
			return
		}
		var req struct {
			Status string `json:"status"`
		}
		if err := decodeJSONBody(w, r, 4<<10, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		app, err := store.updateApplicationStatus(r.Context(), id, req.Status)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, app)
	})

	mux.HandleFunc("POST /api/v1/applications/{id}/checked", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseRecordID(r)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Application not found."})
			return
		}
		app, err := store.markApplicationChecked(r.Context(), id)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, app)
	})

	mux.HandleFunc("DELETE /api/v1/applications/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseRecordID(r)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Application not found."})
			return
		}
		if err := store.deleteApplication(r.Context(), id); err != nil {
			writeAPIError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/v1/organizations", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		orgs, err := store.listOrganizationsAPI(
			r.Context(),
			parseBoolParam(q.Get("open_only")),
			parseBoolParam(q.Get("missing_portal")),
			q.Get("q"),
		)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":         len(orgs),
			"organizations": orgs,
		})
	})

	mux.HandleFunc("GET /api/v1/organizations/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseRecordID(r)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found."})
			return
		}
		org, err := store.getOrganizationAPI(r.Context(), id)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, org)
	})

	mux.HandleFunc("PATCH /api/v1/organizations/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseRecordID(r)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found."})
			return
		}
		var patch organizationPatchRequest
		if err := decodeJSONBody(w, r, 64<<10, &patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		org, err := store.patchOrganization(r.Context(), id, patch)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, org)
	})

	mux.HandleFunc("GET /api/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		settings, err := store.getSettingsAPI(r.Context())
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, settings)
	})

	mux.HandleFunc("PATCH /api/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		var patch settingsPatchRequest
		if err := decodeJSONBody(w, r, 4<<10, &patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		settings, err := store.patchSettings(r.Context(), patch)
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, settings)
	})
}

func handleAPISchema(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":        "Jobby API",
		"version":     "1",
		"description": "Private headless JSON API and Streamable HTTP MCP server for managing job applications.",
		"mcp": map[string]any{
			"endpoint":  "/mcp",
			"transport": "streamable-http",
			"protocol":  "JSON-RPC 2.0 (Model Context Protocol)",
		},
		"statuses": []map[string]any{
			{"value": "applied", "label": "Applied", "open": true},
			{"value": "in_contact", "label": "Interviewing", "open": true},
			{"value": "offer", "label": "Offer", "open": true},
			{"value": "rejected_after_contact", "label": "Rejected", "open": false},
			{"value": "rejected_no_contact", "label": "No response", "open": false},
			{"value": "withdrawn", "label": "Withdrawn", "open": false},
		},
		"work_locations": []string{"remote", "local"},
		"endpoints": []map[string]any{
			{"method": "GET", "path": "/api/v1/schema", "summary": "Self-describing API schema and MCP details"},
			{"method": "GET", "path": "/api/v1/summary", "summary": "Pipeline counts, open stats, and portal-check progress"},
			{"method": "GET", "path": "/api/v1/applications", "summary": "List applications (filters: status, open_only, due_only, quiet_only, work_location, income, organization_id, organization, q, sort, limit)"},
			{"method": "POST", "path": "/api/v1/applications", "summary": "Submit a new job application (auto-creates/reuses organization)"},
			{"method": "GET", "path": "/api/v1/applications/{id}", "summary": "Get a single application with full status_history"},
			{"method": "PATCH", "path": "/api/v1/applications/{id}", "summary": "Partially update application fields"},
			{"method": "PUT", "path": "/api/v1/applications/{id}", "summary": "Replace all editable application fields"},
			{"method": "POST", "path": "/api/v1/applications/{id}/status", "summary": "Update application status (body: {\"status\": \"in_contact\"})"},
			{"method": "POST", "path": "/api/v1/applications/{id}/checked", "summary": "Mark application career portal checked now"},
			{"method": "DELETE", "path": "/api/v1/applications/{id}", "summary": "Delete an application permanently"},
			{"method": "GET", "path": "/api/v1/organizations", "summary": "List organizations (filters: open_only, missing_portal, q)"},
			{"method": "GET", "path": "/api/v1/organizations/{id}", "summary": "Get an organization and its linked applications"},
			{"method": "PATCH", "path": "/api/v1/organizations/{id}", "summary": "Update organization name and/or careers_url"},
			{"method": "GET", "path": "/api/v1/settings", "summary": "Get workspace settings"},
			{"method": "PATCH", "path": "/api/v1/settings", "summary": "Update workspace settings"},
		},
		"submit_example": map[string]any{
			"organization_name": "Acme Corp",
			"role_title":        "Senior Backend Engineer",
			"work_location":     "remote",
			"ats_status":        "Under Review",
			"posting_url":       "https://acme.example/jobs/123",
			"careers_url":       "https://acme.example/careers",
			"salary_min":        150000,
			"salary_max":        185000,
			"applied_at":        "2026-04-01",
			"notes":             "Found via job search agent.",
		},
	})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("Request body is empty; expected JSON.")
		}
		return errors.New("Invalid JSON request body.")
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("Request body must contain a single JSON object.")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		log.Printf("write json: %v", err)
	}
}

func writeAPIError(w http.ResponseWriter, err error) {
	var verr *validationError
	switch {
	case errors.As(err, &verr):
		writeJSON(w, http.StatusUnprocessableEntity, verr)
	case errors.Is(err, errNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resource not found."})
	case errors.Is(err, errConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "An organization with this name already exists."})
	default:
		log.Printf("api error: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal server error."})
	}
}
