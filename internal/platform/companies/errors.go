package companies

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrCompanyNotFound         = apperr.NotFound("COMPANY_NOT_FOUND", "company not found")
	ErrCompanyDuplicateSlug    = apperr.Conflict("COMPANY_DUPLICATE_SLUG", "slug already in use")
	ErrCompanyDuplicateName    = apperr.Conflict("COMPANY_DUPLICATE_NAME", "company name already in use")
	ErrInvalidStatusTransition = apperr.Validation("INVALID_STATUS_TRANSITION", "cannot transition to this status")
	ErrStatusChanged           = apperr.Conflict("STATUS_CHANGED", "company status changed concurrently, retry")
	ErrLocationNotFound        = apperr.NotFound("LOCATION_NOT_FOUND", "location not found")
	ErrNoFieldsToUpdate        = apperr.Validation("NO_FIELDS_TO_UPDATE", "at least one field is required")
	ErrOwnerPasswordRequired   = apperr.Validation("OWNER_PASSWORD_REQUIRED",
		"owner password is required when creating a new user")
	ErrOwnerNotFound         = apperr.NotFound("OWNER_NOT_FOUND", "active company owner not found")
	ErrOwnerUsernameTaken    = apperr.Conflict("OWNER_USERNAME_TAKEN", "username already exists")
	ErrOwnerUsernameRequired = apperr.Validation("OWNER_USERNAME_REQUIRED",
		"username is required when the phone number is not yet registered")
	ErrOwnerUsernameMismatch = apperr.Conflict("OWNER_USERNAME_MISMATCH",
		"phone is registered under a different username")
	ErrCompanyUserNotFound = apperr.NotFound("COMPANY_USER_NOT_FOUND", "user not found in this company")

	ErrOwnerPhoneTaken       = apperr.Conflict("OWNER_PHONE_TAKEN", "phone number already registered")
	ErrLocationDuplicateCode = apperr.Conflict("LOCATION_DUPLICATE_CODE", "location code already exists for this branch")
	ErrLocationDuplicateName = apperr.Conflict("LOCATION_DUPLICATE_NAME", "location name already exists for this company")
)
