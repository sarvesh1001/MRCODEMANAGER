package auth

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestJWTService_PlatformAdminAndCompanyUser(t *testing.T) {
	svc, err := NewJWTService("test-secret-32-chars-minimum-ok!", 15*time.Minute, 24*time.Hour)
	if err != nil {
		t.Fatalf("NewJWTService: %v", err)
	}

	adminID := uuid.New()
	tok, jti, _, err := svc.CreateAccessToken(CreateAccessTokenInput{
		SessionType: SessionTypePlatformAdmin,
		ActorID:     adminID,
		Username:    "ops1",
		RoleName:    "operations",
		RoleType:    RoleTypeElevated,
		DeviceID:    "web-admin-1",
		Mask:        PermPlatformCompanyView | PermPlatformAuditView,
	})
	if err != nil {
		t.Fatalf("CreateAccessToken admin: %v", err)
	}

	claims, err := svc.ValidateAccessToken(tok)
	if err != nil {
		t.Fatalf("ValidateAccessToken admin: %v", err)
	}
	if claims.ID != jti.String() {
		t.Fatalf("jti mismatch: got %s want %s", claims.ID, jti)
	}

	actor, err := ClaimsToActor(claims)
	if err != nil {
		t.Fatalf("ClaimsToActor admin: %v", err)
	}
	if !actor.IsPlatformAdmin() || actor.AdminID != adminID {
		t.Fatalf("unexpected admin actor: %+v", actor)
	}
	if !actor.Mask.Has(PermPlatformCompanyView) || actor.Mask.Has(PermPlatformCompanyClose) {
		t.Fatalf("unexpected admin mask: %b", actor.Mask)
	}

	userID := uuid.New()
	compUUID := uuid.New()
	userTok, _, _, err := svc.CreateAccessToken(CreateAccessTokenInput{
		SessionType:       SessionTypeCompanyUser,
		ActorID:           userID,
		Username:          "ynr_owner",
		RoleName:          "owner",
		CompanyID:         4,
		CompanyUUID:       compUUID,
		DeviceID:          "android-pixel-7",
		Mask:              MaskStoreAll,
		PrimaryLocationID: 6,
		LocationScope:     LocationScopeAll,
	})
	if err != nil {
		t.Fatalf("CreateAccessToken user: %v", err)
	}

	uClaims, err := svc.ValidateAccessToken(userTok)
	if err != nil {
		t.Fatalf("ValidateAccessToken user: %v", err)
	}
	uActor, err := ClaimsToActor(uClaims)
	if err != nil {
		t.Fatalf("ClaimsToActor user: %v", err)
	}
	if !uActor.IsCompanyUser() || uActor.CompanyID != 4 || uActor.CompanyUUID != compUUID || uActor.PrimaryLocationID != 6 {
		t.Fatalf("unexpected user actor: %+v", uActor)
	}
}

func TestJWTService_RejectsTamperedAndExpired(t *testing.T) {
	svc, _ := NewJWTService("secret-1", 15*time.Minute, 24*time.Hour)
	other, _ := NewJWTService("secret-2", 15*time.Minute, 24*time.Hour)

	tok, _, _, err := svc.CreateAccessToken(CreateAccessTokenInput{
		SessionType: SessionTypePlatformAdmin,
		ActorID:     uuid.New(),
		DeviceID:    "dev-1",
	})
	if err != nil {
		t.Fatalf("CreateAccessToken: %v", err)
	}
	if _, err := other.ValidateAccessToken(tok); err == nil {
		t.Fatal("expected error validating token with wrong secret")
	}

	expiredSvc := &JWTService{
		secret:     []byte("secret-1"),
		accessTTL:  -1 * time.Minute,
		refreshTTL: 24 * time.Hour,
	}
	expTok, _, _, err := expiredSvc.CreateAccessToken(CreateAccessTokenInput{
		SessionType: SessionTypePlatformAdmin,
		ActorID:     uuid.New(),
		DeviceID:    "dev-1",
	})
	if err != nil {
		t.Fatalf("CreateAccessToken expired: %v", err)
	}
	if _, err := svc.ValidateAccessToken(expTok); err == nil {
		t.Fatal("expected error for expired token")
	}

	chain := NewChainAuthenticator(NewJWTAuthenticator(svc, nil), NewDevAuthenticator("development", uuid.New(), nil))
	if _, err := chain.Authenticate(context.Background(), tok); err != nil {
		t.Fatalf("chain valid JWT failed: %v", err)
	}
	if _, err := chain.Authenticate(context.Background(), DevSuperAdminToken); err != nil {
		t.Fatalf("chain dev token failed: %v", err)
	}
}
