// Package billing implements the billing service.
package billing

import (
	"context"

	"example.com/shop/contracts/events"
)

// Handler consumes user events.
type Handler struct{}

// OnUserCreated creates a billing account for every new user.
//
//asyncapi:operation receive users.created
//asyncapi:message events.UserCreated
//asyncapi:nats.queue billing
func (h *Handler) OnUserCreated(ctx context.Context, e events.UserCreated) error {
	return nil
}
