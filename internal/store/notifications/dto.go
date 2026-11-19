package notifications

type ListFilter struct {
	UnreadOnly bool
	Type       string
	Limit      int
	Offset     int
}

type ListResponse struct {
	Items       []*Notification `json:"items"`
	UnreadCount int64           `json:"unread_count"`
	Total       int64           `json:"total"`
	Limit       int             `json:"limit"`
	Offset      int             `json:"offset"`
	HasNext     bool            `json:"has_next"`
	HasPrevious bool            `json:"has_previous"`
}

type RegisterPushTokenRequest struct {
	PushToken string `json:"push_token"`
	DeviceID  string `json:"device_id,omitempty"`
}
