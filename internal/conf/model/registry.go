package model

import (
	"reflect"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

// ItemKind is a catalogue statement form: its keyword and whether it is the
// block form.
type ItemKind struct {
	Keyword string
	Block   bool
}

func stmt(kws ...string) []ItemKind  { return kinds(false, kws) }
func block(kws ...string) []ItemKind { return kinds(true, kws) }

func kinds(b bool, kws []string) []ItemKind {
	out := make([]ItemKind, len(kws))
	for i, k := range kws {
		out[i] = ItemKind{Keyword: k, Block: b}
	}
	return out
}

// dedicatedItems maps each item type with fixed keywords to the catalogue
// statements it models. Verbatim and FreeComment model none.
var dedicatedItems = []struct {
	proto Item
	keys  []ItemKind
}{
	{(*Option)(nil), stmt("option", "supersede", "default", "prepend", "append", "send")},
	// OptionDefinition and OptionSpace share "option" with Option; they
	// add no keyword, and TestOptionDefinitionsGlobalOnly pins their
	// placement instead.
	{(*OptionDefinition)(nil), nil},
	{(*OptionSpace)(nil), nil},
	{(*Range)(nil), stmt("range")},
	{(*Hardware)(nil), stmt("hardware")},
	{(*FixedAddress)(nil), stmt("fixed-address")},
	{(*HostIdentifier)(nil), stmt("host-identifier option")},
	{(*ClassExpr)(nil), stmt("match", "match if", "spawn with")},
	{(*Set)(nil), stmt("set", "define")},
	{(*Unset)(nil), stmt("unset")},
	{(*Eval)(nil), stmt("eval")},
	{(*Log)(nil), stmt("log")},
	{(*Return)(nil), stmt("return")},
	{(*Break)(nil), stmt("break")},
	{(*Add)(nil), stmt("add")},
	{(*If)(nil), block("if", "elsif", "else")},
	{(*Switch)(nil), block("switch")},
	{(*Case)(nil), stmt("case")},
	{(*SwitchDefault)(nil), stmt("default")},
	{(*On)(nil), block("on")},
	{(*Define)(nil), block("define")},
	{(*SharedNetwork)(nil), block("shared-network")},
	{(*Subnet)(nil), block("subnet")},
	{(*Pool)(nil), block("pool")},
	{(*Group)(nil), block("group")},
	{(*Host)(nil), block("host")},
	{(*Class)(nil), block("class", "vendor-class", "user-class")},
	{(*Subclass)(nil), append(block("subclass"), stmt("subclass")...)},
	{(*Key)(nil), block("key")},
	{(*Zone)(nil), block("zone")},
	{(*FailoverPeer)(nil), block("failover peer")},
	{(*Verbatim)(nil), nil},
	{(*FreeComment)(nil), nil},
}

// Shape is the argument shape of a Param or Permit keyword: which Value
// types its Args hold.
type Shape uint8

// Argument shapes.
const (
	ShapeNone           Shape = iota // no arguments
	ShapeFlag                        // one Flag
	ShapeInteger                     // one Integer
	ShapeLeaseTime                   // one LeaseTime
	ShapeText                        // one Text
	ShapeIdentifier                  // one Identifier
	ShapeEnum                        // one Enum (the catalogue checks the set)
	ShapeHex                         // one HexData or Text
	ShapeAddrOrHost                  // one Addr or HostName
	ShapeAddrOrHostList              // zero or more Addr or HostName
	ShapeSecret                      // one Secret
	ShapeDate                        // one Date
	ShapeDecimal                     // one Integer, read as dhcpd's atoi reads a NUMBER: decimal digits only
)

type paramSpec struct {
	shape Shape
	exec  bool // also accepted in an executable body (catalogue inBody)
}

// paramTable lists every keyword Param models, with its argument shape. It
// holds exactly the parameters, simple declarations and substatements that
// the catalogue accepts somewhere and that have no dedicated item type;
// the catalogue's grammars (Args) are the reference for the shapes.
var paramTable = map[string]paramSpec{
	// Parameters.
	"abandon-lease-time":               {shape: ShapeLeaseTime},
	"adaptive-lease-time-threshold":    {shape: ShapeInteger},
	"allow-booting":                    {shape: ShapeFlag},
	"allow-bootp":                      {shape: ShapeFlag},
	"always-broadcast":                 {shape: ShapeFlag},
	"always-reply-rfc1048":             {shape: ShapeFlag},
	"authoritative":                    {shape: ShapeNone},
	"boot-unknown-clients":             {shape: ShapeFlag},
	"check-secs-byte-order":            {shape: ShapeFlag},
	"client-updates":                   {shape: ShapeFlag},
	"ddns-domainname":                  {shape: ShapeText},
	"ddns-dual-stack-mixed-mode":       {shape: ShapeFlag},
	"ddns-guard-id-must-match":         {shape: ShapeFlag},
	"ddns-hostname":                    {shape: ShapeText},
	"ddns-local-address4":              {shape: ShapeAddrOrHost},
	"ddns-other-guard-is-dynamic":      {shape: ShapeFlag},
	"ddns-rev-domainname":              {shape: ShapeText},
	"ddns-ttl":                         {shape: ShapeLeaseTime},
	"ddns-update-style":                {shape: ShapeEnum},
	"ddns-updates":                     {shape: ShapeFlag},
	"declines":                         {shape: ShapeFlag},
	"default-lease-time":               {shape: ShapeLeaseTime},
	"delayed-ack":                      {shape: ShapeInteger},
	"dhcp-cache-threshold":             {shape: ShapeInteger},
	"do-forward-updates":               {shape: ShapeFlag},
	"do-reverse-updates":               {shape: ShapeFlag},
	"dont-use-fsync":                   {shape: ShapeFlag},
	"duplicates":                       {shape: ShapeFlag},
	"dynamic-bootp-lease-cutoff":       {shape: ShapeLeaseTime},
	"dynamic-bootp-lease-length":       {shape: ShapeInteger},
	"echo-client-id":                   {shape: ShapeFlag},
	"filename":                         {shape: ShapeText},
	"fqdn-reply":                       {shape: ShapeFlag},
	"get-lease-hostnames":              {shape: ShapeFlag},
	"ignore-client-uids":               {shape: ShapeFlag},
	"infinite-is-reserved":             {shape: ShapeFlag},
	"lease-file-name":                  {shape: ShapeText},
	"leasequery":                       {shape: ShapeFlag},
	"limited-broadcast-address":        {shape: ShapeAddrOrHost},
	"local-address":                    {shape: ShapeAddrOrHost},
	"local-port":                       {shape: ShapeInteger},
	"log-facility":                     {shape: ShapeEnum},
	"log-threshold-high":               {shape: ShapeInteger},
	"log-threshold-low":                {shape: ShapeInteger},
	"max-ack-delay":                    {shape: ShapeInteger},
	"max-lease-time":                   {shape: ShapeLeaseTime},
	"min-lease-time":                   {shape: ShapeLeaseTime},
	"min-secs":                         {shape: ShapeInteger},
	"next-server":                      {shape: ShapeAddrOrHost},
	"omapi-key":                        {shape: ShapeIdentifier},
	"omapi-port":                       {shape: ShapeInteger},
	"one-lease-per-client":             {shape: ShapeFlag},
	"pid-file-name":                    {shape: ShapeText},
	"ping-check":                       {shape: ShapeFlag},
	"ping-cltt-secs":                   {shape: ShapeLeaseTime},
	"ping-timeout":                     {shape: ShapeLeaseTime},
	"ping-timeout-ms":                  {shape: ShapeLeaseTime},
	"remote-port":                      {shape: ShapeInteger},
	"server-id-check":                  {shape: ShapeFlag},
	"server-name":                      {shape: ShapeText},
	"site-option-space":                {shape: ShapeHex},
	"stash-agent-options":              {shape: ShapeFlag},
	"update-conflict-detection":        {shape: ShapeFlag},
	"update-optimization":              {shape: ShapeFlag},
	"update-static-leases":             {shape: ShapeFlag},
	"use-host-decl-names":              {shape: ShapeFlag},
	"use-lease-addr-for-default-route": {shape: ShapeFlag},
	"vendor-option-space":              {shape: ShapeIdentifier},
	// Simple declarations.
	"include":             {shape: ShapeText},
	"server-identifier":   {shape: ShapeAddrOrHost},
	"lease-id-format":     {shape: ShapeEnum},
	"db-time-format":      {shape: ShapeEnum, exec: true},
	"parse-vendor-option": {shape: ShapeNone, exec: true},
	"not authoritative":   {shape: ShapeNone},
	"failover peer":       {shape: ShapeText},
	// Key, zone and failover peer substatements. In a failover peer,
	// primary and secondary take no arguments (an empty list).
	"algorithm":                {shape: ShapeIdentifier},
	"secret":                   {shape: ShapeSecret},
	"primary":                  {shape: ShapeAddrOrHostList},
	"secondary":                {shape: ShapeAddrOrHostList},
	"key":                      {shape: ShapeIdentifier},
	"address":                  {shape: ShapeAddrOrHost},
	"peer address":             {shape: ShapeAddrOrHost},
	"port":                     {shape: ShapeDecimal},
	"peer port":                {shape: ShapeDecimal},
	"max-lease-misbalance":     {shape: ShapeDecimal},
	"max-lease-ownership":      {shape: ShapeDecimal},
	"max-balance":              {shape: ShapeDecimal},
	"min-balance":              {shape: ShapeDecimal},
	"auto-partner-down":        {shape: ShapeDecimal},
	"max-response-delay":       {shape: ShapeDecimal},
	"max-unacked-updates":      {shape: ShapeDecimal},
	"mclt":                     {shape: ShapeDecimal},
	"hba":                      {shape: ShapeHex},
	"split":                    {shape: ShapeDecimal},
	"load balance max seconds": {shape: ShapeDecimal},
	// Host, class and network substatements.
	"group":       {shape: ShapeText},
	"uid":         {shape: ShapeHex},
	"lease limit": {shape: ShapeDecimal},
	"dynamic":     {shape: ShapeNone},
	"deleted":     {shape: ShapeNone},
	"interface":   {shape: ShapeText},
}

// permitTable lists every permit keyword Permit models, with the shape of
// its arguments. The allow, deny and ignore dynamic-bootp forms are absent:
// dhcpd accepts them but they have no effect anywhere.
var permitTable = func() map[string]Shape {
	m := map[string]Shape{}
	for _, w := range []string{"all clients", "authenticated clients", "booting", "bootp",
		"client-updates", "declines", "duplicates", "dynamic bootp clients", "known clients",
		"known-clients", "leasequery", "unauthenticated clients", "unknown clients", "unknown-clients"} {
		m["allow "+w], m["deny "+w] = ShapeNone, ShapeNone
	}
	m["allow after"], m["deny after"] = ShapeDate, ShapeDate
	m["allow members of"], m["deny members of"] = ShapeText, ShapeText
	for _, w := range []string{"booting", "bootp", "client-updates", "declines", "duplicates",
		"leasequery", "unknown-clients"} {
		m["ignore "+w] = ShapeNone
	}
	return m
}()

// ParamShape returns the argument shape of Param keyword name.
func ParamShape(name string) (Shape, bool) {
	s, ok := paramTable[name]
	return s.shape, ok
}

// PermitShape returns the argument shape of Permit keyword kw.
func PermitShape(kw string) (Shape, bool) {
	s, ok := permitTable[kw]
	return s, ok
}

// ParamKeywords returns the keywords Param models, sorted.
func ParamKeywords() []string { return sortedKeys(paramTable) }

// PermitKeywords returns the keywords Permit models, sorted.
func PermitKeywords() []string { return sortedKeys(permitTable) }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func entry(kw string) *catalogue.Entry {
	e, _, ok := catalogue.Lookup(strings.Fields(kw), false)
	if !ok || e.Keyword != kw {
		return nil
	}
	return e
}

// genericItems are the item types whose keywords come from a table; in a
// region they model the table keywords the catalogue allows there, and in
// an executable body those dhcpd's parse_executable_statement reaches.
var genericItems = []struct {
	proto Item
	keys  func(sc catalogue.Scope) []ItemKind // sc == 0: executable body
}{
	{(*Param)(nil), func(sc catalogue.Scope) []ItemKind {
		var out []ItemKind
		for kw, p := range paramTable {
			if e := entry(kw); e != nil && (sc == 0 && p.exec || sc != 0 && e.Allowed&sc != 0) {
				out = append(out, ItemKind{Keyword: kw})
			}
		}
		return out
	}},
	{(*Permit)(nil), func(sc catalogue.Scope) []ItemKind {
		var out []ItemKind
		for kw := range permitTable {
			if e := entry(kw); e != nil && (sc == 0 && e.ServerOption != "" || sc != 0 && e.Allowed&sc != 0) {
				out = append(out, ItemKind{Keyword: kw})
			}
		}
		return out
	}},
}

var scopeIface = map[catalogue.Scope]reflect.Type{
	catalogue.Global:        reflect.TypeFor[GlobalItem](),
	catalogue.SharedNetwork: reflect.TypeFor[SharedNetworkItem](),
	catalogue.Subnet:        reflect.TypeFor[SubnetItem](),
	catalogue.Pool:          reflect.TypeFor[PoolItem](),
	catalogue.Group:         reflect.TypeFor[GroupItem](),
	catalogue.Host:          reflect.TypeFor[HostItem](),
	catalogue.Class:         reflect.TypeFor[ClassItem](),
	catalogue.Subclass:      reflect.TypeFor[SubclassItem](),
	catalogue.Key:           reflect.TypeFor[KeyItem](),
	catalogue.Zone:          reflect.TypeFor[ZoneItem](),
	catalogue.FailoverPeer:  reflect.TypeFor[FailoverPeerItem](),
}

func implements(proto Item, iface reflect.Type) bool {
	return reflect.TypeOf(proto).Implements(iface)
}

// kindsFor collects the catalogue statements modelled by the item types
// implementing iface; sc selects the generic tables (0: executable body).
func kindsFor(iface reflect.Type, sc catalogue.Scope) []ItemKind {
	var out []ItemKind
	add := func(ks []ItemKind) {
		for _, k := range ks {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	for _, d := range dedicatedItems {
		if implements(d.proto, iface) {
			add(d.keys)
		}
	}
	for _, g := range genericItems {
		if implements(g.proto, iface) {
			add(g.keys(sc))
		}
	}
	slices.SortFunc(out, func(a, b ItemKind) int {
		if c := strings.Compare(a.Keyword, b.Keyword); c != 0 {
			return c
		}
		if a.Block == b.Block {
			return 0
		}
		if b.Block {
			return -1
		}
		return 1
	})
	return out
}

// ItemKindsFor returns the catalogue statements the model can hold in the
// body of declaration region sc (one scope bit), derived by reflection from
// the item types that implement the region's item interface.
func ItemKindsFor(sc catalogue.Scope) []ItemKind {
	iface, ok := scopeIface[sc]
	if !ok {
		return nil
	}
	return kindsFor(iface, sc)
}

// ExecItemKinds returns the catalogue statements the model can hold in an
// executable body (If, Elsif, Else, On, Define).
func ExecItemKinds() []ItemKind { return kindsFor(reflect.TypeFor[ExecItem](), 0) }

// SwitchItemKinds returns the catalogue statements the model can hold in a
// Switch body: the executable ones plus the case label.
func SwitchItemKinds() []ItemKind { return kindsFor(reflect.TypeFor[SwitchItem](), 0) }
