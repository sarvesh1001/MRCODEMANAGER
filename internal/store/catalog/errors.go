package catalog

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrCategoryNotFound        = apperr.NotFound("CATEGORY_NOT_FOUND", "category not found")
	ErrCategoryDuplicate       = apperr.Conflict("CATEGORY_DUPLICATE", "category name already exists")
	ErrVendorNotFound          = apperr.NotFound("VENDOR_NOT_FOUND", "vendor not found")
	ErrVendorDuplicate         = apperr.Conflict("VENDOR_DUPLICATE", "vendor name already exists")
	ErrCostCenterDuplicate     = apperr.Conflict("COST_CENTER_DUPLICATE", "cost center with this type and name already exists")
	ErrPersonNotFound          = apperr.NotFound("PERSON_NOT_FOUND", "person not found")
	ErrPersonUserAlreadyLinked = apperr.Conflict("PERSON_USER_ALREADY_LINKED", "this user is already linked to another person in this company")
	ErrEmployeeNotFound        = apperr.NotFound("EMPLOYEE_NOT_FOUND", "user is not an active employee of this company")
	ErrItemNotFound            = apperr.NotFound("ITEM_NOT_FOUND", "item not found")
	ErrItemDuplicateName       = apperr.Conflict("ITEM_DUPLICATE_NAME", "item name already exists")
	ErrItemDuplicateQR         = apperr.Conflict("ITEM_DUPLICATE_QR", "qr_token already in use")
	ErrSelfParent              = apperr.Validation("INVALID_PARENT", "an entity cannot be its own parent")
	ErrNoFieldsToUpdate        = apperr.Validation("NO_FIELDS_TO_UPDATE", "at least one field must be provided")
	ErrCostCenterNotFound      = apperr.NotFound("COST_CENTER_NOT_FOUND", "cost center not found")
)
