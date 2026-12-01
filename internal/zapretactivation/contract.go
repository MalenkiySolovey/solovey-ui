// Package zapretactivation defines the runtime-only projection returned by
// the authenticated broker. It contains no serialized sing-box options.
package zapretactivation

import (
	"encoding/binary"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"

	"github.com/MalenkiySolovey/solovey-host/network/intent"
)

const (
	SocketRoot            = "/run/solovey-ui/zapret"
	CatalogKey            = "zapret.strategies"
	ManagedStrategyPrefix = "ui-zapret-"
	TUNInterface          = "svzap-tun0"
)

// Keep operator-owned profile IDs and editable IDs in separate namespaces.
func ManagedStrategyRef(ref string) bool {
	return strings.HasPrefix(ref, ManagedStrategyPrefix)
}

type Request struct {
	OutboundRef      string      `json:"outboundRef"`
	OutboundRevision string      `json:"outboundRevision"`
	StrategyRef      string      `json:"strategyRef"`
	Dial             DialBinding `json:"dial,omitzero"`
	Outer            OuterSocket `json:"outer,omitzero"`
}

// OuterSocket identifies the proxy transport, not its inner destinations.
// The zero value represents the existing destination-dependent Direct path.
type OuterSocket struct {
	Kind       string                `json:"kind"`
	Port       uint16                `json:"port"`
	Family     IPFamily              `json:"family,omitempty"`
	Network    OuterNetwork          `json:"network,omitempty"`
	PortRanges []intent.PortInterval `json:"portRanges,omitempty"` // Complete port set when the transport can select from ranges.
}

type OuterNetwork string

const (
	OuterTCP    OuterNetwork = "tcp"
	OuterUDP    OuterNetwork = "udp"
	OuterTCPUDP OuterNetwork = "tcp+udp"
)

// Transports() returns the network on the configured server socket, not the
// logical network of a proxied request. The existing fixed kinds keep their
// contract; variable transports are supplied by the provider projection.
func (s OuterSocket) Transports() OuterNetwork {
	switch s.Kind {
	case "http", "anytls", "shadowtls", "ssh", "socks", "snell":
		if s.Network == "" {
			return OuterTCP
		}
	case "hysteria", "hysteria2", "tuic":
		if s.Network == "" {
			return OuterUDP
		}
	case "sudoku":
		if s.Network == OuterTCP {
			return s.Network
		}
	case "vless", "vmess", "trojan", "trusttunnel", "mieru":
		if s.Network == OuterTCP || s.Network == OuterUDP {
			return s.Network
		}
	case "naive":
		if s.Family == FamilyIPv4 && (s.Network == OuterTCP || s.Network == OuterUDP) {
			return s.Network
		}
	case "shadowsocks":
		if s.Network == OuterTCP || s.Network == OuterUDP || s.Network == OuterTCPUDP {
			return s.Network
		}
	}
	return ""
}

func (s OuterSocket) IsZero() bool {
	return s.Kind == "" && s.Port == 0 && s.Family == FamilyFromProfile && s.Network == "" && len(s.PortRanges) == 0
}

func (s OuterSocket) Equal(other OuterSocket) bool {
	return s.Kind == other.Kind && s.Port == other.Port && s.Family == other.Family && s.Network == other.Network &&
		slices.Equal(s.PortRanges, other.PortRanges)
}

func (s OuterSocket) Valid() bool {
	if s.Kind == "" {
		return s.IsZero()
	}
	if s.Transports() == "" || (s.Family != FamilyFromProfile && s.Family != FamilyIPv4 && s.Family != FamilyIPv6) {
		return false
	}
	if len(s.PortRanges) == 0 {
		return s.Port != 0
	}
	if s.Port != 0 || (s.Kind != "hysteria" && s.Kind != "hysteria2" && s.Kind != "mieru") {
		return false
	}
	for i, span := range s.PortRanges {
		if span.First == 0 || span.Last < span.First || i > 0 && uint32(span.First) <= uint32(s.PortRanges[i-1].Last)+1 {
			return false
		}
	}
	return true
}

// DialBinding records the effective native settings requested for admission.
// The broker resolves the interface against its own installed profile.
type DialBinding struct {
	Interface           string     `json:"interface,omitempty"`
	IPv4                netip.Addr `json:"ipv4,omitzero"`
	IPv6                netip.Addr `json:"ipv6,omitzero"`
	RoutingMark         uint32     `json:"routingMark,omitempty"`
	AutoDetectInterface bool       `json:"autoDetectInterface,omitempty"`
}

func (d DialBinding) Valid() bool {
	if d.AutoDetectInterface && (d.Interface != "" || d.IPv4.IsValid() || d.IPv6.IsValid()) {
		return false
	}
	return len(d.Interface) <= 15 && !strings.ContainsAny(d.Interface, "\x00/ \t\r\n") &&
		(!d.IPv4.IsValid() || d.IPv4.Is4() && d.IPv4.IsGlobalUnicast()) &&
		(!d.IPv6.IsValid() || d.IPv6.Is6() && !d.IPv6.Is4In6() && d.IPv6.Zone() == "" && d.IPv6.IsGlobalUnicast())
}

type Grant struct {
	Request
	StrategyRevision string `json:"strategyRevision"`
	Generation       string `json:"generation"`
}

// BatchID lets the Panel retire an ambiguous acquire (lost response) without
// retiring a different generation. A batch is private to one Core startup.
type BatchRequest struct {
	BatchID string `json:"batchId"`
	Validation
}

type BatchGrant struct {
	BatchID  string      `json:"batchId"`
	Bindings []Grant     `json:"bindings"`
	TUN      *TUNRequest `json:"tun,omitempty"`
}

type BatchIdentity struct {
	BatchID string `json:"batchId"`
}

type Retirement = BatchIdentity

type AppliedBinding struct {
	Request
	StrategyRevision string         `json:"strategyRevision"`
	Queue            uint16         `json:"queue,omitempty"`
	NativeMatches    *NativeMatches `json:"nativeMatches,omitempty"`
}

// NativeMatches is scoped to an applied binding and its current engine, and
// says nothing about a packet verdict or the result of a native action.
type NativeMatches struct {
	Profiles []string `json:"profiles,omitempty"`
}

type Validation struct {
	Bindings    []Request                       `json:"bindings"`
	Definitions map[string]json.RawMessage      `json:"definitions,omitempty"`
	LuaSources  map[string]json.RawMessage      `json:"luaSources,omitempty"`
	DNS         map[string][]DNSPathRequirement `json:"dns,omitempty"`
	TUN         *TUNRequest                     `json:"tun,omitempty"`
}

func LuaSourceKey(id, revision string) string { return id + "/" + revision }

// TUNRequest identifies one candidate inbound; only the installed broker
// profile can authorize the privileged device and network route scope.
type TUNRequest struct {
	Tag     string       `json:"tag"`
	Address netip.Prefix `json:"address"`
	MTU     uint32       `json:"mtu"`
	Stack   string       `json:"stack,omitempty"`
}

// LocalTCPAddress identifies the address bound by the pinned kernel stack.
// A zero Stack field retains compatibility with existing gVisor profiles.
func (r TUNRequest) LocalTCPAddress() netip.Addr {
	if r.Stack == "system" || r.Stack == "mixed" {
		return r.Address.Addr()
	}
	return netip.Addr{}
}

func (r TUNRequest) Valid() bool {
	if r.Tag == "" || len(r.Tag) > 64 || r.MTU < 1280 || r.MTU > 1500 {
		return false
	}
	addr := r.Address.Addr()
	if !addr.IsGlobalUnicast() || addr.Is4In6() {
		return false
	}
	bits := r.Address.Bits()
	if bits <= 0 || addr.Is4() && bits < 24 {
		return false
	}
	switch r.Stack {
	case "", "gvisor":
		return true
	case "system", "mixed":
		next := addr.Next()
		if !next.IsGlobalUnicast() || !r.Address.Contains(next) {
			return false
		}
		if addr.Is4() {
			network := r.Address.Masked().Addr().As4()
			peer := next.As4()
			broadcast := binary.BigEndian.Uint32(network[:]) | ^uint32(0)>>bits
			return binary.BigEndian.Uint32(peer[:]) != broadcast
		}
		return true
	default:
		return false
	}
}

func TUNSocketPath(batch string) (string, bool) {
	if !ValidDigest(batch) {
		return "", false
	}
	return SocketRoot + "/t-" + batch, true
}

type IPFamily uint8

const (
	FamilyFromProfile IPFamily = 0 // A hostname can use either admitted family.
	FamilyIPv4        IPFamily = 4
	FamilyIPv6        IPFamily = 6

	DNSFamilyFromProfile = FamilyFromProfile
	DNSFamilyIPv4        = FamilyIPv4
	DNSFamilyIPv6        = FamilyIPv6
)

type DNSFamily = IPFamily

type DNSPathRequirement struct {
	Port         uint16    `json:"port"`
	Family       DNSFamily `json:"family,omitempty"`
	QUIC         bool      `json:"quic,omitempty"`
	PlainUDP     bool      `json:"plainUDP,omitempty"`     // UDP with same-detour TCP retry on truncation.
	DatagramOnly bool      `json:"datagramOnly,omitempty"` // UDP without QUIC or a TCP retry.
}

func (r Request) Equal(other Request) bool {
	return r.OutboundRef == other.OutboundRef && r.OutboundRevision == other.OutboundRevision &&
		r.StrategyRef == other.StrategyRef && r.Dial == other.Dial && r.Outer.Equal(other.Outer)
}

func (g Grant) ProtectPath(want Request) (string, bool) {
	if !g.Request.Equal(want) || !ValidDigest(want.OutboundRevision) || !ValidDigest(g.StrategyRevision) || !ValidDigest(g.Generation) {
		return "", false
	}
	return SocketRoot + "/z-" + g.Generation, true
}

func ValidDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
