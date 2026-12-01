package outbounds

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	"github.com/MalenkiySolovey/solovey-host/network/intent"
	"github.com/MalenkiySolovey/solovey-ui/core/registry"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/transport/sip003"
	sbjson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/common/json/badoption"
)

type zapretXHTTPTLS struct {
	Enabled bool                       `json:"enabled"`
	ALPN    badoption.Listable[string] `json:"alpn"`
}

func (tls *zapretXHTTPTLS) outerNetwork() zapretactivation.OuterNetwork {
	// The pinned XHTTP client selects HTTP/3 when the first TLS ALPN is h3.
	if tls != nil && tls.Enabled && len(tls.ALPN) != 0 && tls.ALPN[0] == "h3" {
		return zapretactivation.OuterUDP
	}
	return zapretactivation.OuterTCP
}

// Identify the pinned provider's outer network scope. The logical network
// requested through a proxy may differ from the socket opened by this dialer.
func zapretOuterSocket(row model.Outbound) (zapretactivation.OuterSocket, error) {
	var socket zapretactivation.OuterSocket
	fail := func(reason string) (zapretactivation.OuterSocket, error) {
		return socket, fmt.Errorf("%w: %s", ErrZapretPacketPathUnqualified, reason)
	}
	var server option.ServerOptions
	var network zapretactivation.OuterNetwork
	var hysteriaPorts []string
	var portRanges []intent.PortInterval
	switch row.Type {
	case C.TypeDirect:
		return socket, nil
	case C.TypeNaive:
		if !registry.Resolve("outbounds", row.Type).Available() {
			return fail("Naive requires a Core with native Cronet outbound support")
		}
		native, err := zapretNaiveOuterSocket(row.Options)
		if err != nil {
			return fail(err.Error())
		}
		return native, nil
	case C.TypeHTTP, C.TypeAnyTLS, C.TypeShadowTLS, C.TypeSSH, C.TypeSnell, C.TypeTUIC:
		if row.Type == C.TypeTUIC && !C.WithQUIC {
			return fail("this Core build does not support TUIC")
		}
		if err := json.Unmarshal(row.Options, &server); err != nil {
			return fail("invalid fixed proxy endpoint")
		}
	case "trusttunnel":
		if !registry.Resolve("outbounds", row.Type).Available() {
			return fail("TrustTunnel requires Shtorm Extended with TrustTunnel support")
		}
		var native struct {
			option.ServerOptions
			QUIC bool `json:"quic"`
		}
		if err := sbjson.Unmarshal(row.Options, &native); err != nil {
			return fail("invalid TrustTunnel endpoint or QUIC option")
		}
		server, network = native.ServerOptions, zapretactivation.OuterTCP
		if native.QUIC {
			network = zapretactivation.OuterUDP
		}
	case "mieru":
		if !registry.Resolve("outbounds", row.Type).Available() {
			return fail("Mieru requires Shtorm Extended with Mieru support")
		}
		var native struct {
			option.ServerOptions
			Transport string                     `json:"transport"`
			Ports     badoption.Listable[string] `json:"server_ports"`
		}
		if err := sbjson.Unmarshal(row.Options, &native); err != nil {
			return fail("invalid Mieru endpoint or transport")
		}
		server = native.ServerOptions
		switch native.Transport {
		case "TCP":
			network = zapretactivation.OuterTCP
		case "UDP":
			network = zapretactivation.OuterUDP
		default:
			return fail("Mieru transport must be TCP or UDP")
		}
		var err error
		portRanges, err = zapretMieruPortRanges(server.ServerPort, native.Ports)
		if err != nil {
			return fail(err.Error())
		}
	case "sudoku":
		if !registry.Resolve("outbounds", row.Type).Available() {
			return fail("Sudoku requires Shtorm Extended with Sudoku support")
		}
		if err := json.Unmarshal(row.Options, &server); err != nil {
			return fail("invalid Sudoku endpoint")
		}
		network = zapretactivation.OuterTCP
	case C.TypeVLESS, C.TypeVMess, C.TypeTrojan:
		var native struct {
			option.ServerOptions
			Transport *struct {
				Type     string `json:"type"`
				Download *struct {
					option.ServerOptions
					Detour string          `json:"detour"`
					TLS    *zapretXHTTPTLS `json:"tls"`
				} `json:"download"`
			} `json:"transport"`
			TLS *zapretXHTTPTLS `json:"tls"`
		}
		if err := sbjson.Unmarshal(row.Options, &native); err != nil {
			return fail("invalid proxy transport")
		}
		server, network = native.ServerOptions, zapretactivation.OuterTCP
		if native.Transport != nil {
			switch native.Transport.Type {
			case C.V2RayTransportTypeHTTP, C.V2RayTransportTypeWebsocket, C.V2RayTransportTypeGRPC, C.V2RayTransportTypeHTTPUpgrade:
			case C.V2RayTransportTypeQUIC:
				if !C.WithQUIC {
					return fail("this Core build does not support the QUIC transport")
				}
				network = zapretactivation.OuterUDP
			case "mkcp":
				if !registry.ResolveTransport(native.Transport.Type).Available() {
					return fail("mKCP is unavailable in this Core build")
				}
				network = zapretactivation.OuterUDP
			case "xhttp":
				if !registry.ResolveTransport(native.Transport.Type).Available() {
					return fail("XHTTP is unavailable in this Core build")
				}
				network = native.TLS.outerNetwork()
				if download := native.Transport.Download; download != nil {
					if download.Detour != "" {
						return fail("XHTTP download selects its own detour outside the admitted dialer")
					}
					if download.ServerOptions != server || download.TLS.outerNetwork() != network {
						return fail("XHTTP download needs the same server, port and outer transport for a shared admission grant")
					}
				}
			default:
				return fail(fmt.Sprintf("transport %q has no qualified fixed outer path", native.Transport.Type))
			}
		}
	case C.TypeSOCKS:
		var native option.SOCKSOutboundOptions
		if err := json.Unmarshal(row.Options, &native); err != nil {
			return fail("invalid SOCKS proxy endpoint")
		}
		switch native.Version {
		case "4", "4a":
		case "", "5":
			// The native DetourDialer does not enforce the logical NetworkList.
			if native.UDPOverTCP == nil || !native.UDPOverTCP.Enabled {
				return fail("SOCKS5 UDP ASSOCIATE can use a server-selected relay address and port; the fixed path requires UDP over TCP")
			}
		default:
			return fail("invalid SOCKS version")
		}
		server = native.ServerOptions
	case C.TypeShadowsocks:
		var native option.ShadowsocksOutboundOptions
		if err := json.Unmarshal(row.Options, &native); err != nil {
			return fail("invalid Shadowsocks proxy endpoint")
		}
		outer, err := zapretShadowsocksNetwork(native)
		if err != nil {
			return fail(err.Error())
		}
		server, network = native.ServerOptions, outer
	case C.TypeHysteria:
		if !C.WithQUIC {
			return fail("this Core build does not support Hysteria")
		}
		var native option.HysteriaOutboundOptions
		if err := sbjson.Unmarshal(row.Options, &native); err != nil {
			return fail("invalid Hysteria proxy endpoint")
		}
		server, hysteriaPorts = native.ServerOptions, native.ServerPorts
	case C.TypeHysteria2:
		if !C.WithQUIC {
			return fail("this Core build does not support Hysteria2")
		}
		var native option.Hysteria2OutboundOptions
		if err := sbjson.Unmarshal(row.Options, &native); err != nil {
			return fail("invalid Hysteria2 proxy endpoint")
		}
		if native.Realm != nil {
			return fail("Hysteria2 Realm uses rendezvous and dynamic peer sockets outside fixed-endpoint admission")
		}
		server, hysteriaPorts = native.ServerOptions, native.ServerPorts
	default:
		return fail("the outbound has no qualified shared dialer")
	}
	if len(hysteriaPorts) != 0 {
		var err error
		portRanges, err = zapretHysteriaHopRanges(hysteriaPorts)
		if err != nil {
			return fail(err.Error())
		}
	}
	address := server.Build()
	if !address.IsValid() || (len(portRanges) == 0 && server.ServerPort == 0) {
		return fail("set a valid proxy server and an explicit outer port")
	}
	family := zapretactivation.FamilyFromProfile
	if ip := address.Addr.Unmap(); ip.IsValid() {
		if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsLoopback() {
			return fail("the proxy endpoint must be reachable over the admitted egress, not a local or scoped address")
		}
		if ip.Is4() {
			family = zapretactivation.FamilyIPv4
		} else {
			family = zapretactivation.FamilyIPv6
		}
	}
	socket = zapretactivation.OuterSocket{Kind: row.Type, Family: family, Network: network, PortRanges: portRanges}
	if len(portRanges) == 0 {
		socket.Port = server.ServerPort
	}
	return socket, nil
}

func zapretNaiveOuterSocket(raw json.RawMessage) (zapretactivation.OuterSocket, error) {
	var native option.NaiveOutboundOptions
	if err := sbjson.Unmarshal(raw, &native); err != nil {
		return zapretactivation.OuterSocket{}, fmt.Errorf("invalid Naive endpoint or QUIC option")
	}
	endpoint := native.ServerOptions.Build()
	if native.ServerPort == 0 || !endpoint.Addr.Is4() || !endpoint.Addr.IsGlobalUnicast() || endpoint.Addr.IsLoopback() {
		return zapretactivation.OuterSocket{}, fmt.Errorf("the qualified Naive path requires a reachable IPv4 proxy address and explicit port")
	}
	// Cronet also probes IPv6 reachability with a separate UDP socket.
	// An IPv4 grant must not admit that socket along with the proxy transport.
	network := zapretactivation.OuterTCP
	if native.QUIC {
		network = zapretactivation.OuterUDP
	}
	return zapretactivation.OuterSocket{Kind: C.TypeNaive, Port: native.ServerPort, Family: zapretactivation.FamilyIPv4, Network: network}, nil
}

func zapretShadowsocksNetwork(options option.ShadowsocksOutboundOptions) (zapretactivation.OuterNetwork, error) {
	if options.Plugin != "" {
		args, err := sip003.ParsePluginOptions(options.PluginOptions)
		if err != nil {
			return "", fmt.Errorf("invalid Shadowsocks plugin options")
		}
		switch options.Plugin {
		case "obfs-local":
			if mode, ok := args.Get("obfs"); ok && mode != "http" && mode != "tls" {
				return "", fmt.Errorf("obfs-local requires HTTP or TLS mode")
			}
		case "v2ray-plugin":
			if mode, ok := args.Get("mode"); ok {
				switch mode {
				case "websocket":
				case "quic":
					if !C.WithQUIC {
						return "", fmt.Errorf("this Core build does not support the Shadowsocks QUIC plugin mode")
					}
					return zapretactivation.OuterUDP, nil
				default:
					return "", fmt.Errorf("v2ray-plugin requires WebSocket or QUIC mode")
				}
			}
		default:
			return "", fmt.Errorf("the Shadowsocks plugin has no qualified socket handoff")
		}
	}
	// Multiplex and UoT send logical UDP through the stream transport.
	if (options.UDPOverTCP != nil && options.UDPOverTCP.Enabled) || (options.Multiplex != nil && options.Multiplex.Enabled) {
		return zapretactivation.OuterTCP, nil
	}
	return zapretactivation.OuterTCPUDP, nil
}

// Mieru may select any configured port, including the fixed port when
// ranges are present. Project the same set without expanding each range.
func zapretMieruPortRanges(port uint16, configured []string) ([]intent.PortInterval, error) {
	if len(configured) == 0 {
		return nil, nil
	}
	ranges := make([]intent.PortInterval, 0, len(configured)+1)
	if port != 0 {
		ranges = append(ranges, intent.PortInterval{First: port, Last: port})
	}
	for i, entry := range configured {
		firstText, lastText, ok := strings.Cut(entry, "-")
		first, firstErr := strconv.ParseUint(firstText, 10, 16)
		last, lastErr := strconv.ParseUint(lastText, 10, 16)
		if !ok || firstErr != nil || lastErr != nil || first == 0 || last < first {
			return nil, fmt.Errorf("invalid Mieru server_ports entry %d: expected an ordered first-last range within 1–65535", i+1)
		}
		ranges = append(ranges, intent.PortInterval{First: uint16(first), Last: uint16(last)})
	}
	return intent.CanonicalPortIntervals(nil, ranges...)
}

// Use the pinned sing-quic range semantics without expanding each range to
// individual ports. Keep the original list intact in the runtime options.
func zapretHysteriaHopRanges(configured []string) ([]intent.PortInterval, error) {
	if len(configured) == 0 {
		return nil, nil
	}
	ranges := make([]intent.PortInterval, 0, len(configured))
	for i, item := range configured {
		startText, endText, ok := strings.Cut(item, ":")
		if !ok {
			return nil, fmt.Errorf("server_ports entry %d must be a start:end range", i+1)
		}
		start, end := uint64(0), uint64(math.MaxUint16)
		var err error
		if startText != "" {
			start, err = strconv.ParseUint(startText, 10, 16)
			if err != nil {
				return nil, fmt.Errorf("server_ports entry %d has an invalid start port", i+1)
			}
		}
		if endText != "" {
			end, err = strconv.ParseUint(endText, 10, 16)
			if err != nil {
				return nil, fmt.Errorf("server_ports entry %d has an invalid end port", i+1)
			}
		}
		if start > end {
			continue // sing-quic emits zero hops for a reversed range.
		}
		if start == 0 {
			return nil, fmt.Errorf("server_ports entry %d includes UDP port 0, outside the admitted port domain", i+1)
		}
		ranges = append(ranges, intent.PortInterval{First: uint16(start), Last: uint16(end)})
	}
	return intent.CanonicalPortIntervals(nil, ranges...)
}
