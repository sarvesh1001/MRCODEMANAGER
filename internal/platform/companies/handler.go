package companies

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/handler"
)

type Handler struct {
	*handler.Base
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{Base: &handler.Base{}, svc: svc}
}

// POST /platform/companies
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var req CreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	company, err := h.svc.Create(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	location := "/api/v1/platform/companies/" + company.CompanyUUID.String()
	h.Created(w, location, ToResponse(company))
}

// GET /platform/companies
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	f := ListFilter{
		Search: h.QueryString(r, "search", ""),
		Limit:  h.QueryInt(r, "limit", 20),
		Offset: h.QueryInt(r, "offset", 0),
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	if s := h.QueryString(r, "status", ""); s != "" {
		f.Status = &s
	}
	if p := h.QueryString(r, "plan", ""); p != "" {
		f.Plan = &p
	}

	items, total, err := h.svc.List(r.Context(), f)
	if err != nil {
		h.Fail(w, err)
		return
	}
	resp := make([]Response, len(items))
	for i, c := range items {
		resp[i] = ToResponse(c)
	}
	h.Success(w, ListResponse{
		Items:       resp,
		Total:       total,
		Limit:       f.Limit,
		Offset:      f.Offset,
		HasNext:     int64(f.Offset+f.Limit) < total,
		HasPrevious: f.Offset > 0,
	})
}

// GET /platform/companies/{companyUUID}
func (h *Handler) GetByUUID(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}
	company, err := h.svc.GetByUUID(r.Context(), companyUUID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToResponse(company))
}

// PATCH /platform/companies/{companyUUID}
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}

	var req UpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}

	actor := h.MustActor(r.Context())
	updated, err := h.svc.Update(r.Context(), companyUUID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToResponse(updated))
}

// PATCH /platform/companies/{companyUUID}/status
func (h *Handler) TransitionStatus(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}

	var req TransitionStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	if req.To == "" {
		h.FailMsg(w, http.StatusBadRequest, "MISSING_TO", "to is required")
		return
	}

	actor := h.MustActor(r.Context())
	updated, err := h.svc.TransitionStatus(r.Context(), companyUUID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToResponse(updated))
}

// POST /platform/companies/{companyUUID}/locations
func (h *Handler) CreateLocation(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}

	var req CreateLocationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}

	actor := h.MustActor(r.Context())
	loc, err := h.svc.CreateLocation(r.Context(), companyUUID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", ToLocationResponse(loc))
}

// GET /platform/companies/{companyUUID}/locations
func (h *Handler) ListLocations(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}
	locs, err := h.svc.ListLocations(r.Context(), companyUUID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	items := make([]LocationResponse, len(locs))
	for i, l := range locs {
		items[i] = ToLocationResponse(l)
	}
	h.Success(w, items)
}

// GET /platform/companies/{companyUUID}/users
func (h *Handler) ListUsers(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}
	users, err := h.svc.ListUsers(r.Context(), companyUUID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, users)
}

// PATCH /platform/companies/{companyUUID}/users/{userID}
func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}
	userID, ok := h.parseUserID(w, r)
	if !ok {
		return
	}

	var req UpdateCompanyUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}

	actor := h.MustActor(r.Context())
	updated, err := h.svc.UpdateUser(r.Context(), companyUUID, userID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, updated)
}

func (h *Handler) parseUUID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	s := chi.URLParam(r, "companyUUID")
	id, err := uuid.Parse(s)
	if err != nil {
		apperr.WriteError(w, apperr.Validation("INVALID_UUID", "company_uuid must be a UUID"))
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) parseUserID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	s := chi.URLParam(r, "userID")
	id, err := uuid.Parse(s)
	if err != nil {
		apperr.WriteError(w, apperr.Validation("INVALID_USER_ID", "user_id must be a UUID"))
		return uuid.Nil, false
	}
	return id, true
}

// GET /platform/companies/{companyUUID}/limits
func (h *Handler) GetLimits(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}
	view, err := h.svc.GetLimits(r.Context(), companyUUID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, LimitsResponse{
		Plan:         string(view.Limits.Plan),
		PlanName:     view.Limits.PlanName,
		MaxUsers:     view.Limits.MaxUsers,
		MaxLocations: view.Limits.MaxLocations,
		MaxItems:     view.Limits.MaxItems,
		Usage: UsageResponse{
			Users:     view.Usage.Users,
			Locations: view.Usage.Locations,
			Items:     view.Usage.Items,
		},
		Features:            view.Limits.Features,
		IsUsersOverride:     view.Limits.UsersIsOverride,
		IsLocationsOverride: view.Limits.LocationsIsOverride,
		IsItemsOverride:     view.Limits.ItemsIsOverride,
	})
}

func (h *Handler) ResetOwnerPassword(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}
	var req ResetOwnerPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	userID, err := h.svc.ResetOwnerPassword(r.Context(), companyUUID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"password_reset": true, "user_id": userID})
}

func (h *Handler) UpdateLimits(w http.ResponseWriter, r *http.Request) {
	companyUUID, ok := h.parseUUID(w, r)
	if !ok {
		return
	}
	var req UpdateLimitsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	view, err := h.svc.UpdateLimits(r.Context(), companyUUID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, LimitsResponse{
		Plan:         string(view.Limits.Plan),
		PlanName:     view.Limits.PlanName,
		MaxUsers:     view.Limits.MaxUsers,
		MaxLocations: view.Limits.MaxLocations,
		MaxItems:     view.Limits.MaxItems,
		Usage: UsageResponse{
			Users:     view.Usage.Users,
			Locations: view.Usage.Locations,
			Items:     view.Usage.Items,
		},
		Features:            view.Limits.Features,
		IsUsersOverride:     view.Limits.UsersIsOverride,
		IsLocationsOverride: view.Limits.LocationsIsOverride,
		IsItemsOverride:     view.Limits.ItemsIsOverride,
	})
}
