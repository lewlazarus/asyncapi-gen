package diag

// Code is a stable diagnostic code. Never renumber or reuse a code.
type Code string

// Configuration (AG1xxx).
const (
	ConfigNotFound          Code = "AG1001"
	ConfigInvalid           Code = "AG1002"
	ConfigVersion           Code = "AG1003"
	PrefixInvalid           Code = "AG1004"
	PrefixReserved          Code = "AG1005"
	ServiceNameInvalid      Code = "AG1006"
	PatternNoPackages       Code = "AG1007"
	PackageMultipleServices Code = "AG1008"
	ProtocolNoBinding       Code = "AG1009"
	TypeOverrideKeyInvalid  Code = "AG1010"
	OutputPathCollision     Code = "AG1011"
	PackagesLoadFailed      Code = "AG1012"
)

// Annotation syntax (AG2xxx).
const (
	DirectiveSpaced         Code = "AG2001"
	DirectiveUnknown        Code = "AG2002"
	DirectiveUnattached     Code = "AG2003"
	DirectiveContext        Code = "AG2004"
	DirectiveBeforeOp       Code = "AG2005"
	DirectiveArgs           Code = "AG2006"
	DirectiveRepeated       Code = "AG2007"
	DirectiveJSON           Code = "AG2008"
	TypeRefSyntax           Code = "AG2009"
	DirectiveInBlockComment Code = "AG2010"
)

// Semantics (AG3xxx).
const (
	OperationNoMessage     Code = "AG3001"
	OperationIDDuplicate   Code = "AG3002"
	OperationIDRequired    Code = "AG3003"
	TypeRefUnresolved      Code = "AG3004"
	TypeRefNotType         Code = "AG3005"
	AddressInvalid         Code = "AG3006"
	AddressWildcardSend    Code = "AG3007"
	ParamUnknown           Code = "AG3008"
	ParamConflict          Code = "AG3009"
	BindingDirectiveAction Code = "AG3010"
	ChannelIDCollision     Code = "AG3011"
	MessageNameCollision   Code = "AG3012"
	ServiceNoOperations    Code = "AG3013"
	TypeRefUnsupported     Code = "AG3014"
	AddressRefUnresolved   Code = "AG3015"
	AddressRefNotValue     Code = "AG3016"
	AddressRefVarNotConst  Code = "AG3017"
	AddressRefNotString    Code = "AG3018"
	AddressVerbInvalid     Code = "AG3019"
	AddressVerbsMixed      Code = "AG3020"
	AddressVerbUnnamed     Code = "AG3021"
)

// Schema mapping (AG4xxx).
const (
	TypeUnsupported        Code = "AG4001"
	InterfaceAny           Code = "AG4002"
	MarshalerAny           Code = "AG4003"
	MapKeyUnsupported      Code = "AG4004"
	ComponentNameCollision Code = "AG4005"
	KeywordIncompatible    Code = "AG4006"
	HeaderNotString        Code = "AG4007"
	EnumValueMismatch      Code = "AG4008"
	HeadersNotStruct       Code = "AG4009"
)

// Output (AG5xxx).
const (
	DocumentInvalid Code = "AG5001"
	ExampleInvalid  Code = "AG5002"
	OutputWrite     Code = "AG5003"
	CheckOutOfDate  Code = "AG5004"
	CheckMissing    Code = "AG5005"
	ValidateInvalid Code = "AG5006"
)

var warnings = map[Code]bool{
	DirectiveSpaced:         true,
	DirectiveUnattached:     true,
	DirectiveInBlockComment: true,
	ServiceNoOperations:     true,
	AddressVerbUnnamed:      true,
	InterfaceAny:            true,
	MarshalerAny:            true,
	HeaderNotString:         true,
}

// DefaultSeverity returns the severity defined for the code in 06-diagnostics.
func (c Code) DefaultSeverity() Severity {
	if warnings[c] {
		return Warning
	}
	return Error
}
