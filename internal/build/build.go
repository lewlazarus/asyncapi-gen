// Package build turns resolved directives and mapped schemas into the
// document model of one service.
package build

import (
	"go/types"
	"slices"
	"strings"

	"github.com/lewlazarus/asyncapi-gen/internal/binding"
	"github.com/lewlazarus/asyncapi-gen/internal/config"
	"github.com/lewlazarus/asyncapi-gen/internal/diag"
	"github.com/lewlazarus/asyncapi-gen/internal/directive"
	"github.com/lewlazarus/asyncapi-gen/internal/loader"
	"github.com/lewlazarus/asyncapi-gen/internal/model"
	"github.com/lewlazarus/asyncapi-gen/internal/resolve"
	"github.com/lewlazarus/asyncapi-gen/internal/schema"
)

// Builder builds documents for the services of a loaded program.
type Builder struct {
	prog     *loader.Program
	res      *resolve.Resolver
	bindings *binding.Registry
}

// New returns a builder.
func New(prog *loader.Program, bindings *binding.Registry) *Builder {
	return &Builder{prog: prog, res: resolve.New(prog), bindings: bindings}
}

// state is the per-document build state.
type state struct {
	cfg     *config.Config
	svc     config.Service
	bind    binding.Binding
	mapper  *schema.Mapper
	ds      diag.List
	doc     *model.Document
	chans   map[string]*channel // by address ("reply:" + address for reply channels)
	chanIDs map[string]string   // channel ID → address key (detects collisions)
	msgs    map[*types.TypeName]*message
	msgList []*message
	opIDs   map[string]bool
}

type channel struct {
	model    *model.Channel
	messages map[*message]bool
	paramPos diag.Pos
}

type message struct {
	tn    *types.TypeName
	model *model.Message
	pos   diag.Pos
}

func (s *state) add(ds ...diag.Diagnostic) {
	for _, d := range ds {
		s.ds.Add(d.WithService(s.svc.Name))
	}
}

// Document builds the document of a service.
func (b *Builder) Document(svc *loader.Service) (*model.Document, diag.List) {
	cfg := b.prog.Config
	s := &state{
		cfg:     cfg,
		svc:     svc.Config,
		mapper:  schema.New(b.prog, b.res),
		chans:   map[string]*channel{},
		chanIDs: map[string]string{},
		msgs:    map[*types.TypeName]*message{},
		opIDs:   map[string]bool{},
		doc: &model.Document{
			ID:                 svc.Config.ID,
			Info:               info(svc.Config.Info),
			DefaultContentType: cfg.ContentType,
		},
	}

	// AG1009: every server protocol needs a binding.
	for _, srv := range svc.Config.Servers {
		bd, ok := b.bindings.Lookup(srv.Protocol)
		if !ok {
			s.add(diag.New(diag.ProtocolNoBinding, svc.Config.Pos, "server %q uses protocol %q, which has no binding; supported: %s", srv.Name, srv.Protocol, b.protocols()))
			continue
		}
		if s.bind == nil {
			s.bind = bd
		}
		s.doc.Servers = append(s.doc.Servers, model.Server(srv))
	}
	if s.bind == nil {
		s.bind = b.bindings.Default()
	}

	ops, ds := b.res.Operations(svc)
	s.add(ds...)
	for _, op := range ops {
		s.operation(op)
	}
	for _, m := range s.msgList {
		s.messageMeta(m)
	}
	s.doc.Schemas = s.mapper.Finalize()
	s.add(s.mapper.Diagnostics()...)
	s.nameMessages()
	s.finish()
	return s.doc, s.ds
}

func (b *Builder) protocols() string {
	var ps []string
	for _, d := range []string{"nats"} {
		if _, ok := b.bindings.Lookup(d); ok {
			ps = append(ps, d)
		}
	}
	return strings.Join(ps, ", ")
}

func info(i config.Info) model.Info {
	out := model.Info{Title: i.Title, Version: i.Version, Description: i.Description, TermsOfService: i.TermsOfService}
	if i.Contact != nil {
		out.Contact = &model.Contact{Name: i.Contact.Name, URL: i.Contact.URL, Email: i.Contact.Email}
	}
	if i.License != nil {
		out.License = &model.License{Name: i.License.Name, URL: i.License.URL}
	}
	for _, t := range i.Tags {
		out.Tags = append(out.Tags, model.Tag{Name: t.Name, Description: t.Description})
	}
	return out
}

// operation adds one resolved operation.
func (s *state) operation(op resolve.Operation) {
	g, blk := op.Ref.Group, op.Block
	pos := blk.Operation.Pos
	prefix := s.cfg.Prefix
	params := blk.All(directive.Param)

	// Address.
	addr := op.Address
	consumed := 0
	if op.AddressRef != nil && strings.Contains(addr, "%") {
		a, n, ds, ok := printfAddress(addr, params, pos, prefix)
		s.add(ds...)
		if !ok {
			return
		}
		addr, consumed = a, n
		for _, d := range params[n:] { // more param directives than verbs
			s.add(diag.New(diag.ParamUnknown, d.Pos, "%q has more %q directives than printf verbs in %q", prefix+":"+directive.Operation, prefix+":"+directive.Param, op.Address))
		}
		params = params[:n]
	} else if op.AddressRef == nil && strings.Contains(addr, "%") {
		s.add(diag.New(diag.AddressInvalid, pos, "literal address %q contains '%%'", addr).
			WithHint("use {name} for variable parts; printf templates are only converted for @-references"))
		return
	}
	if vds := s.bind.ValidateAddress(blk.Args.Action, addr, pos); len(vds) > 0 {
		s.add(vds...)
		if vds.HasErrors() {
			return
		}
	}
	addrParams := addressParams(addr)
	paramDesc := map[string]string{}
	for i, d := range params {
		p := d.Value.(directive.ParamArgs)
		if i >= consumed && !slices.Contains(addrParams, p.Name) {
			s.add(diag.New(diag.ParamUnknown, d.Pos, "parameter %q is not in address %q", p.Name, addr))
			continue
		}
		paramDesc[p.Name] = p.Description
	}

	// Operation ID.
	id := directive.DefaultOperationID(g.Decl.Name())
	if d, ok := blk.First(directive.ID); ok {
		id = d.Value.(string)
	}
	if s.opIDs[id] {
		s.add(diag.New(diag.OperationIDDuplicate, pos, "duplicate operation ID %q in service %q", id, s.svc.Name).
			WithHint("set a unique //%s:%s", prefix, directive.ID))
		return
	}
	s.opIDs[id] = true

	ch := s.channel(addr, addr, pos)
	if ch == nil {
		return
	}
	s.mergeParams(ch, addrParams, paramDesc, pos)

	mop := &model.Operation{ID: id, Action: blk.Args.Action, Channel: ch.model}
	if d, ok := blk.First(directive.Summary); ok {
		mop.Summary = d.Value.(string)
	}
	if ds := blk.All(directive.Description); len(ds) > 0 {
		var lines []string
		for _, d := range ds {
			lines = append(lines, d.Value.(string))
		}
		mop.Description = strings.Join(lines, "\n")
	} else if len(g.Blocks) == 1 {
		mop.Description = g.Doc
	}
	for _, d := range blk.All(directive.Tags) {
		for _, t := range d.Value.([]string) {
			if !slices.Contains(mop.Tags, t) {
				mop.Tags = append(mop.Tags, t)
			}
		}
	}

	msgDirs := blk.All(directive.Message)
	for i, tn := range op.Messages {
		m := s.message(tn, msgDirs[i].Pos)
		mop.Messages = append(mop.Messages, m.model)
		ch.messages[m] = true
	}
	if len(op.Replies) > 0 {
		rch := s.channel("reply:"+addr, "", pos)
		if rch != nil {
			if rch.model.Description == "" {
				rch.model.ID = ch.model.ID + ".reply"
				rch.model.Description = s.bind.ReplyChannelDescription(addr)
			}
			replyDirs := blk.All(directive.Reply)
			for i, tn := range op.Replies {
				m := s.message(tn, replyDirs[i].Pos)
				mop.ReplyMessages = append(mop.ReplyMessages, m.model)
				rch.messages[m] = true
			}
			mop.ReplyChannel = rch.model
		}
	}

	s.add(s.bind.ApplyOperation(mop, blk, prefix)...)
	if s.cfg.Output.SourceInfo {
		if op.AddressRef != nil {
			mop.Extensions = append(mop.Extensions, model.Extension{Key: "x-go-address-const", Value: op.AddressRef.Symbol})
		}
		mop.Extensions = append(mop.Extensions, model.Extension{Key: "x-go-symbol", Value: symbol(op.Ref)})
	}
	slices.SortStableFunc(mop.Extensions, func(a, b model.Extension) int { return strings.Compare(a.Key, b.Key) })
	s.doc.Operations = append(s.doc.Operations, mop)
}

// channel returns the channel for an address key, creating it. addr is the
// rendered address; "" means a dynamic reply channel (address: null).
func (s *state) channel(key, addr string, pos diag.Pos) *channel {
	if ch := s.chans[key]; ch != nil {
		return ch
	}
	ch := &channel{model: &model.Channel{}, messages: map[*message]bool{}}
	if addr != "" {
		ch.model.ID = channelID(addr)
		ch.model.Address = &addr
		if other, ok := s.chanIDs[ch.model.ID]; ok { // AG3011
			s.add(diag.New(diag.ChannelIDCollision, pos, "addresses %q and %q map to the same channel ID %q", other, addr, ch.model.ID))
			return nil
		}
		s.chanIDs[ch.model.ID] = addr
	}
	s.chans[key] = ch
	return ch
}

// mergeParams merges parameter descriptions into a channel.
func (s *state) mergeParams(ch *channel, names []string, desc map[string]string, pos diag.Pos) {
	for _, name := range names {
		i := slices.IndexFunc(ch.model.Parameters, func(p model.Parameter) bool { return p.Name == name })
		if i < 0 {
			ch.model.Parameters = append(ch.model.Parameters, model.Parameter{Name: name, Description: desc[name]})
			continue
		}
		p := &ch.model.Parameters[i]
		switch d := desc[name]; {
		case d == "" || d == p.Description:
		case p.Description == "":
			p.Description = d
		default: // AG3009
			s.add(diag.New(diag.ParamConflict, pos, "parameter %q of channel %q has conflicting descriptions: %q and %q", name, ch.model.ID, p.Description, d))
		}
	}
}

// message returns the message of a payload type, creating it.
func (s *state) message(tn *types.TypeName, pos diag.Pos) *message {
	if m := s.msgs[tn]; m != nil {
		return m
	}
	m := &message{tn: tn, pos: pos, model: &model.Message{Payload: s.mapper.Payload(tn, pos)}}
	s.msgs[tn] = m
	s.msgList = append(s.msgList, m)
	return m
}

// messageMeta fills type-level message metadata.
func (s *state) messageMeta(m *message) {
	mm := m.model
	mm.Headers = s.mapper.Headers(m.tn)
	mm.Examples, mm.ExamplePos = s.mapper.MessageExamples(m.tn)
	g := s.mapper.Group(m.tn)
	if g == nil {
		return
	}
	if d, ok := g.First(directive.Title); ok {
		mm.Title = d.Value.(string)
	}
	if d, ok := g.First(directive.Summary); ok {
		mm.Summary = d.Value.(string)
	}
	if d, ok := g.First(directive.ContentType); ok && d.Value.(string) != s.cfg.ContentType {
		mm.ContentType = d.Value.(string)
	}
}

// nameMessages names messages after component naming and reports
// collisions (AG3012).
func (s *state) nameMessages() {
	byName := map[string]*message{}
	for _, m := range s.msgList {
		name := schemaName(m.model.Payload, m.tn)
		m.model.Name = name
		if other, ok := byName[name]; ok {
			s.add(diag.New(diag.MessageNameCollision, m.pos, "types %s and %s both produce message %q", typeString(other.tn), typeString(m.tn), name).
				WithHint("add a //%s:%s directive to one of the types", s.cfg.Prefix, directive.Name))
			continue
		}
		byName[name] = m
	}
}

func schemaName(payload *model.Schema, tn *types.TypeName) string {
	if payload != nil && payload.Ref != nil {
		return payload.Ref.Name
	}
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, tn.Name())
}

func typeString(tn *types.TypeName) string {
	if tn.Pkg() == nil {
		return tn.Name()
	}
	return tn.Pkg().Path() + "." + tn.Name()
}

// finish sorts everything.
func (s *state) finish() {
	for _, ch := range s.chans {
		for m := range ch.messages {
			ch.model.Messages = append(ch.model.Messages, m.model)
		}
		slices.SortFunc(ch.model.Messages, func(a, b *model.Message) int { return strings.Compare(a.Name, b.Name) })
		slices.SortFunc(ch.model.Parameters, func(a, b model.Parameter) int { return strings.Compare(a.Name, b.Name) })
		s.doc.Channels = append(s.doc.Channels, ch.model)
	}
	slices.SortFunc(s.doc.Channels, func(a, b *model.Channel) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(s.doc.Operations, func(a, b *model.Operation) int { return strings.Compare(a.ID, b.ID) })
	for _, m := range s.msgList {
		s.doc.Messages = append(s.doc.Messages, m.model)
	}
	slices.SortFunc(s.doc.Messages, func(a, b *model.Message) int { return strings.Compare(a.Name, b.Name) })
}

// symbol formats x-go-symbol.
func symbol(ref loader.GroupRef) string {
	d := ref.Group.Decl
	path := ref.Pkg.PkgPath
	switch d.Kind {
	case directive.MethodDecl:
		if d.RecvPtr {
			return path + ".(*" + d.Recv + ")." + d.Name()
		}
		return path + "." + d.Recv + "." + d.Name()
	case directive.InterfaceMethodDecl:
		return path + "." + d.Owner + "." + d.Name()
	}
	return path + "." + d.Name()
}
