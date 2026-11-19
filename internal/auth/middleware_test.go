package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

type stubLocationChecker struct {
	active bool
	level  string
	found  bool
}

func (s stubLocationChecker) IsLocationActiveInCompany(_ context.Context, _, _ int64) (bool, error) {
	return s.active, nil
}

func (s stubLocationChecker) GetEmployeeLocationAccessLevel(_ context.Context, _ int64, _ uuid.UUID, _ int64) (string, bool, error) {
	return s.level, s.found, nil
}

type stubSubChecker struct {
	state *CompanySubscriptionState
}

func (s stubSubChecker) GetCompanySubscriptionState(_ context.Context, _ int64) (*CompanySubscriptionState, error) {
	return s.state, nil
}

func TestRequireDeviceMatch(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := RequireDeviceMatch(okHandler)

	actor := Actor{Kind: ActorKindCompanyUser, UserID: uuid.New(), CompanyID: 4, CompanyUUID: uuid.New(), DeviceID: "dev-1"}

	req := httptest.NewRequest(http.MethodGet, "/test", nil).WithContext(WithActor(context.Background(), actor))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing device header: got %d want 400", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/test", nil).WithContext(WithActor(context.Background(), actor))
	req2.Header.Set("X-Device-ID", "dev-other")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("device mismatch: got %d want 401", rec2.Code)
	}

	req3 := httptest.NewRequest(http.MethodGet, "/test", nil).WithContext(WithActor(context.Background(), actor))
	req3.Header.Set("X-Device-ID", "dev-1")
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("matching device: got %d want 200", rec3.Code)
	}
}

func TestRequireLocationAccess(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := LocationContextFromContext(r.Context()); !ok {
			t.Fatal("missing LocationContext in request ctx")
		}
		w.WriteHeader(http.StatusOK)
	})

	// Primary scope: only location 6 allowed, ALL denied.
	h := RequireLocationAccess(stubLocationChecker{active: true})(okHandler)
	primaryActor := Actor{Kind: ActorKindCompanyUser, UserID: uuid.New(), CompanyID: 4, PrimaryLocationID: 6, LocationScope: LocationScopePrimary}

	req := httptest.NewRequest(http.MethodGet, "/items", nil).WithContext(WithActor(context.Background(), primaryActor))
	req.Header.Set("X-Location-ID", "ALL")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ALL with primary scope: got %d want 403", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/issues", nil).WithContext(WithActor(context.Background(), primaryActor))
	req2.Header.Set("X-Location-ID", "6")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("primary loc 6 write: got %d want 200", rec2.Code)
	}

	// Selected scope with view-only access: GET ok, POST 403.
	hSel := RequireLocationAccess(stubLocationChecker{active: true, level: AccessLevelView, found: true})(okHandler)
	selActor := Actor{Kind: ActorKindCompanyUser, UserID: uuid.New(), CompanyID: 4, LocationScope: LocationScopeSelected}

	reqGet := httptest.NewRequest(http.MethodGet, "/items", nil).WithContext(WithActor(context.Background(), selActor))
	reqGet.Header.Set("X-Location-ID", "7")
	recGet := httptest.NewRecorder()
	hSel.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("selected view GET: got %d want 200", recGet.Code)
	}

	reqPost := httptest.NewRequest(http.MethodPost, "/issues", nil).WithContext(WithActor(context.Background(), selActor))
	reqPost.Header.Set("X-Location-ID", "7")
	recPost := httptest.NewRecorder()
	hSel.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusForbidden {
		t.Fatalf("selected view POST: got %d want 403", recPost.Code)
	}
}

func TestRequireUsableSubscription(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	actor := Actor{Kind: ActorKindCompanyUser, UserID: uuid.New(), CompanyID: 4}
	future := time.Now().UTC().Add(24 * time.Hour)

	// Past due: GET allowed with warning header, POST blocked with 402.
	hPastDue := RequireUsableSubscription(stubSubChecker{
		state: &CompanySubscriptionState{Status: "past_due", GracePeriodEndsAt: &future},
	})(okHandler)

	reqGet := httptest.NewRequest(http.MethodGet, "/items", nil).WithContext(WithActor(context.Background(), actor))
	recGet := httptest.NewRecorder()
	hPastDue.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK || recGet.Header().Get("X-Subscription-Warning") != "past_due" {
		t.Fatalf("past_due GET: code=%d warn=%q", recGet.Code, recGet.Header().Get("X-Subscription-Warning"))
	}

	reqPost := httptest.NewRequest(http.MethodPost, "/issues", nil).WithContext(WithActor(context.Background(), actor))
	recPost := httptest.NewRecorder()
	hPastDue.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusPaymentRequired {
		t.Fatalf("past_due POST: got %d want 402", recPost.Code)
	}

	// Expired: GET blocked with 402.
	hExpired := RequireUsableSubscription(stubSubChecker{
		state: &CompanySubscriptionState{Status: "expired"},
	})(okHandler)
	reqExp := httptest.NewRequest(http.MethodGet, "/items", nil).WithContext(WithActor(context.Background(), actor))
	recExp := httptest.NewRecorder()
	hExpired.ServeHTTP(recExp, reqExp)
	if recExp.Code != http.StatusPaymentRequired {
		t.Fatalf("expired GET: got %d want 402", recExp.Code)
	}
}
