// Package nats implements the NATS binding.
package nats

import (
	"fmt"

	"github.com/lewlazarus/asyncapi-gen/internal/directive"
)

// Directive names contributed by the NATS binding.
const (
	DirectiveQueue  = "nats.queue"
	DirectiveStream = "nats.stream"
)

// maxQueueLen is the NATS operation binding limit for queue names.
const maxQueueLen = 255

// Directives returns the NATS-specific directive specs.
func Directives() []directive.Spec {
	return []directive.Spec{
		{Name: DirectiveQueue, Contexts: directive.OperationContext, Args: directive.ArgWord, Check: checkQueue},
		{Name: DirectiveStream, Contexts: directive.OperationContext, Args: directive.ArgWord},
	}
}

func checkQueue(s string) string {
	if len(s) > maxQueueLen {
		return fmt.Sprintf("is longer than %d characters", maxQueueLen)
	}
	return ""
}
