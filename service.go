package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pokemastercp/jobby/internal/database"
)

var (
	errNotFound = errors.New("not found")
	errConflict = errors.New("conflict")
)

type validationError struct {
	Message string            `json:"error"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func (e *validationError) Error() string {
	return e.Message
}

type appStore struct {
	db      *sql.DB
	queries *database.Queries
}

func newAppStore(db *sql.DB, queries *database.Queries) *appStore {
	return &appStore{db: db, queries: queries}
}

// optionalField distinguishes omitted JSON keys from explicit null or value.
type optionalField[T any] struct {
	Set   bool
	Null  bool
	Value T
}

func (f *optionalField[T]) UnmarshalJSON(data []byte) error {
	f.Set = true
	if string(data) == "null" {
		f.Null = true
		return nil
	}
	return json.Unmarshal(data, &f.Value)
}

type apiStatusChange struct {
	Status    string `json:"status"`
	Label     string `json:"label"`
	ChangedAt string `json:"changed_at"`
}

type apiApplication struct {
	ID               int64             `json:"id"`
	OrganizationID   int64             `json:"organization_id"`
	OrganizationName string            `json:"organization_name"`
	CareersURL       string            `json:"careers_url,omitempty"`
	RoleTitle        string            `json:"role_title"`
	Status           string            `json:"status"`
	StatusLabel      string            `json:"status_label"`
	ATSStatus        string            `json:"ats_status,omitempty"`
	IsOpen           bool              `json:"is_open"`
	WorkLocation     string            `json:"work_location"`
	PostingURL       string            `json:"posting_url,omitempty"`
	SalaryMin        *int64            `json:"salary_min,omitempty"`
	SalaryMax        *int64            `json:"salary_max,omitempty"`
	SalaryDisplay    string            `json:"salary_display"`
	AppliedAt        string            `json:"applied_at,omitempty"`
	AppliedDays      int               `json:"applied_days"`
	IsQuiet          bool              `json:"is_quiet"`
	StatusChangedAt  string            `json:"status_changed_at"`
	LastCheckedAt    string            `json:"last_checked_at,omitempty"`
	LastCheckedIsDue bool              `json:"last_checked_is_due"`
	NeedsPortalCheck bool              `json:"needs_portal_check"`
	Notes            string            `json:"notes,omitempty"`
	CreatedAt        string            `json:"created_at"`
	UpdatedAt        string            `json:"updated_at"`
	StatusHistory    []apiStatusChange `json:"status_history,omitempty"`
}

type apiOrganization struct {
	ID                   int64            `json:"id"`
	Name                 string           `json:"name"`
	CareersURL           string           `json:"careers_url,omitempty"`
	ApplicationCount     int64            `json:"application_count"`
	OpenApplicationCount int64            `json:"open_application_count"`
	NeedsPortal          bool             `json:"needs_portal"`
	UpdatedAt            string           `json:"updated_at"`
	Applications         []apiApplication `json:"applications,omitempty"`
}

type apiStatusCounts struct {
	Applied      int `json:"applied"`
	Interviewing int `json:"in_contact"`
	Offer        int `json:"offer"`
	Rejected     int `json:"rejected_after_contact"`
	NoResponse   int `json:"rejected_no_contact"`
	Withdrawn    int `json:"withdrawn"`
}

type apiSettings struct {
	Name            string `json:"name"`
	PortalCheckDays int64  `json:"portal_check_days"`
	QuietAfterDays  int64  `json:"quiet_after_days"`
}

type apiSummary struct {
	TotalApplications      int             `json:"total_applications"`
	OpenApplications       int             `json:"open_applications"`
	ClosedApplications     int             `json:"closed_applications"`
	OrganizationsCount     int             `json:"organizations_count"`
	DuePortalChecks        int             `json:"due_portal_checks"`
	CheckedToday           int             `json:"checked_today"`
	RoundTotal             int             `json:"round_total"`
	QuietDueCount          int             `json:"quiet_due_count"`
	CountsByStatus         apiStatusCounts `json:"counts_by_status"`
	ApplicationsLast7Days  int             `json:"applications_last_7_days"`
	ApplicationsLast30Days int             `json:"applications_last_30_days"`
	ResponseRatePercent    int             `json:"response_rate_percent"`
	OfferRatePercent       int             `json:"offer_rate_percent"`
	MedianOpenAgeDays      *int            `json:"median_open_age_days,omitempty"`
	MedianResponseTimeDays *int            `json:"median_response_time_days,omitempty"`
	MedianOpenSalary       *int64          `json:"median_open_salary,omitempty"`
	SalaryCoveragePercent  int             `json:"salary_coverage_percent"`
	RemoteCount            int             `json:"remote_count"`
	LocalCount             int             `json:"local_count"`
	Settings               apiSettings     `json:"settings"`
}

type applicationQuery struct {
	Status           string
	OpenOnly         bool
	DueOnly          bool
	QuietOnly        bool
	WorkLocation     string
	Income           string
	OrganizationID   int64
	OrganizationName string
	Query            string
	Sort             string
	Limit            int
}

type applicationCreateRequest struct {
	OrganizationName string `json:"organization_name"`
	RoleTitle        string `json:"role_title"`
	Status           string `json:"status,omitempty"`
	ATSStatus        string `json:"ats_status,omitempty"`
	WorkLocation     string `json:"work_location"`
	CareersURL       string `json:"careers_url,omitempty"`
	PostingURL       string `json:"posting_url,omitempty"`
	SalaryMin        *int64 `json:"salary_min,omitempty"`
	SalaryMax        *int64 `json:"salary_max,omitempty"`
	AppliedAt        string `json:"applied_at,omitempty"`
	Notes            string `json:"notes,omitempty"`
}

type applicationPatchRequest struct {
	OrganizationName optionalField[string] `json:"organization_name"`
	RoleTitle        optionalField[string] `json:"role_title"`
	Status           optionalField[string] `json:"status"`
	ATSStatus        optionalField[string] `json:"ats_status"`
	WorkLocation     optionalField[string] `json:"work_location"`
	CareersURL       optionalField[string] `json:"careers_url"`
	PostingURL       optionalField[string] `json:"posting_url"`
	SalaryMin        optionalField[int64]  `json:"salary_min"`
	SalaryMax        optionalField[int64]  `json:"salary_max"`
	AppliedAt        optionalField[string] `json:"applied_at"`
	Notes            optionalField[string] `json:"notes"`
}

type organizationPatchRequest struct {
	Name       optionalField[string] `json:"name"`
	CareersURL optionalField[string] `json:"careers_url"`
}

type settingsPatchRequest struct {
	Name            optionalField[string] `json:"name"`
	PortalCheckDays optionalField[int64]  `json:"portal_check_days"`
	QuietAfterDays  optionalField[int64]  `json:"quiet_after_days"`
}

func (s *appStore) toAPIApplication(row database.ListApplicationsRow, changes []database.ListStatusChangesRow, now time.Time, settings database.GetSettingsRow, includeHistory bool) apiApplication {
	statusLabel, _ := formatStatus(row.Status)
	_, _, due := formatLastChecked(row.LastCheckedAt, now, int(settings.PortalCheckDays))
	careersURL := careerPortalURL(row.OrganizationCareersUrl)
	needsCheck := needsPortalCheck(row.Status, careersURL)

	appliedDays := 0
	if activityDate, ok := applicationActivityDate(row); ok {
		appliedDays = calendarDaysBetween(activityDate, now)
	}

	out := apiApplication{
		ID:               row.ID,
		OrganizationID:   row.OrganizationID,
		OrganizationName: row.OrganizationName,
		CareersURL:       careersURL,
		RoleTitle:        row.RoleTitle,
		Status:           row.Status,
		StatusLabel:      statusLabel,
		ATSStatus:        nullStringValue(row.AtsStatus),
		IsOpen:           isOpenStatus(row.Status),
		WorkLocation:     row.WorkLocation,
		PostingURL:       nullStringValue(row.PostingUrl),
		SalaryDisplay:    formatSalary(row.SalaryMin, row.SalaryMax),
		AppliedAt:        nullStringValue(row.AppliedAt),
		AppliedDays:      appliedDays,
		IsQuiet:          row.Status == "applied" && appliedDays >= int(settings.QuietAfterDays),
		StatusChangedAt:  row.StatusChangedAt,
		LastCheckedAt:    nullStringValue(row.LastCheckedAt),
		LastCheckedIsDue: due && needsCheck,
		NeedsPortalCheck: needsCheck,
		Notes:            nullStringValue(row.Notes),
		CreatedAt:        row.CreatedAt,
		UpdatedAt:        row.UpdatedAt,
	}
	if row.SalaryMin.Valid {
		v := row.SalaryMin.Int64
		out.SalaryMin = &v
	}
	if row.SalaryMax.Valid {
		v := row.SalaryMax.Int64
		out.SalaryMax = &v
	}
	if includeHistory {
		out.StatusHistory = make([]apiStatusChange, 0, len(changes))
		for _, ch := range changes {
			lbl, _ := formatStatus(ch.Status)
			out.StatusHistory = append(out.StatusHistory, apiStatusChange{
				Status:    ch.Status,
				Label:     lbl,
				ChangedAt: ch.ChangedAt,
			})
		}
	}
	return out
}

func getAppRowToListRow(r database.GetApplicationRow) database.ListApplicationsRow {
	return database.ListApplicationsRow{
		ID:                     r.ID,
		OrganizationID:         r.OrganizationID,
		OrganizationName:       r.OrganizationName,
		OrganizationCareersUrl: r.OrganizationCareersUrl,
		RoleTitle:              r.RoleTitle,
		Status:                 r.Status,
		AtsStatus:              r.AtsStatus,
		PostingUrl:             r.PostingUrl,
		SalaryMin:              r.SalaryMin,
		SalaryMax:              r.SalaryMax,
		WorkLocation:           r.WorkLocation,
		AppliedAt:              r.AppliedAt,
		StatusChangedAt:        r.StatusChangedAt,
		LastCheckedAt:          r.LastCheckedAt,
		Notes:                  r.Notes,
		CreatedAt:              r.CreatedAt,
		UpdatedAt:              r.UpdatedAt,
	}
}

func (s *appStore) getApplicationAPI(ctx context.Context, id int64) (apiApplication, error) {
	settings, err := s.queries.GetSettings(ctx)
	if err != nil {
		return apiApplication{}, err
	}
	row, err := s.queries.GetApplication(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return apiApplication{}, errNotFound
	}
	if err != nil {
		return apiApplication{}, err
	}
	changes, err := s.queries.ListApplicationStatusChanges(ctx, id)
	if err != nil {
		return apiApplication{}, err
	}
	listChanges := make([]database.ListStatusChangesRow, len(changes))
	for i, c := range changes {
		listChanges[i] = database.ListStatusChangesRow{
			ApplicationID: c.ApplicationID,
			Status:        c.Status,
			ChangedAt:     c.ChangedAt,
		}
	}
	now := time.Now().In(applicationLocation)
	return s.toAPIApplication(getAppRowToListRow(row), listChanges, now, settings, true), nil
}

func (s *appStore) listApplicationsAPI(ctx context.Context, q applicationQuery) ([]apiApplication, error) {
	settings, err := s.queries.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.queries.ListApplications(ctx)
	if err != nil {
		return nil, err
	}

	now := time.Now().In(applicationLocation)
	filters := applicationFilters{
		Status:         q.Status,
		Income:         q.Income,
		OrganizationID: q.OrganizationID,
		Sort:           q.Sort,
		Query:          q.Query,
	}
	if q.OpenOnly && filters.Status == "" {
		filters.Status = "open"
	}

	orgFilter := strings.ToLower(strings.TrimSpace(q.OrganizationName))
	locFilter := strings.ToLower(strings.TrimSpace(q.WorkLocation))

	matched := make([]database.ListApplicationsRow, 0, len(rows))
	for _, row := range rows {
		if !applicationMatchesFilters(row, filters) {
			continue
		}
		if orgFilter != "" && !strings.Contains(strings.ToLower(row.OrganizationName), orgFilter) {
			continue
		}
		if locFilter != "" && row.WorkLocation != locFilter {
			continue
		}
		if q.DueOnly {
			_, _, isDue := formatLastChecked(row.LastCheckedAt, now, int(settings.PortalCheckDays))
			if !needsPortalCheck(row.Status, careerPortalURL(row.OrganizationCareersUrl)) || !isDue {
				continue
			}
		}
		if q.QuietOnly {
			appliedDays := 0
			if activityDate, ok := applicationActivityDate(row); ok {
				appliedDays = calendarDaysBetween(activityDate, now)
			}
			if row.Status != "applied" || appliedDays < int(settings.QuietAfterDays) {
				continue
			}
		}
		matched = append(matched, row)
	}

	sortApplications(matched, q.Sort)
	if q.Limit > 0 && len(matched) > q.Limit {
		matched = matched[:q.Limit]
	}

	result := make([]apiApplication, 0, len(matched))
	for _, row := range matched {
		result = append(result, s.toAPIApplication(row, nil, now, settings, false))
	}
	return result, nil
}

func validateApplicationFields(orgName, roleTitle, status, atsStatus, workLocation, careersURL, postingURL string, salaryMin, salaryMax sql.NullInt64, appliedAt string, checkStatus bool) *validationError {
	fields := make(map[string]string)
	if orgName == "" {
		fields["organization_name"] = "Enter an organization."
	}
	if roleTitle == "" {
		fields["role_title"] = "Enter a role title."
	}
	if checkStatus && !isApplicationStatus(status) {
		fields["status"] = "Choose a valid status: applied, in_contact, offer, rejected_after_contact, rejected_no_contact, or withdrawn."
	}
	if atsStatus != "" && (!utf8.ValidString(atsStatus) || utf8.RuneCountInString(atsStatus) > 100) {
		fields["ats_status"] = "ATS status must be 100 characters or fewer."
	}
	if workLocation != "remote" && workLocation != "local" {
		fields["work_location"] = "Choose remote or local."
	}
	if msg := validateOptionalHTTPURL(careersURL); msg != "" {
		fields["careers_url"] = msg
	}
	if msg := validateOptionalHTTPURL(postingURL); msg != "" {
		fields["posting_url"] = msg
	}
	if salaryMin.Valid && salaryMin.Int64 < 0 {
		fields["salary_min"] = "Salary minimum must be a non-negative whole number."
	}
	if salaryMax.Valid && salaryMax.Int64 < 0 {
		fields["salary_max"] = "Salary maximum must be a non-negative whole number."
	}
	if salaryMin.Valid != salaryMax.Valid {
		if !salaryMin.Valid {
			fields["salary_min"] = "Enter both ends of the salary range."
		}
		if !salaryMax.Valid {
			fields["salary_max"] = "Enter both ends of the salary range."
		}
	}
	if salaryMin.Valid && salaryMax.Valid && salaryMax.Int64 < salaryMin.Int64 {
		fields["salary_max"] = "Maximum salary must be at least the minimum."
	}
	if appliedAt != "" {
		if _, err := time.Parse("2006-01-02", appliedAt); err != nil {
			fields["applied_at"] = "Enter a valid date in YYYY-MM-DD format."
		}
	}
	if len(fields) > 0 {
		return &validationError{
			Message: "Validation failed. Check the highlighted fields.",
			Fields:  fields,
		}
	}
	return nil
}

func ptrToNullInt64(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

func (s *appStore) createApplication(ctx context.Context, req applicationCreateRequest) (apiApplication, error) {
	orgName := normalizeSingleLine(req.OrganizationName)
	roleTitle := normalizeSingleLine(req.RoleTitle)
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "applied"
	}
	atsStatus := normalizeSingleLine(req.ATSStatus)
	workLocation := strings.ToLower(strings.TrimSpace(req.WorkLocation))
	careersURL := strings.TrimSpace(req.CareersURL)
	postingURL := strings.TrimSpace(req.PostingURL)
	appliedAt := strings.TrimSpace(req.AppliedAt)
	notes := strings.TrimSpace(req.Notes)
	salaryMin := ptrToNullInt64(req.SalaryMin)
	salaryMax := ptrToNullInt64(req.SalaryMax)

	if verr := validateApplicationFields(orgName, roleTitle, status, atsStatus, workLocation, careersURL, postingURL, salaryMin, salaryMax, appliedAt, true); verr != nil {
		return apiApplication{}, verr
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return apiApplication{}, err
	}
	defer tx.Rollback()

	txQueries := s.queries.WithTx(tx)
	organization, err := txQueries.GetOrCreateOrganization(ctx, database.GetOrCreateOrganizationParams{
		Name:       orgName,
		CareersUrl: nullableString(careersURL),
	})
	if err != nil {
		return apiApplication{}, err
	}

	application, err := txQueries.CreateApplication(ctx, database.CreateApplicationParams{
		OrganizationID: organization.ID,
		RoleTitle:      roleTitle,
		AtsStatus:      nullableString(atsStatus),
		PostingUrl:     nullableString(postingURL),
		SalaryMin:      salaryMin,
		SalaryMax:      salaryMax,
		WorkLocation:   workLocation,
		AppliedAt:      nullableString(appliedAt),
		Notes:          nullableString(notes),
	})
	if err != nil {
		return apiApplication{}, err
	}

	if err := txQueries.CreateStatusChange(ctx, database.CreateStatusChangeParams{
		ApplicationID: application.ID,
		Status:        application.Status,
		ChangedAt:     application.CreatedAt,
	}); err != nil {
		return apiApplication{}, err
	}

	if status != "applied" {
		if err := txQueries.RecordStatusChange(ctx, database.RecordStatusChangeParams{
			Status: status,
			ID:     application.ID,
		}); err != nil {
			return apiApplication{}, err
		}
		if _, err := txQueries.UpdateApplicationStatus(ctx, database.UpdateApplicationStatusParams{
			Status: status,
			ID:     application.ID,
		}); err != nil {
			return apiApplication{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return apiApplication{}, err
	}

	return s.getApplicationAPI(ctx, application.ID)
}

func (s *appStore) patchApplication(ctx context.Context, id int64, patch applicationPatchRequest) (apiApplication, error) {
	existing, err := s.queries.GetApplication(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return apiApplication{}, errNotFound
	}
	if err != nil {
		return apiApplication{}, err
	}

	orgName := existing.OrganizationName
	if patch.OrganizationName.Set {
		if patch.OrganizationName.Null {
			orgName = ""
		} else {
			orgName = normalizeSingleLine(patch.OrganizationName.Value)
		}
	}
	roleTitle := existing.RoleTitle
	if patch.RoleTitle.Set {
		if patch.RoleTitle.Null {
			roleTitle = ""
		} else {
			roleTitle = normalizeSingleLine(patch.RoleTitle.Value)
		}
	}
	status := existing.Status
	if patch.Status.Set {
		if patch.Status.Null {
			status = ""
		} else {
			status = strings.TrimSpace(patch.Status.Value)
		}
	}
	atsStatus := nullStringValue(existing.AtsStatus)
	if patch.ATSStatus.Set {
		if patch.ATSStatus.Null {
			atsStatus = ""
		} else {
			atsStatus = normalizeSingleLine(patch.ATSStatus.Value)
		}
	}
	workLocation := existing.WorkLocation
	if patch.WorkLocation.Set {
		if patch.WorkLocation.Null {
			workLocation = ""
		} else {
			workLocation = strings.ToLower(strings.TrimSpace(patch.WorkLocation.Value))
		}
	}
	careersURL := ""
	updateCareers := false
	if patch.CareersURL.Set && !patch.CareersURL.Null {
		careersURL = strings.TrimSpace(patch.CareersURL.Value)
		updateCareers = careersURL != ""
	}
	postingURL := nullStringValue(existing.PostingUrl)
	if patch.PostingURL.Set {
		if patch.PostingURL.Null {
			postingURL = ""
		} else {
			postingURL = strings.TrimSpace(patch.PostingURL.Value)
		}
	}
	salaryMin := existing.SalaryMin
	if patch.SalaryMin.Set {
		if patch.SalaryMin.Null {
			salaryMin = sql.NullInt64{}
		} else {
			salaryMin = sql.NullInt64{Int64: patch.SalaryMin.Value, Valid: true}
		}
	}
	salaryMax := existing.SalaryMax
	if patch.SalaryMax.Set {
		if patch.SalaryMax.Null {
			salaryMax = sql.NullInt64{}
		} else {
			salaryMax = sql.NullInt64{Int64: patch.SalaryMax.Value, Valid: true}
		}
	}
	appliedAt := nullStringValue(existing.AppliedAt)
	if patch.AppliedAt.Set {
		if patch.AppliedAt.Null {
			appliedAt = ""
		} else {
			appliedAt = strings.TrimSpace(patch.AppliedAt.Value)
		}
	}
	notes := nullStringValue(existing.Notes)
	if patch.Notes.Set {
		if patch.Notes.Null {
			notes = ""
		} else {
			notes = strings.TrimSpace(patch.Notes.Value)
		}
	}

	if verr := validateApplicationFields(orgName, roleTitle, status, atsStatus, workLocation, careersURL, postingURL, salaryMin, salaryMax, appliedAt, true); verr != nil {
		return apiApplication{}, verr
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return apiApplication{}, err
	}
	defer tx.Rollback()

	txQueries := s.queries.WithTx(tx)
	orgCareers := sql.NullString{}
	if updateCareers {
		orgCareers = nullableString(careersURL)
	}
	organization, err := txQueries.GetOrCreateOrganization(ctx, database.GetOrCreateOrganizationParams{
		Name:       orgName,
		CareersUrl: orgCareers,
	})
	if err != nil {
		return apiApplication{}, err
	}

	if err := txQueries.RecordStatusChange(ctx, database.RecordStatusChangeParams{
		Status: status,
		ID:     id,
	}); err != nil {
		return apiApplication{}, err
	}

	if _, err := txQueries.UpdateApplication(ctx, database.UpdateApplicationParams{
		OrganizationID: organization.ID,
		RoleTitle:      roleTitle,
		Status:         status,
		AtsStatus:      nullableString(atsStatus),
		PostingUrl:     nullableString(postingURL),
		SalaryMin:      salaryMin,
		SalaryMax:      salaryMax,
		WorkLocation:   workLocation,
		AppliedAt:      nullableString(appliedAt),
		Notes:          nullableString(notes),
		ID:             id,
	}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return apiApplication{}, errNotFound
		}
		return apiApplication{}, err
	}

	if err := tx.Commit(); err != nil {
		return apiApplication{}, err
	}

	return s.getApplicationAPI(ctx, id)
}

func (s *appStore) updateApplicationStatus(ctx context.Context, id int64, status string) (apiApplication, error) {
	status = strings.TrimSpace(status)
	if !isApplicationStatus(status) {
		return apiApplication{}, &validationError{
			Message: "Choose a valid status.",
			Fields:  map[string]string{"status": "Must be one of: applied, in_contact, offer, rejected_after_contact, rejected_no_contact, withdrawn."},
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return apiApplication{}, err
	}
	defer tx.Rollback()

	txQueries := s.queries.WithTx(tx)
	if err := txQueries.RecordStatusChange(ctx, database.RecordStatusChangeParams{
		Status: status,
		ID:     id,
	}); err != nil {
		return apiApplication{}, err
	}
	rowsAffected, err := txQueries.UpdateApplicationStatus(ctx, database.UpdateApplicationStatusParams{
		Status: status,
		ID:     id,
	})
	if err != nil {
		return apiApplication{}, err
	}
	if rowsAffected == 0 {
		return apiApplication{}, errNotFound
	}
	if err := tx.Commit(); err != nil {
		return apiApplication{}, err
	}

	return s.getApplicationAPI(ctx, id)
}

func (s *appStore) markApplicationChecked(ctx context.Context, id int64) (apiApplication, error) {
	if _, err := s.queries.MarkApplicationChecked(ctx, id); errors.Is(err, sql.ErrNoRows) {
		return apiApplication{}, errNotFound
	} else if err != nil {
		return apiApplication{}, err
	}
	return s.getApplicationAPI(ctx, id)
}

func (s *appStore) deleteApplication(ctx context.Context, id int64) error {
	if _, err := s.queries.DeleteApplication(ctx, id); errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	} else if err != nil {
		return err
	}
	return nil
}

func (s *appStore) listOrganizationsAPI(ctx context.Context, openOnly, missingPortal bool, query string) ([]apiOrganization, error) {
	rows, err := s.queries.ListOrganizations(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]apiOrganization, 0, len(rows))
	for _, row := range rows {
		careersURL := careerPortalURL(row.CareersUrl)
		needsPortal := careersURL == "" && row.OpenApplicationCount > 0
		if openOnly && row.OpenApplicationCount == 0 {
			continue
		}
		if missingPortal && !needsPortal {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(row.Name), q) {
			continue
		}
		out = append(out, apiOrganization{
			ID:                   row.ID,
			Name:                 row.Name,
			CareersURL:           careersURL,
			ApplicationCount:     row.ApplicationCount,
			OpenApplicationCount: row.OpenApplicationCount,
			NeedsPortal:          needsPortal,
			UpdatedAt:            row.UpdatedAt,
		})
	}
	return out, nil
}

func (s *appStore) getOrganizationAPI(ctx context.Context, id int64) (apiOrganization, error) {
	row, err := s.queries.GetOrganization(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return apiOrganization{}, errNotFound
	}
	if err != nil {
		return apiOrganization{}, err
	}
	apps, err := s.listApplicationsAPI(ctx, applicationQuery{OrganizationID: id})
	if err != nil {
		return apiOrganization{}, err
	}
	careersURL := careerPortalURL(row.CareersUrl)
	return apiOrganization{
		ID:                   row.ID,
		Name:                 row.Name,
		CareersURL:           careersURL,
		ApplicationCount:     row.ApplicationCount,
		OpenApplicationCount: row.OpenApplicationCount,
		NeedsPortal:          careersURL == "" && row.OpenApplicationCount > 0,
		UpdatedAt:            row.UpdatedAt,
		Applications:         apps,
	}, nil
}

func (s *appStore) patchOrganization(ctx context.Context, id int64, patch organizationPatchRequest) (apiOrganization, error) {
	existing, err := s.queries.GetOrganization(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return apiOrganization{}, errNotFound
	}
	if err != nil {
		return apiOrganization{}, err
	}

	name := existing.Name
	if patch.Name.Set {
		if patch.Name.Null {
			name = ""
		} else {
			name = normalizeSingleLine(patch.Name.Value)
		}
	}
	careersURL := nullStringValue(existing.CareersUrl)
	if patch.CareersURL.Set {
		if patch.CareersURL.Null {
			careersURL = ""
		} else {
			careersURL = strings.TrimSpace(patch.CareersURL.Value)
		}
	}

	fields := make(map[string]string)
	if name == "" {
		fields["name"] = "Enter an organization name."
	}
	if msg := validateOptionalHTTPURL(careersURL); msg != "" {
		fields["careers_url"] = msg
	}
	if len(fields) > 0 {
		return apiOrganization{}, &validationError{Message: "Validation failed.", Fields: fields}
	}

	nameInUse, err := s.queries.OrganizationNameInUse(ctx, database.OrganizationNameInUseParams{
		Name: name,
		ID:   id,
	})
	if err != nil {
		return apiOrganization{}, err
	}
	if nameInUse > 0 {
		return apiOrganization{}, errConflict
	}

	if _, err := s.queries.UpdateOrganization(ctx, database.UpdateOrganizationParams{
		Name:       name,
		CareersUrl: nullableString(careersURL),
		ID:         id,
	}); errors.Is(err, sql.ErrNoRows) {
		return apiOrganization{}, errNotFound
	} else if err != nil {
		return apiOrganization{}, err
	}

	return s.getOrganizationAPI(ctx, id)
}

func (s *appStore) getSettingsAPI(ctx context.Context) (apiSettings, error) {
	row, err := s.queries.GetSettings(ctx)
	if err != nil {
		return apiSettings{}, err
	}
	return apiSettings{
		Name:            row.Name,
		PortalCheckDays: row.PortalCheckDays,
		QuietAfterDays:  row.QuietAfterDays,
	}, nil
}

func (s *appStore) patchSettings(ctx context.Context, patch settingsPatchRequest) (apiSettings, error) {
	existing, err := s.queries.GetSettings(ctx)
	if err != nil {
		return apiSettings{}, err
	}
	name := existing.Name
	if patch.Name.Set {
		if patch.Name.Null {
			name = ""
		} else {
			name = strings.TrimSpace(patch.Name.Value)
		}
	}
	portalDays := existing.PortalCheckDays
	if patch.PortalCheckDays.Set && !patch.PortalCheckDays.Null {
		portalDays = patch.PortalCheckDays.Value
	}
	quietDays := existing.QuietAfterDays
	if patch.QuietAfterDays.Set && !patch.QuietAfterDays.Null {
		quietDays = patch.QuietAfterDays.Value
	}

	fields := make(map[string]string)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 {
		fields["name"] = "Name must be 100 characters or fewer."
	}
	if portalDays < 1 || portalDays > 365 {
		fields["portal_check_days"] = "Choose a portal check interval from 1 to 365 whole days."
	}
	if quietDays < 1 || quietDays > 365 {
		fields["quiet_after_days"] = "Choose when to suggest closing, from 1 to 365 whole days."
	}
	if len(fields) > 0 {
		return apiSettings{}, &validationError{Message: "Validation failed.", Fields: fields}
	}

	if err := s.queries.UpdateSettings(ctx, database.UpdateSettingsParams{
		Name:            name,
		PortalCheckDays: portalDays,
		QuietAfterDays:  quietDays,
	}); err != nil {
		return apiSettings{}, err
	}
	return s.getSettingsAPI(ctx)
}

func (s *appStore) getSummaryAPI(ctx context.Context) (apiSummary, error) {
	overview, err := loadOverviewData(ctx, s.queries)
	if err != nil {
		return apiSummary{}, err
	}

	summary := apiSummary{
		TotalApplications:  overview.ApplicationCount,
		OpenApplications:   overview.OpenCount,
		ClosedApplications: overview.ClosedCount,
		OrganizationsCount: overview.OrganizationCount,
		DuePortalChecks:    overview.DueCount,
		CheckedToday:       overview.CheckedTodayCount,
		RoundTotal:         overview.RoundTotal,
		QuietDueCount:      overview.QuietDueCount,
		CountsByStatus: apiStatusCounts{
			Applied:      overview.AppliedCount,
			Interviewing: overview.InContactCount,
			Offer:        overview.OfferCount,
			Rejected:     overview.RejectedAfterContactCount,
			NoResponse:   overview.RejectedNoContactCount,
			Withdrawn:    overview.WithdrawnCount,
		},
		ApplicationsLast7Days:  overview.ApplicationsLast7,
		ApplicationsLast30Days: overview.ApplicationsLast30,
		ResponseRatePercent:    overview.ContactRate,
		OfferRatePercent:       overview.OfferRate,
		SalaryCoveragePercent:  overview.SalaryCoverage,
		RemoteCount:            overview.RemoteCount,
		LocalCount:             overview.LocalCount,
		Settings: apiSettings{
			Name:            overview.Settings.Name,
			PortalCheckDays: overview.Settings.PortalCheckDays,
			QuietAfterDays:  overview.Settings.QuietAfterDays,
		},
	}

	if overview.MedianOpenAgeDays >= 0 {
		v := overview.MedianOpenAgeDays
		summary.MedianOpenAgeDays = &v
	}
	if overview.MedianResponseTimeDays >= 0 {
		v := overview.MedianResponseTimeDays
		summary.MedianResponseTimeDays = &v
	}
	if overview.MedianOpenSalaryValue >= 0 {
		v := overview.MedianOpenSalaryValue
		summary.MedianOpenSalary = &v
	}

	return summary, nil
}

func parsePositiveIntParam(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 {
		return 0
	}
	return n
}

func parseBoolParam(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func sortOpenApplications(apps []applicationView) {
	statusRank := func(status string) int {
		switch status {
		case "offer":
			return 0
		case "in_contact":
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(apps, func(i, j int) bool {
		ri, rj := statusRank(apps[i].Status), statusRank(apps[j].Status)
		if ri != rj {
			return ri < rj
		}
		if apps[i].LastCheckedIsDue != apps[j].LastCheckedIsDue {
			return apps[i].LastCheckedIsDue
		}
		if apps[i].Status == "in_contact" {
			return apps[i].StatusDays > apps[j].StatusDays
		}
		return apps[i].ID > apps[j].ID
	})
}

func formatValidationMessage(err error) string {
	var verr *validationError
	if errors.As(err, &verr) {
		if len(verr.Fields) == 0 {
			return verr.Message
		}
		parts := make([]string, 0, len(verr.Fields))
		for k, v := range verr.Fields {
			parts = append(parts, fmt.Sprintf("%s: %s", k, v))
		}
		sort.Strings(parts)
		return verr.Message + " " + strings.Join(parts, "; ")
	}
	return err.Error()
}
