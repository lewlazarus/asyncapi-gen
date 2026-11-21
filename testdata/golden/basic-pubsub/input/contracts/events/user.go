// Package events contains event contracts shared between services.
package events

import "time"

// UserCreated is emitted after a user account is created.
//
//asyncapi:example {"user_id":"u_123","email":"ann@example.com","plan":"free","created_at":"2026-01-02T15:04:05Z"}
type UserCreated struct {
	// UserID is the unique user identifier.
	UserID string `json:"user_id"`
	// Email is the primary e-mail address.
	//asyncapi:format email
	Email string `json:"email"`
	// Plan is the subscription plan.
	Plan Plan `json:"plan"`
	// Referrer is the referring user, if any.
	Referrer  *string   `json:"referrer,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	internal  string
}

// Plan is a subscription plan.
type Plan string

const (
	PlanFree Plan = "free"
	PlanPro  Plan = "pro"
)
