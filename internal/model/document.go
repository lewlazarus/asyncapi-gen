package model

import (
	"encoding/json"

	"github.com/lewlazarus/asyncapi-gen/internal/diag"
)

// Document is one AsyncAPI document (one service).
type Document struct {
	ID                 string
	Info               Info
	Servers            []Server
	DefaultContentType string
	Channels           []*Channel   // sorted by ID
	Operations         []*Operation // sorted by ID
	Messages           []*Message   // sorted by Name
	Schemas            []*Component // sorted by Name
}

// Info is the AsyncAPI info object.
type Info struct {
	Title, Version, Description, TermsOfService string
	Contact                                     *Contact
	License                                     *License
	Tags                                        []Tag
}

// Contact is the AsyncAPI contact object.
type Contact struct{ Name, URL, Email string }

// License is the AsyncAPI license object.
type License struct{ Name, URL string }

// Tag is the AsyncAPI tag object.
type Tag struct{ Name, Description string }

// Server is a named AsyncAPI server.
type Server struct {
	Name, Host, Protocol, ProtocolVersion, Pathname, Title, Summary, Description string
}

// Channel is an AsyncAPI channel.
type Channel struct {
	ID          string
	Address     *string    // nil renders `address: null` (dynamic reply channel)
	Messages    []*Message // sorted by Name
	Description string
	Parameters  []Parameter // sorted by Name
}

// Parameter is a channel parameter.
type Parameter struct{ Name, Description string }

// Operation is an AsyncAPI operation.
type Operation struct {
	ID          string
	Action      string
	Channel     *Channel
	Summary     string
	Description string
	Tags        []string
	Bindings    []Binding // sorted by Protocol
	Messages    []*Message

	ReplyChannel  *Channel
	ReplyMessages []*Message

	Extensions []Extension // x-* keys; rendered sorted by key
}

// Binding is a protocol binding object with ordered fields.
type Binding struct {
	Protocol string
	Fields   []Field
}

// Field is an ordered key/value pair.
type Field struct{ Key, Value string }

// Message is an AsyncAPI message.
type Message struct {
	Name        string
	Title       string
	Summary     string
	ContentType string // empty when equal to the document default
	Headers     *Schema
	Payload     *Schema
	Examples    []json.RawMessage // payload examples
	ExamplePos  []diag.Pos        // parallel to Examples
}
