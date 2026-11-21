// Package subjects declares NATS subjects used by the orders service.
package subjects

const prefix = "orders"

const (
	// OrderCreated is published when an order is placed.
	OrderCreated = prefix + ".created"
	// OrderStatus is formatted with the order ID: fmt.Sprintf(OrderStatus, id).
	OrderStatus = prefix + ".%s.status"
)
