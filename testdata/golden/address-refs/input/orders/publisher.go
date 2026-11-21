// Package orders implements the orders service.
package orders

import (
	"context"
	"fmt"

	"example.com/orders/subjects"
)

// OrderCreated is emitted when an order is placed.
type OrderCreated struct {
	OrderID string `json:"order_id"`
}

// OrderStatusChanged is emitted when an order changes status.
type OrderStatusChanged struct {
	OrderID string `json:"order_id"`
	Status  string `json:"status"`
}

// Publisher publishes order events.
type Publisher struct{}

// PublishOrderCreated announces a new order.
//
//asyncapi:operation send @subjects.OrderCreated
//asyncapi:message OrderCreated
func (p *Publisher) PublishOrderCreated(ctx context.Context, e OrderCreated) error {
	_ = subjects.OrderCreated
	return nil
}

// PublishStatus announces an order status change.
//
//asyncapi:operation send @subjects.OrderStatus
//asyncapi:param orderId Order identifier
//asyncapi:message OrderStatusChanged
func (p *Publisher) PublishStatus(ctx context.Context, e OrderStatusChanged) error {
	_ = fmt.Sprintf(subjects.OrderStatus, e.OrderID)
	return nil
}
