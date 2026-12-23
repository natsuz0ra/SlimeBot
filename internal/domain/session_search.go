package domain

import "time"

// SessionSearchFilters applies to discovery and browsing across sessions.
type SessionSearchFilters struct {
	CurrentSessionID  string
	ExcludeSessionIDs []string
	Since             *time.Time
	WorkingDirectory  string
	IncludeTaskRuns   *bool
	Limit             int
}

type SessionSearchSession struct {
	SessionID        string                `json:"session_id"`
	Name             string                `json:"name"`
	Kind             string                `json:"kind"`
	WorkingDirectory string                `json:"working_directory"`
	UpdatedAt        time.Time             `json:"updated_at"`
	CreatedAt        time.Time             `json:"created_at"`
	MessageCount     int                   `json:"message_count"`
	Preview          string                `json:"preview,omitempty"`
	MatchSource      string                `json:"match_source,omitempty"`
	Match            *SessionSearchMessage `gorm:"-" json:"match,omitempty"`
	Context          *SessionSearchMessage `gorm:"-" json:"context,omitempty"`
}

// SessionSearchMessage contains display text without timeline markers.
type SessionSearchMessage struct {
	MessageID string    `json:"message_id"`
	Seq       int64     `json:"seq"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	Content   string    `json:"content"`
	Truncated bool      `json:"truncated,omitempty"`
	Anchor    bool      `json:"anchor,omitempty"`
}

type SessionSearchPage[T any] struct {
	Items   []T
	Total   int
	HasMore bool
}

type SessionContentMatch struct {
	MessageID  string    `json:"messageId"`
	Seq        int64     `json:"seq"`
	Role       string    `json:"role"`
	Snippet    string    `json:"snippet"`
	CreatedAt  time.Time `json:"createdAt"`
	MatchCount int       `json:"matchCount"`
}

type SessionContentSearch struct {
	Matches []SessionContentMatch `json:"matches"`
	Total   int                   `json:"total"`
}
