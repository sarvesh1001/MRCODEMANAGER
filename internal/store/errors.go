package store

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrUserNotFound               = apperr.NotFound("STORE_USER_NOT_FOUND", "employee not found in this company")
	ErrEmployeeAlreadyExists      = apperr.Conflict("EMPLOYEE_ALREADY_EXISTS", "user is already an employee of this company")
	ErrUsernameTaken              = apperr.Conflict("USERNAME_TAKEN", "username already exists")
	ErrUsernameMismatch           = apperr.Conflict("USERNAME_MISMATCH", "phone is registered under a different username")
	ErrUsernameRequired           = apperr.Validation("USERNAME_REQUIRED", "username is required for a new user")
	ErrPasswordRequired           = apperr.Validation("PASSWORD_REQUIRED", "password is required for a new user")
	ErrRoleNotFound               = apperr.NotFound("ROLE_NOT_FOUND", "company role not found")
	ErrRoleDuplicate              = apperr.Conflict("ROLE_DUPLICATE", "role name already exists in this company")
	ErrSystemRoleImmutable        = apperr.Forbidden("SYSTEM_ROLE_IMMUTABLE", "system roles cannot be modified")
	ErrCannotAssignOwner          = apperr.Forbidden("CANNOT_ASSIGN_OWNER", "owner role cannot be assigned via store API")
	ErrInsufficientRoleLevel      = apperr.Forbidden("INSUFFICIENT_ROLE_LEVEL", "cannot manage a user or role at equal or higher level than your own")
	ErrCannotDeactivateSelf       = apperr.Forbidden("CANNOT_DEACTIVATE_SELF", "cannot deactivate your own account")
	ErrPermissionEscalation       = apperr.Forbidden("PERMISSION_ESCALATION", "cannot grant permissions you do not hold or platform permissions")
	ErrUserMultiCompanyResetBlock = apperr.Conflict("USER_BELONGS_TO_MULTIPLE_COMPANIES", "user belongs to multiple companies; ask platform admin to reset password")
	ErrLocationNotFound           = apperr.NotFound("LOCATION_NOT_FOUND", "location not found in this company")
	ErrLocationDuplicateCode      = apperr.Conflict("LOCATION_DUPLICATE_CODE", "location code already exists for this branch")
	ErrLocationDuplicateName      = apperr.Conflict("LOCATION_DUPLICATE_NAME", "location name already exists in this company")
	ErrLocationLimitReached       = apperr.Conflict("LOCATION_LIMIT_REACHED", "godown limit reached; pay ₹500/month per additional godown to add more")
)
