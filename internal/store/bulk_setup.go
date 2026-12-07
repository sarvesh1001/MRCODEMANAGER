package store

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	stdsync "sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/billing"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/phone"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/notifications"
)

const (
	BulkKindLocations = "locations"
	BulkKindEmployees = "employees"

	BulkStatusQueued     = "queued"
	BulkStatusProcessing = "processing"
	BulkStatusCompleted  = "completed"
	BulkStatusFailed     = "failed"

	notifTypeBulkSetup = "bulk_setup_result"
)

type BulkSetupRequest struct {
	CSVText string `json:"csv_text"`
}

type BulkRowError struct {
	Row     int    `json:"row"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type BulkSetupJob struct {
	ID             uuid.UUID      `json:"id"`
	CompanyID      int64          `json:"company_id"`
	CreatedBy      uuid.UUID      `json:"created_by"`
	Kind           string         `json:"kind"`
	Status         string         `json:"status"`
	TotalRows      int            `json:"total_rows"`
	InsertedCount  int            `json:"inserted_count"`
	SkippedCount   int            `json:"skipped_count"`
	FailedCount    int            `json:"failed_count"`
	Errors         []BulkRowError `json:"errors"`
	SummaryMessage string         `json:"summary_message"`
	StartedAt      *time.Time     `json:"started_at,omitempty"`
	CompletedAt    *time.Time     `json:"completed_at,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

type resolvedLocationRow struct {
	RowNum     int     `json:"row_num"`
	Name       string  `json:"name"`
	BranchCode string  `json:"branch_code"`
	Code       string  `json:"code"`
	Type       string  `json:"type"`
	Address    *string `json:"address,omitempty"`
	City       *string `json:"city,omitempty"`
	State      *string `json:"state,omitempty"`
	Pincode    *string `json:"pincode,omitempty"`
}

type resolvedEmployeeRow struct {
	RowNum            int             `json:"row_num"`
	Username          string          `json:"username"`
	FullName          string          `json:"full_name"`
	Phone             string          `json:"phone"`
	Password          string          `json:"password"`
	RoleID            uuid.UUID       `json:"role_id"`
	RoleName          string          `json:"role_name"`
	EmployeeCode      *string         `json:"employee_code,omitempty"`
	LocationScope     string          `json:"location_scope"`
	PrimaryLocationID *int64          `json:"primary_location_id,omitempty"`
	LocationGrants    []LocationGrant `json:"location_grants,omitempty"`
}

// ============================================================
// HTTP Handlers
// ============================================================

func (h *Handler) BulkImportLocations(w http.ResponseWriter, r *http.Request) {
	var req BulkSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	job, err := h.svc.EnqueueBulkLocations(r.Context(), req.CSVText, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", job)
}

func (h *Handler) BulkImportEmployees(w http.ResponseWriter, r *http.Request) {
	var req BulkSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	job, err := h.svc.EnqueueBulkEmployees(r.Context(), req.CSVText, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", job)
}

func (h *Handler) GetBulkSetupJob(w http.ResponseWriter, r *http.Request) {
	jobID, ok := h.UUIDParam(w, r, "jobID")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	job, err := h.svc.GetBulkSetupJob(r.Context(), actor.CompanyID, jobID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, job)
}

func (h *Handler) ListBulkSetupJobs(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	jobs, err := h.svc.ListBulkSetupJobs(r.Context(), actor.CompanyID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, jobs)
}

// ============================================================
// Service: Enqueue + Resolver + Notifications
// ============================================================

func (s *Service) SetNotifications(n *notifications.Service) {
	s.notif = n
}

func (s *Service) SetBulkWakeup(fn func()) {
	s.bulkWakeup = fn
}

func (s *Service) GetBulkSetupJob(ctx context.Context, companyID int64, jobID uuid.UUID) (*BulkSetupJob, error) {
	var (
		job     BulkSetupJob
		errJSON []byte
	)
	err := s.db.DBTX().QueryRow(ctx, `
		SELECT id, company_id, created_by, kind, status, total_rows,
		       inserted_count, skipped_count, failed_count, errors,
		       summary_message, started_at, completed_at, created_at
		FROM bulk_setup_jobs
		WHERE company_id = $1 AND id = $2
	`, companyID, jobID).Scan(
		&job.ID, &job.CompanyID, &job.CreatedBy, &job.Kind, &job.Status, &job.TotalRows,
		&job.InsertedCount, &job.SkippedCount, &job.FailedCount, &errJSON,
		&job.SummaryMessage, &job.StartedAt, &job.CompletedAt, &job.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("BULK_JOB_NOT_FOUND", "bulk setup job not found")
	}
	if err != nil {
		return nil, fmt.Errorf("get bulk setup job: %w", err)
	}
	_ = json.Unmarshal(errJSON, &job.Errors)
	if job.Errors == nil {
		job.Errors = []BulkRowError{}
	}
	return &job, nil
}

func (s *Service) ListBulkSetupJobs(ctx context.Context, companyID int64) ([]*BulkSetupJob, error) {
	rows, err := s.db.DBTX().Query(ctx, `
		SELECT id, company_id, created_by, kind, status, total_rows,
		       inserted_count, skipped_count, failed_count, errors,
		       summary_message, started_at, completed_at, created_at
		FROM bulk_setup_jobs
		WHERE company_id = $1
		ORDER BY created_at DESC
		LIMIT 20
	`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list bulk setup jobs: %w", err)
	}
	defer rows.Close()
	out := []*BulkSetupJob{}
	for rows.Next() {
		var (
			job     BulkSetupJob
			errJSON []byte
		)
		if err := rows.Scan(
			&job.ID, &job.CompanyID, &job.CreatedBy, &job.Kind, &job.Status, &job.TotalRows,
			&job.InsertedCount, &job.SkippedCount, &job.FailedCount, &errJSON,
			&job.SummaryMessage, &job.StartedAt, &job.CompletedAt, &job.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(errJSON, &job.Errors)
		if job.Errors == nil {
			job.Errors = []BulkRowError{}
		}
		out = append(out, &job)
	}
	return out, rows.Err()
}

func (s *Service) EnqueueBulkLocations(ctx context.Context, csvText string, actor auth.Actor) (*BulkSetupJob, error) {
	headers, dataRows, err := parseCSVTable(csvText, 500)
	if err != nil {
		_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindLocations, 0,
			[]BulkRowError{{Row: 1, Code: "INVALID_CSV", Message: err.Error()}},
			"Godown bulk setup failed: "+err.Error())
		return nil, err
	}

	colIdx := mapHeaders(headers)
	for _, reqCol := range []string{"name", "branch_code", "code"} {
		if _, ok := colIdx[reqCol]; !ok {
			msg := fmt.Sprintf("missing required CSV column %q", reqCol)
			_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindLocations, len(dataRows),
				[]BulkRowError{{Row: 1, Code: "MISSING_COLUMN", Message: msg}},
				"Godown bulk setup failed: "+msg)
			return nil, apperr.Validation("MISSING_COLUMN", msg)
		}
	}

	existingLocs, err := s.repo.ListLocations(ctx, s.db.DBTX(), actor.CompanyID)
	if err != nil {
		return nil, err
	}
	existingCodes := make(map[string]bool, len(existingLocs))
	existingNames := make(map[string]bool, len(existingLocs))
	for _, l := range existingLocs {
		if l.BranchCode != nil && l.Code != nil {
			existingCodes[strings.ToUpper(*l.BranchCode)+"|"+strings.ToUpper(*l.Code)] = true
		}
		existingNames[strings.ToLower(strings.TrimSpace(l.Name))] = true
	}

	seenCodes := map[string]int{}
	seenNames := map[string]int{}
	validRows := make([]resolvedLocationRow, 0, len(dataRows))
	rowErrors := make([]BulkRowError, 0)

	for i, rec := range dataRows {
		rowNum := i + 2
		req := CreateLocationRequest{
			Name:       cell(rec, colIdx, "name"),
			BranchCode: cell(rec, colIdx, "branch_code"),
			Code:       cell(rec, colIdx, "code"),
			Type:       strings.ToLower(cell(rec, colIdx, "type")),
			Address:    optCell(rec, colIdx, "address"),
			City:       optCell(rec, colIdx, "city"),
			State:      optCell(rec, colIdx, "state"),
			Pincode:    optCell(rec, colIdx, "pincode"),
		}
		if err := normalizeAndValidateStoreLocation(&req); err != nil {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "VALIDATION", Message: err.Error()})
			continue
		}

		codeKey := req.BranchCode + "|" + req.Code
		nameKey := strings.ToLower(req.Name)

		if existingCodes[codeKey] {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "DUPLICATE_CODE", Message: fmt.Sprintf("location %s-%s already exists", req.BranchCode, req.Code)})
			continue
		}
		if existingNames[nameKey] {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "DUPLICATE_NAME", Message: fmt.Sprintf("location name %q already exists", req.Name)})
			continue
		}
		if prev, dup := seenCodes[codeKey]; dup {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "CSV_DUPLICATE_CODE", Message: fmt.Sprintf("duplicate branch_code-code %s-%s (same as row %d)", req.BranchCode, req.Code, prev)})
			continue
		}
		if prev, dup := seenNames[nameKey]; dup {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "CSV_DUPLICATE_NAME", Message: fmt.Sprintf("duplicate name %q (same as row %d)", req.Name, prev)})
			continue
		}
		seenCodes[codeKey] = rowNum
		seenNames[nameKey] = rowNum

		validRows = append(validRows, resolvedLocationRow{
			RowNum:     rowNum,
			Name:       req.Name,
			BranchCode: req.BranchCode,
			Code:       req.Code,
			Type:       req.Type,
			Address:    req.Address,
			City:       req.City,
			State:      req.State,
			Pincode:    req.Pincode,
		})
	}

	limits, err := billing.ResolveLimits(ctx, s.db.DBTX(), actor.CompanyID)
	if err != nil {
		return nil, err
	}
	if limits.MaxLocations != -1 && len(validRows) > 0 {
		projected := len(existingLocs) + len(validRows)
		if projected > limits.MaxLocations {
			limitMsg := fmt.Sprintf(
				"Godown limit is %d (currently %d, trying to add %d). Pay ₹500/month per additional godown or reduce rows.",
				limits.MaxLocations, len(existingLocs), len(validRows),
			)
			rowErrors = append([]BulkRowError{{Row: 0, Code: "PLAN_LIMIT_LOCATIONS", Message: limitMsg}}, rowErrors...)
			return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindLocations, len(dataRows), rowErrors, limitMsg)
		}
	}

	if len(validRows) == 0 {
		summary := fmt.Sprintf("Godown setup blocked: 0 valid rows (%d errors)", len(rowErrors))
		return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindLocations, len(dataRows), rowErrors, summary)
	}

	job, err := s.insertQueuedBulkJob(ctx, actor.CompanyID, actor.UserID, BulkKindLocations, len(dataRows), validRows, rowErrors)
	if err != nil {
		return nil, err
	}
	if s.bulkWakeup != nil {
		s.bulkWakeup()
	}
	return job, nil
}

func (s *Service) EnqueueBulkEmployees(ctx context.Context, csvText string, actor auth.Actor) (*BulkSetupJob, error) {
	headers, dataRows, err := parseCSVTable(csvText, 500)
	if err != nil {
		_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindEmployees, 0,
			[]BulkRowError{{Row: 1, Code: "INVALID_CSV", Message: err.Error()}},
			"Employee bulk setup failed: "+err.Error())
		return nil, err
	}

	colIdx := mapHeaders(headers)
	for _, reqCol := range []string{"username", "full_name", "phone", "password", "role_name"} {
		if _, ok := colIdx[reqCol]; !ok {
			msg := fmt.Sprintf("missing required CSV column %q", reqCol)
			_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindEmployees, len(dataRows),
				[]BulkRowError{{Row: 1, Code: "MISSING_COLUMN", Message: msg}},
				"Employee bulk setup failed: "+msg)
			return nil, apperr.Validation("MISSING_COLUMN", msg)
		}
	}

	actorLevel, err := s.repo.GetActorRoleLevel(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID)
	if err != nil {
		return nil, err
	}
	roles, err := s.repo.ListRoles(ctx, s.db.DBTX(), actor.CompanyID)
	if err != nil {
		return nil, err
	}
	roleByName := make(map[string]*CompanyRole, len(roles))
	for _, rl := range roles {
		roleByName[strings.ToLower(strings.TrimSpace(rl.RoleName))] = rl
	}

	locs, err := s.repo.ListLocations(ctx, s.db.DBTX(), actor.CompanyID)
	if err != nil {
		return nil, err
	}
	locByKey := make(map[string]int64, len(locs)*3)
	branchLocs := make(map[string][]int64)
	for _, l := range locs {
		locByKey[strings.ToLower(strings.TrimSpace(l.Name))] = l.ID
		if l.Code != nil {
			locByKey[strings.ToUpper(strings.TrimSpace(*l.Code))] = l.ID
		}
		if l.BranchCode != nil {
			bc := strings.ToUpper(strings.TrimSpace(*l.BranchCode))
			branchLocs[bc] = append(branchLocs[bc], l.ID)
			if l.Code != nil {
				locByKey[bc+"-"+strings.ToUpper(strings.TrimSpace(*l.Code))] = l.ID
			}
		}
	}

	existingActiveEmpCount, err := s.repo.CountActiveEmployees(ctx, s.db.DBTX(), actor.CompanyID)
	if err != nil {
		return nil, err
	}

	existingUsers := map[string]bool{}
	existingPhones := map[string]bool{}
	uRows, err := s.db.DBTX().Query(ctx, `
		SELECT u.username, u.phone_hash
		FROM company_employees ce
		JOIN company_users u ON u.user_id = ce.user_id
		WHERE ce.company_id = $1
	`, actor.CompanyID)
	if err != nil {
		return nil, fmt.Errorf("load existing employees: %w", err)
	}
	for uRows.Next() {
		var uname, ph string
		if scanErr := uRows.Scan(&uname, &ph); scanErr == nil {
			existingUsers[strings.ToLower(uname)] = true
			existingPhones[ph] = true
		}
	}
	uRows.Close()

	seenUsernames := map[string]int{}
	seenPhones := map[string]int{}
	validRows := make([]resolvedEmployeeRow, 0, len(dataRows))
	rowErrors := make([]BulkRowError, 0)

	for i, rec := range dataRows {
		rowNum := i + 2
		username := strings.TrimSpace(cell(rec, colIdx, "username"))
		fullName := strings.TrimSpace(cell(rec, colIdx, "full_name"))
		rawPhone := strings.TrimSpace(cell(rec, colIdx, "phone"))
		password := cell(rec, colIdx, "password")
		roleName := strings.ToLower(strings.TrimSpace(cell(rec, colIdx, "role_name")))
		empCode := optCell(rec, colIdx, "employee_code")

		scope := strings.ToLower(strings.TrimSpace(firstNonEmptyCell(rec, colIdx, "location_access_scope", "scope")))
		locRef := strings.TrimSpace(firstNonEmptyCell(rec, colIdx, "godown", "godown_name", "location_name", "location", "location_code"))

		if len(username) < 3 || len(username) > 100 {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_USERNAME", Message: "username must be 3-100 characters"})
			continue
		}
		if len(fullName) < 1 || len(fullName) > 255 {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_FULL_NAME", Message: "full_name is required"})
			continue
		}
		normPhone, ok := phone.NormalizeIndiaMobile(rawPhone)
		if !ok {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_PHONE", Message: fmt.Sprintf("invalid India mobile %q", rawPhone)})
			continue
		}
		if err := auth.ValidatePasswordStrength(password); err != nil {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "WEAK_PASSWORD", Message: err.Error()})
			continue
		}

		role, ok := roleByName[roleName]
		if !ok {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_ROLE", Message: fmt.Sprintf("role %q not found", roleName)})
			continue
		}
		if role.RoleName == "owner" {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "CANNOT_ASSIGN_OWNER", Message: "cannot assign owner role"})
			continue
		}
		if actorLevel > 0 && role.RoleLevel <= actorLevel {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INSUFFICIENT_ROLE_LEVEL", Message: fmt.Sprintf("cannot assign role %q equal/higher than yours", role.RoleName)})
			continue
		}

		if scope == "" {
			if locRef == "" || strings.EqualFold(locRef, "ALL") {
				scope = "all"
			} else {
				scope = "primary"
			}
		}

		var primaryLocID *int64
		var grants []LocationGrant
		switch scope {
		case "all":
			if actor.LocationScope != "all" {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "LOCATION_SCOPE_ESCALATION", Message: "you cannot grant 'all' godown access"})
				continue
			}
		case "primary":
			if locRef == "" {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "MISSING_LOCATION", Message: "godown is required for primary scope"})
				continue
			}
			lid, found := locByKey[strings.ToUpper(locRef)]
			if !found {
				lid, found = locByKey[strings.ToLower(locRef)]
			}
			if !found {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_LOCATION", Message: fmt.Sprintf("godown %q not found", locRef)})
				continue
			}
			primaryLocID = &lid
		case "selected", "branch":
			if locRef == "" {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "MISSING_LOCATION", Message: "godown(s) or BRANCH:<code> required for selected/branch scope"})
				continue
			}
			scope = "selected"
			seenGrant := map[int64]bool{}
			tokens := strings.FieldsFunc(locRef, func(r rune) bool { return r == '|' || r == ';' })
			resolveFailed := false
			for _, tok := range tokens {
				tok = strings.TrimSpace(tok)
				if tok == "" {
					continue
				}
				accessLvl := "manage"
				if strings.HasSuffix(strings.ToLower(tok), ":view") {
					accessLvl = "view"
					tok = strings.TrimSpace(tok[:len(tok)-5])
				} else if strings.HasSuffix(strings.ToLower(tok), ":manage") {
					tok = strings.TrimSpace(tok[:len(tok)-7])
				}
				if strings.HasPrefix(strings.ToUpper(tok), "BRANCH:") {
					bc := strings.ToUpper(strings.TrimSpace(tok[7:]))
					ids := branchLocs[bc]
					if len(ids) == 0 {
						rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_BRANCH", Message: fmt.Sprintf("branch %q has no active godowns", bc)})
						resolveFailed = true
						break
					}
					for _, id := range ids {
						if !seenGrant[id] {
							seenGrant[id] = true
							grants = append(grants, LocationGrant{LocationID: id, AccessLevel: accessLvl})
						}
					}
					continue
				}
				if lid, ok := locByKey[strings.ToUpper(tok)]; ok {
					if !seenGrant[lid] {
						seenGrant[lid] = true
						grants = append(grants, LocationGrant{LocationID: lid, AccessLevel: accessLvl})
					}
					continue
				}
				if lid, ok := locByKey[strings.ToLower(tok)]; ok {
					if !seenGrant[lid] {
						seenGrant[lid] = true
						grants = append(grants, LocationGrant{LocationID: lid, AccessLevel: accessLvl})
					}
					continue
				}
				if ids := branchLocs[strings.ToUpper(tok)]; len(ids) > 0 {
					for _, id := range ids {
						if !seenGrant[id] {
							seenGrant[id] = true
							grants = append(grants, LocationGrant{LocationID: id, AccessLevel: accessLvl})
						}
					}
					continue
				}
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_LOCATION", Message: fmt.Sprintf("godown/branch %q not found", tok)})
				resolveFailed = true
				break
			}
			if resolveFailed || len(grants) == 0 {
				continue
			}
		default:
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_SCOPE", Message: "location_access_scope must be 'primary', 'selected', 'branch', or 'all'"})
			continue
		}

		uKey := strings.ToLower(username)
		phHash := s.crypto.Hash([]byte(normPhone))
		if existingUsers[uKey] {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "DUPLICATE_USERNAME", Message: fmt.Sprintf("username %q already exists in company", username)})
			continue
		}
		if existingPhones[phHash] {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "DUPLICATE_PHONE", Message: fmt.Sprintf("phone %s already exists in company", normPhone)})
			continue
		}
		if prev, dup := seenUsernames[uKey]; dup {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "CSV_DUPLICATE_USERNAME", Message: fmt.Sprintf("duplicate username %q (same as row %d)", username, prev)})
			continue
		}
		if prev, dup := seenPhones[phHash]; dup {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "CSV_DUPLICATE_PHONE", Message: fmt.Sprintf("duplicate phone %s (same as row %d)", normPhone, prev)})
			continue
		}
		seenUsernames[uKey] = rowNum
		seenPhones[phHash] = rowNum

		validRows = append(validRows, resolvedEmployeeRow{
			RowNum:            rowNum,
			Username:          username,
			FullName:          fullName,
			Phone:             normPhone,
			Password:          password,
			RoleID:            role.RoleID,
			RoleName:          role.RoleName,
			EmployeeCode:      empCode,
			LocationScope:     scope,
			PrimaryLocationID: primaryLocID,
			LocationGrants:    grants,
		})
	}

	limits, err := billing.ResolveLimits(ctx, s.db.DBTX(), actor.CompanyID)
	if err != nil {
		return nil, err
	}
	if limits.MaxUsers != -1 && len(validRows) > 0 {
		projected := existingActiveEmpCount + int64(len(validRows))
		if projected > int64(limits.MaxUsers) {
			limitMsg := fmt.Sprintf(
				"Plan %q allows max %d users (currently %d, trying to add %d). Upgrade plan or reduce rows.",
				limits.Plan, limits.MaxUsers, existingActiveEmpCount, len(validRows),
			)
			rowErrors = append([]BulkRowError{{Row: 0, Code: "PLAN_LIMIT_USERS", Message: limitMsg}}, rowErrors...)
			return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindEmployees, len(dataRows), rowErrors, limitMsg)
		}
	}

	if len(validRows) == 0 {
		summary := fmt.Sprintf("Employee setup blocked: 0 valid rows (%d errors)", len(rowErrors))
		return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindEmployees, len(dataRows), rowErrors, summary)
	}

	job, err := s.insertQueuedBulkJob(ctx, actor.CompanyID, actor.UserID, BulkKindEmployees, len(dataRows), validRows, rowErrors)
	if err != nil {
		return nil, err
	}
	if s.bulkWakeup != nil {
		s.bulkWakeup()
	}
	return job, nil
}

func (s *Service) insertQueuedBulkJob(
	ctx context.Context,
	companyID int64,
	userID uuid.UUID,
	kind string,
	totalRows int,
	payloadRows any,
	preErrors []BulkRowError,
) (*BulkSetupJob, error) {
	rowsJSON, _ := json.Marshal(payloadRows)
	errJSON, _ := json.Marshal(preErrors)

	var job BulkSetupJob
	var outErrJSON []byte
	err := s.db.DBTX().QueryRow(ctx, `
		INSERT INTO bulk_setup_jobs (
			company_id, created_by, kind, status, total_rows, failed_count, payload_rows, errors, summary_message
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING id, company_id, created_by, kind, status, total_rows,
		          inserted_count, skipped_count, failed_count, errors,
		          summary_message, started_at, completed_at, created_at
	`, companyID, userID, kind, BulkStatusQueued, totalRows, len(preErrors), rowsJSON, errJSON, "Queued for processing...").Scan(
		&job.ID, &job.CompanyID, &job.CreatedBy, &job.Kind, &job.Status, &job.TotalRows,
		&job.InsertedCount, &job.SkippedCount, &job.FailedCount, &outErrJSON,
		&job.SummaryMessage, &job.StartedAt, &job.CompletedAt, &job.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert queued bulk job: %w", err)
	}
	_ = json.Unmarshal(outErrJSON, &job.Errors)
	if job.Errors == nil {
		job.Errors = []BulkRowError{}
	}
	return &job, nil
}

func (s *Service) recordAndNotifyFailure(
	ctx context.Context,
	companyID int64,
	userID uuid.UUID,
	kind string,
	totalRows int,
	rowErrors []BulkRowError,
	summary string,
) (*BulkSetupJob, error) {
	errJSON, _ := json.Marshal(rowErrors)
	var job BulkSetupJob
	var outErrJSON []byte

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO bulk_setup_jobs (
				company_id, created_by, kind, status, total_rows, failed_count, errors, summary_message, completed_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,now())
			RETURNING id, company_id, created_by, kind, status, total_rows,
			          inserted_count, skipped_count, failed_count, errors,
			          summary_message, started_at, completed_at, created_at
		`, companyID, userID, kind, BulkStatusFailed, totalRows, len(rowErrors), errJSON, summary).Scan(
			&job.ID, &job.CompanyID, &job.CreatedBy, &job.Kind, &job.Status, &job.TotalRows,
			&job.InsertedCount, &job.SkippedCount, &job.FailedCount, &outErrJSON,
			&job.SummaryMessage, &job.StartedAt, &job.CompletedAt, &job.CreatedAt,
		); err != nil {
			return err
		}

		if s.notif != nil {
			title := fmt.Sprintf("Bulk %s setup failed", kind)
			_ = s.notif.NotifyUserInTx(ctx, tx, companyID, userID, notifTypeBulkSetup, title, summary, map[string]any{
				"job_id": job.ID,
				"kind":   kind,
				"status": BulkStatusFailed,
				"errors": rowErrors,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(outErrJSON, &job.Errors)
	if job.Errors == nil {
		job.Errors = []BulkRowError{}
	}
	return &job, nil
}

// ============================================================
// Background Worker Pool
// ============================================================

type BulkSetupWorker struct {
	db     *db.Client
	svc    *Service
	log    *slog.Logger
	wakeup chan struct{}
	cancel context.CancelFunc
	wg     stdsync.WaitGroup
}

func NewBulkSetupWorker(dbClient *db.Client, svc *Service, log *slog.Logger) *BulkSetupWorker {
	w := &BulkSetupWorker{
		db:     dbClient,
		svc:    svc,
		log:    log,
		wakeup: make(chan struct{}, 8),
	}
	svc.SetBulkWakeup(w.Wakeup)
	return w
}

func (w *BulkSetupWorker) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel

	w.recoverStaleJobs(ctx)

	for i := 0; i < 2; i++ {
		w.wg.Add(1)
		isReaper := i == 0
		go func() {
			defer w.wg.Done()
			w.run(ctx, isReaper)
		}()
	}
	w.log.Info("bulk setup worker started", "workers", 2)
}

func (w *BulkSetupWorker) recoverStaleJobs(ctx context.Context) {
	tag, err := w.db.DBTX().Exec(ctx, `
		UPDATE bulk_setup_jobs SET status = 'queued', updated_at = now()
		WHERE status = 'processing' AND started_at < now() - interval '10 minutes'
	`)
	if err == nil && tag.RowsAffected() > 0 {
		w.log.Warn("recovered stale bulk setup jobs", "count", tag.RowsAffected())
		w.Wakeup()
	}
}

func (w *BulkSetupWorker) Wakeup() {
	select {
	case w.wakeup <- struct{}{}:
	default:
	}
}

func (w *BulkSetupWorker) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
	w.log.Info("bulk setup worker stopped")
}

func (w *BulkSetupWorker) run(ctx context.Context, isReaper bool) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	var staleCh <-chan time.Time
	if isReaper {
		staleTicker := time.NewTicker(5 * time.Minute)
		defer staleTicker.Stop()
		staleCh = staleTicker.C
	}

	for {
		for {
			if ctx.Err() != nil {
				return
			}
			processed, err := w.claimAndProcessOne(ctx)
			if err != nil {
				w.log.Error("bulk setup worker error", "err", err)
				break
			}
			if !processed {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wakeup:
		case <-ticker.C:
		case <-staleCh:
			w.recoverStaleJobs(ctx)
		}
	}
}

func (w *BulkSetupWorker) claimAndProcessOne(ctx context.Context) (bool, error) {
	var (
		jobID      uuid.UUID
		companyID  int64
		createdBy  uuid.UUID
		kind       string
		totalRows  int
		payloadRaw []byte
		errRaw     []byte
	)

	err := w.db.WithTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, company_id, created_by, kind, total_rows, payload_rows, errors
			FROM bulk_setup_jobs
			WHERE status = 'queued'
			ORDER BY created_at ASC
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		`).Scan(&jobID, &companyID, &createdBy, &kind, &totalRows, &payloadRaw, &errRaw)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE bulk_setup_jobs SET status = 'processing', started_at = now(), updated_at = now()
			WHERE id = $1
		`, jobID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	var preErrors []BulkRowError
	_ = json.Unmarshal(errRaw, &preErrors)

	switch kind {
	case BulkKindLocations:
		w.svc.processBulkLocationsJob(ctx, jobID, companyID, createdBy, totalRows, payloadRaw, preErrors)
	case BulkKindEmployees:
		w.svc.processBulkEmployeesJob(ctx, jobID, companyID, createdBy, totalRows, payloadRaw, preErrors)
	case BulkKindCategories:
		w.svc.processBulkCategoriesJob(ctx, jobID, companyID, createdBy, totalRows, payloadRaw, preErrors)
	case BulkKindVendors:
		w.svc.processBulkVendorsJob(ctx, jobID, companyID, createdBy, totalRows, payloadRaw, preErrors)
	case BulkKindItems:
		w.svc.processBulkItemsJob(ctx, jobID, companyID, createdBy, totalRows, payloadRaw, preErrors)
	case BulkKindStock:
		w.svc.processBulkStockJob(ctx, jobID, companyID, createdBy, totalRows, payloadRaw, preErrors)
	}
	return true, nil
}

func (s *Service) processBulkLocationsJob(
	ctx context.Context,
	jobID uuid.UUID,
	companyID int64,
	userID uuid.UUID,
	totalRows int,
	payloadRaw []byte,
	rowErrors []BulkRowError,
) {
	var rows []resolvedLocationRow
	_ = json.Unmarshal(payloadRaw, &rows)

	inserted := 0
	skipped := 0
	status := BulkStatusCompleted
	var summary string

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, companyID); err != nil {
			return err
		}
		limits, err := billing.ResolveLimits(ctx, tx, companyID)
		if err != nil {
			return err
		}
		if limits.MaxLocations != -1 {
			curCount, err := s.repo.CountActiveLocations(ctx, tx, companyID)
			if err != nil {
				return err
			}
			if curCount+int64(len(rows)) > int64(limits.MaxLocations) {
				msg := fmt.Sprintf("Godown limit is %d (currently %d, trying to add %d). Pay ₹500/month per additional godown to increase your limit.",
					limits.MaxLocations, curCount, len(rows))
				rowErrors = append([]BulkRowError{{Row: 0, Code: "PLAN_LIMIT_LOCATIONS", Message: msg}}, rowErrors...)
				status = BulkStatusFailed
				summary = msg
				return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindLocations, status, 0, 0, rowErrors, summary)
			}
		}

		batch := &pgx.Batch{}
		for _, r := range rows {
			batch.Queue(`
				INSERT INTO company_locations (company_id, name, branch_code, code, type, address, city, state, pincode, is_default, active)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,false,true)
				ON CONFLICT DO NOTHING
			`, companyID, r.Name, r.BranchCode, r.Code, r.Type, r.Address, r.City, r.State, r.Pincode)
		}
		br := tx.SendBatch(ctx, batch)
		for _, r := range rows {
			ct, execErr := br.Exec()
			if execErr != nil {
				code := "DB_ERROR"
				var pgErr *pgconn.PgError
				if errors.As(execErr, &pgErr) && pgErr.Code == "P0001" {
					code = "LOCATION_LIMIT_REACHED"
				}
				rowErrors = append(rowErrors, BulkRowError{Row: r.RowNum, Code: code, Message: execErr.Error()})
				continue
			}
			if ct.RowsAffected() == 0 {
				skipped++
				rowErrors = append(rowErrors, BulkRowError{Row: r.RowNum, Code: "CONFLICT", Message: fmt.Sprintf("location %s-%s (%s) already exists", r.BranchCode, r.Code, r.Name)})
			} else {
				inserted++
			}
		}
		if closeErr := br.Close(); closeErr != nil {
			return closeErr
		}

		if inserted == 0 && len(rowErrors) > 0 {
			status = BulkStatusFailed
		}
		summary = fmt.Sprintf("Godown bulk setup %s: %d added, %d skipped, %d errors (out of %d rows).",
			status, inserted, skipped, len(rowErrors), totalRows)

		_ = s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_location.bulk_import",
			EntityType: "bulk_setup_job",
			EntityID:   jobID.String(),
			CompanyID:  &companyID,
			Actor:      auth.Actor{UserID: userID, CompanyID: companyID},
			After:      audit.JSONOf(map[string]any{"inserted": inserted, "skipped": skipped, "errors": len(rowErrors)}),
		})

		return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindLocations, status, inserted, skipped, rowErrors, summary)
	})

	if err != nil {
		s.failJobUnexpected(ctx, jobID, companyID, userID, BulkKindLocations, err)
	}
}

func (s *Service) processBulkEmployeesJob(
	ctx context.Context,
	jobID uuid.UUID,
	companyID int64,
	userID uuid.UUID,
	totalRows int,
	payloadRaw []byte,
	rowErrors []BulkRowError,
) {
	var rows []resolvedEmployeeRow
	_ = json.Unmarshal(payloadRaw, &rows)

	type preparedEmp struct {
		row       resolvedEmployeeRow
		fnCipher  []byte
		fnDEK     string
		fnKeyID   uuid.UUID
		phCipher  []byte
		phDEK     string
		phKeyID   uuid.UUID
		phoneHash string
		passHash  string
	}
	type prepResult struct {
		emp preparedEmp
		err *BulkRowError
	}

	results := make([]prepResult, len(rows))
	if len(rows) > 0 {
		workers := runtime.NumCPU()
		if workers > 8 {
			workers = 8
		}
		if workers < 1 {
			workers = 1
		}
		if workers > len(rows) {
			workers = len(rows)
		}

		jobsCh := make(chan int, len(rows))
		for i := range rows {
			jobsCh <- i
		}
		close(jobsCh)

		var wg stdsync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for i := range jobsCh {
					r := rows[i]
					fnSealed, err := s.crypto.Encrypt([]byte(r.FullName), "full_name")
					if err != nil {
						results[i].err = &BulkRowError{Row: r.RowNum, Code: "ENCRYPT_ERROR", Message: err.Error()}
						continue
					}
					phSealed, err := s.crypto.Encrypt([]byte(r.Phone), "phone")
					if err != nil {
						results[i].err = &BulkRowError{Row: r.RowNum, Code: "ENCRYPT_ERROR", Message: err.Error()}
						continue
					}
					passHash, err := auth.HashPassword(r.Password)
					if err != nil {
						results[i].err = &BulkRowError{Row: r.RowNum, Code: "HASH_ERROR", Message: err.Error()}
						continue
					}
					results[i].emp = preparedEmp{
						row:       r,
						fnCipher:  fnSealed.Ciphertext,
						fnDEK:     fnSealed.WrappedDEK,
						fnKeyID:   fnSealed.KeyID,
						phCipher:  phSealed.Ciphertext,
						phDEK:     phSealed.WrappedDEK,
						phKeyID:   phSealed.KeyID,
						phoneHash: s.crypto.Hash([]byte(r.Phone)),
						passHash:  passHash,
					}
				}
			}()
		}
		wg.Wait()
	}

	prepared := make([]preparedEmp, 0, len(rows))
	for _, res := range results {
		if res.err != nil {
			rowErrors = append(rowErrors, *res.err)
			continue
		}
		prepared = append(prepared, res.emp)
	}

	inserted := 0
	skipped := 0
	status := BulkStatusCompleted
	var summary string

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, companyID); err != nil {
			return err
		}
		limits, err := billing.ResolveLimits(ctx, tx, companyID)
		if err != nil {
			return err
		}
		if limits.MaxUsers != -1 {
			curCount, err := s.repo.CountActiveEmployees(ctx, tx, companyID)
			if err != nil {
				return err
			}
			if curCount+int64(len(prepared)) > int64(limits.MaxUsers) {
				msg := fmt.Sprintf("Plan %q allows max %d users (currently %d, trying to add %d).",
					limits.Plan, limits.MaxUsers, curCount, len(prepared))
				rowErrors = append([]BulkRowError{{Row: 0, Code: "PLAN_LIMIT_USERS", Message: msg}}, rowErrors...)
				status = BulkStatusFailed
				summary = msg
				return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindEmployees, status, 0, 0, rowErrors, summary)
			}
		}

		for _, p := range prepared {
			sp, spErr := tx.Begin(ctx)
			if spErr != nil {
				return spErr
			}

			empUserID, _, err := s.repo.GetOrCreateCompanyUser(ctx, sp, CreateUserParams{
				Username:          p.row.Username,
				FullName:          p.row.FullName,
				FullNameEncrypted: p.fnCipher,
				FullNameDEK:       p.fnDEK,
				FullNameKeyID:     p.fnKeyID,
				PhoneHash:         p.phoneHash,
				PhoneEncrypted:    p.phCipher,
				PhoneDEK:          p.phDEK,
				PhoneKeyID:        p.phKeyID,
				PasswordHash:      p.passHash,
			})
			if err != nil {
				_ = sp.Rollback(ctx)
				rowErrors = append(rowErrors, BulkRowError{Row: p.row.RowNum, Code: "USER_CONFLICT", Message: err.Error()})
				continue
			}

			err = s.repo.CreateEmployee(
				ctx, sp, companyID, empUserID, p.row.RoleID,
				p.row.EmployeeCode, p.row.PrimaryLocationID, p.row.LocationScope, p.row.LocationGrants, userID,
			)
			if err != nil {
				_ = sp.Rollback(ctx)
				skipped++
				rowErrors = append(rowErrors, BulkRowError{Row: p.row.RowNum, Code: "EMPLOYEE_CONFLICT", Message: err.Error()})
				continue
			}

			if err := sp.Commit(ctx); err != nil {
				return err
			}
			inserted++
		}

		if inserted == 0 && len(rowErrors) > 0 {
			status = BulkStatusFailed
		}
		summary = fmt.Sprintf("Employee bulk setup %s: %d added, %d skipped, %d errors (out of %d rows).",
			status, inserted, skipped, len(rowErrors), totalRows)

		_ = s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_user.bulk_import",
			EntityType: "bulk_setup_job",
			EntityID:   jobID.String(),
			CompanyID:  &companyID,
			Actor:      auth.Actor{UserID: userID, CompanyID: companyID},
			After:      audit.JSONOf(map[string]any{"inserted": inserted, "skipped": skipped, "errors": len(rowErrors)}),
		})

		return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindEmployees, status, inserted, skipped, rowErrors, summary)
	})

	if err != nil {
		s.failJobUnexpected(ctx, jobID, companyID, userID, BulkKindEmployees, err)
	}
}

func (s *Service) finalizeBulkJobTx(
	ctx context.Context,
	tx pgx.Tx,
	jobID uuid.UUID,
	companyID int64,
	userID uuid.UUID,
	kind, status string,
	inserted, skipped int,
	rowErrors []BulkRowError,
	summary string,
) error {
	if rowErrors == nil {
		rowErrors = []BulkRowError{}
	}
	errJSON, _ := json.Marshal(rowErrors)
	if _, err := tx.Exec(ctx, `
		UPDATE bulk_setup_jobs SET
			status          = $2,
			inserted_count  = $3,
			skipped_count   = $4,
			failed_count    = $5,
			errors          = $6,
			summary_message = $7,
			completed_at    = now(),
			updated_at      = now()
		WHERE id = $1
	`, jobID, status, inserted, skipped, len(rowErrors), errJSON, summary); err != nil {
		return err
	}

	if s.notif != nil {
		title := fmt.Sprintf("Bulk %s setup %s", kind, status)
		if len(rowErrors) > 0 && status == BulkStatusCompleted {
			title = fmt.Sprintf("Bulk %s setup completed with %d errors", kind, len(rowErrors))
		}
		_ = s.notif.NotifyUserInTx(ctx, tx, companyID, userID, notifTypeBulkSetup, title, summary, map[string]any{
			"job_id":   jobID,
			"kind":     kind,
			"status":   status,
			"inserted": inserted,
			"skipped":  skipped,
			"errors":   rowErrors,
		})
	}
	return nil
}

func (s *Service) failJobUnexpected(ctx context.Context, jobID uuid.UUID, companyID int64, userID uuid.UUID, kind string, cause error) {
	if ctx.Err() != nil && errors.Is(cause, context.Canceled) {
		requeueCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_, _ = s.db.DBTX().Exec(requeueCtx, `
			UPDATE bulk_setup_jobs SET status = 'queued', updated_at = now()
			WHERE id = $1 AND status = 'processing'
		`, jobID)
		return
	}
	s.log.Error("bulk setup job unexpected failure", "job_id", jobID, "err", cause)
	_ = s.db.WithTx(ctx, func(tx pgx.Tx) error {
		return s.finalizeBulkJobTx(
			ctx, tx, jobID, companyID, userID, kind, BulkStatusFailed, 0, 0,
			[]BulkRowError{{Row: 0, Code: "INTERNAL_ERROR", Message: cause.Error()}},
			"Bulk setup failed: "+cause.Error(),
		)
	})
}

// ============================================================
// CSV Parsing Helpers (handles comma CSV and Excel TSV paste)
// ============================================================

func parseCSVTable(raw string, maxRows int) ([]string, [][]string, error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if trimmed == "" {
		return nil, nil, apperr.Validation("EMPTY_CSV", "CSV data is empty")
	}

	firstLine, _, _ := strings.Cut(trimmed, "\n")
	comma := ','
	if strings.Contains(firstLine, "\t") && !strings.Contains(firstLine, ",") {
		comma = '\t'
	}

	r := csv.NewReader(strings.NewReader(trimmed))
	r.Comma = comma
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1

	headers, err := r.Read()
	if err != nil {
		return nil, nil, apperr.Validation("INVALID_CSV_HEADER", "could not read CSV header row")
	}
	for i := range headers {
		headers[i] = strings.ToLower(strings.TrimSpace(headers[i]))
	}

	var rows [][]string
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, apperr.Validation("INVALID_CSV_ROW", fmt.Sprintf("CSV parse error on row %d: %v", len(rows)+2, err))
		}
		empty := true
		for _, c := range rec {
			if strings.TrimSpace(c) != "" {
				empty = false
				break
			}
		}
		if empty {
			continue
		}
		rows = append(rows, rec)
		if len(rows) > maxRows {
			return nil, nil, apperr.Validation("TOO_MANY_ROWS", fmt.Sprintf("maximum %d rows per batch", maxRows))
		}
	}
	if len(rows) == 0 {
		return nil, nil, apperr.Validation("NO_DATA_ROWS", "CSV contains header only and no data rows")
	}
	return headers, rows, nil
}

func mapHeaders(headers []string) map[string]int {
	m := make(map[string]int, len(headers))
	for i, h := range headers {
		m[h] = i
	}
	return m
}

func cell(rec []string, colIdx map[string]int, key string) string {
	idx, ok := colIdx[key]
	if !ok || idx >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[idx])
}

func optCell(rec []string, colIdx map[string]int, key string) *string {
	v := cell(rec, colIdx, key)
	if v == "" {
		return nil
	}
	return &v
}

func firstNonEmptyCell(rec []string, colIdx map[string]int, keys ...string) string {
	for _, k := range keys {
		if v := cell(rec, colIdx, k); v != "" {
			return v
		}
	}
	return ""
}