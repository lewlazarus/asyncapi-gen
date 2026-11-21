// Package users implements the users service.
package users

import (
	"context"
	"encoding/json"

	"example.com/shop/contracts/events"
)

// Publisher publishes user events.
type Publisher struct{}

// PublishUserCreated notifies other services that a user was created.
//
//asyncapi:operation send users.created
//asyncapi:message events.UserCreated
func (p *Publisher) PublishUserCreated(ctx context.Context, e events.UserCreated) error {
	_, err := json.Marshal(e)
	return err
}
