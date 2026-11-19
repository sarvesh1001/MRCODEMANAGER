package notifications

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrNotificationNotFound = apperr.NotFound("NOTIFICATION_NOT_FOUND", "notification not found")
	ErrDeviceNotFound       = apperr.NotFound("DEVICE_NOT_FOUND", "active bound device not found for this user")
)
