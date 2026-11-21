// Package users implements the users service.
package users

import "context"

// GetUserRequest asks for a single user.
type GetUserRequest struct {
	UserID string `json:"user_id"`
}

// GetUserResponse is the reply to GetUserRequest.
type GetUserResponse struct {
	UserID string `json:"user_id"`
	Email  string `json:"email,omitempty"`
	// Error is set when the lookup failed.
	Error *string `json:"error"`
}

// Service answers user requests.
type Service struct{}

// HandleGetUser answers user lookups.
//
//asyncapi:operation receive users.get
//asyncapi:message GetUserRequest
//asyncapi:reply GetUserResponse
//asyncapi:nats.queue users
func (s *Service) HandleGetUser(ctx context.Context, req GetUserRequest) (GetUserResponse, error) {
	return GetUserResponse{UserID: req.UserID}, nil
}
