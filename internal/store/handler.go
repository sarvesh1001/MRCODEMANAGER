package store

import (
	"encoding/json"
	"net/http"
	"strings"
	"strconv"
	"github.com/go-chi/chi/v5"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/handler"
)

type Handler struct {
	*handler.Base
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{Base: &handler.Base{}, svc: svc}
}

func (h *Handler) MyLocations(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	locs, err := h.svc.MyLocations(r.Context(), actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, locs)
}

func (h *Handler) ListLocations(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "inactive" && status != "all" {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_LOCATION_STATUS", "status must be active, inactive, or all")
		return
	}
	locs, err := h.svc.ListLocations(r.Context(), actor, status)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, locs)
}

func (h *Handler) UpdateLocation(w http.ResponseWriter, r *http.Request) {
	locID, err := strconv.ParseInt(chi.URLParam(r, "locationID"), 10, 64)
	if err != nil || locID <= 0 {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_LOCATION_ID", "locationID must be a positive integer")
		return
	}
	var req UpdateLocationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	loc, err := h.svc.UpdateLocation(r.Context(), locID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, loc)
}
func (h *Handler) CreateLocation(w http.ResponseWriter, r *http.Request) {
	var req CreateLocationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	loc, err := h.svc.CreateLocation(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", loc)
}

func (h *Handler) ListRoles(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	roles, err := h.svc.ListRoles(r.Context(), actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, roles)
}

func (h *Handler) CreateRole(w http.ResponseWriter, r *http.Request) {
	var req CreateRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	role, err := h.svc.CreateRole(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", role)
}

func (h *Handler) UpdateRolePermissions(w http.ResponseWriter, r *http.Request) {
	roleID, ok := h.UUIDParam(w, r, "roleID")
	if !ok {
		return
	}
	var req UpdateRolePermissionsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	role, err := h.svc.UpdateRolePermissions(r.Context(), roleID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, role)
}

func (h *Handler) ListEmployees(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())

	status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	search := strings.TrimSpace(r.URL.Query().Get("q"))

	if status == "" {
		status = "active"
	}

	if status != "active" && status != "inactive" && status != "all" {
		h.FailMsg(
			w,
			http.StatusBadRequest,
			"INVALID_EMPLOYEE_STATUS",
			"status must be active, inactive, or all",
		)
		return
	}

	emps, err := h.svc.ListEmployees(
		r.Context(),
		actor,
		status,
		search,
	)
	if err != nil {
		h.Fail(w, err)
		return
	}

	h.Success(w, emps)
}
func (h *Handler) CreateEmployee(w http.ResponseWriter, r *http.Request) {
	var req CreateEmployeeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	emp, err := h.svc.CreateEmployee(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", emp)
}

func (h *Handler) UpdateEmployee(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.UUIDParam(w, r, "userID")
	if !ok {
		return
	}
	var req UpdateEmployeeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	emp, err := h.svc.UpdateEmployee(r.Context(), userID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, emp)
}

func (h *Handler) ResetEmployeePassword(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.UUIDParam(w, r, "userID")
	if !ok {
		return
	}
	var req ResetEmployeePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	if err := h.svc.ResetEmployeePassword(r.Context(), userID, req, actor, h.ClientIP(r), h.UserAgent(r)); err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"password_reset": true, "user_id": userID})
}

func (h *Handler) GetLocationContext(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	h.Success(w, map[string]any{
		"user_id":       actor.UserID,
		"company_uuid":  actor.CompanyUUID,
		"role_name":     actor.RoleName,
		"location_mode": lc.Mode,
		"location_id":   lc.LocationID,
		"access_level":  lc.AccessLevel,
	})
}
