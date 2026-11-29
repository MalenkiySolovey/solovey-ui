//go:build linux && !minimal

package privilegedbroker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/MalenkiySolovey/solovey-ui/network/nftables"
	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	route "github.com/sagernet/netlink"
	"golang.org/x/sys/unix"
)

// This broker-owned handle is private to one generation. The Planner
// validates the scope, but never opens or mutates the TUN device itself.
type preparedZapretTUN struct {
	file    *os.File
	link    route.Link
	route   route.Route
	alias   string
	forward planner.ZapretTUNForward
}

// Preflight checks access without creating a device or opening it to Panel.
func checkZapretTUNDevice() error {
	fd, err := openZapretTUNDevice()
	if err != nil {
		return err
	}
	features, err := unix.IoctlGetUint32(fd, unix.TUNGETFEATURES)
	if err == nil && features&(unix.IFF_TUN|unix.IFF_NO_PI) != unix.IFF_TUN|unix.IFF_NO_PI {
		err = errors.New("TUN layer-3 device without packet headers is unavailable")
	}
	return errors.Join(err, unix.Close(fd))
}

func openZapretTUNDevice() (int, error) {
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, fmt.Errorf("open broker TUN device: %w", err)
	}
	return fd, nil
}

func prepareZapretTUN(ctx context.Context, s planner.ZapretTUNScope, egress int, mtu uint32, generation string) (_ *preparedZapretTUN, failure error) {
	ingress, err := planner.CheckZapretTUNScope(ctx, s, egress)
	if err != nil {
		return nil, err
	}
	if mtu < 1280 || mtu > 1500 || !digestPattern.MatchString(generation) {
		return nil, errors.New("invalid installed Zapret TUN device parameters")
	}
	h, err := zapretTUNRouteHandle()
	if err != nil {
		return nil, err
	}
	defer h.Close()
	table := route.Route{Table: int(s.Table)}
	family := route.FAMILY_V4
	if s.Client.Is6() {
		family = route.FAMILY_V6
	}
	if rows, err := h.RouteListFiltered(family, &table, route.RT_FILTER_TABLE); err != nil || len(rows) != 0 {
		return nil, errors.Join(errors.New("reserved Zapret TUN route table is not empty"), err)
	}
	fd, err := openZapretTUNDevice()
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "prepared-zapret-tun")
	defer func() {
		if failure != nil {
			failure = errors.Join(failure, file.Close())
		}
	}()
	request, err := unix.NewIfreq(planner.ZapretTUNName)
	if err != nil {
		return nil, err
	}
	request.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI | unix.IFF_TUN_EXCL)
	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, request); err != nil {
		return nil, fmt.Errorf("create exclusive Zapret TUN device: %w", err)
	}
	link, err := h.LinkByName(planner.ZapretTUNName)
	if err != nil {
		return nil, err
	}
	alias := zapretTUNAliasPrefix + generation
	if err := h.LinkSetAlias(link, alias); err != nil {
		return nil, err
	}
	if err := h.LinkSetMTU(link, int(mtu)); err != nil {
		return nil, err
	}
	forward := planner.ZapretTUNForward{Scope: s, IngressIfIndex: ingress, DeviceIfIndex: link.Attrs().Index}
	table.LinkIndex, table.Scope, table.Protocol = forward.DeviceIfIndex, route.SCOPE_LINK, unix.RTPROT_STATIC
	table.Dst = &net.IPNet{IP: s.Destination.Addr().AsSlice(), Mask: net.CIDRMask(s.Destination.Bits(), s.Destination.Addr().BitLen())}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &preparedZapretTUN{file: file, link: link, route: table, alias: alias, forward: forward}, nil
}

func zapretTUNRouteHandle() (*route.Handle, error) {
	h, err := route.NewHandle(unix.NETLINK_ROUTE)
	if err != nil {
		return nil, err
	}
	if err := h.SetSocketTimeout(time.Second); err != nil {
		h.Close()
		return nil, err
	}
	return h, nil
}

func (t *preparedZapretTUN) forwardPlan() *planner.ZapretTUNForward {
	if t == nil {
		return nil
	}
	return &t.forward
}

// Activate only after both guards exist. Do not replace another owner's route.
func (t *preparedZapretTUN) activate() error {
	h, err := zapretTUNRouteHandle()
	if err != nil {
		return err
	}
	defer h.Close()
	if err := h.LinkSetUp(t.link); err != nil {
		return err
	}
	if err := t.activateLocalTCP(h); err != nil {
		return err
	}
	return h.RouteAdd(&t.route)
}

// Reserve only the listener and its synthetic peer. The prefix in the Core
// config still determines the native stack's address and broadcast handling.
func (t *preparedZapretTUN) activateLocalTCP(h *route.Handle) error {
	address := t.forward.Scope.LocalTCP
	if !address.IsValid() {
		return nil
	}
	mask := net.CIDRMask(address.BitLen(), address.BitLen())
	local := route.Addr{
		IPNet: &net.IPNet{IP: address.AsSlice(), Mask: mask},
		Flags: unix.IFA_F_NODAD | unix.IFA_F_NOPREFIXROUTE,
	}
	if err := h.AddrAdd(t.link, &local); err != nil {
		return fmt.Errorf("assign Zapret TUN TCP listener: %w", err)
	}
	peer := route.Route{
		LinkIndex: t.forward.DeviceIfIndex, Table: unix.RT_TABLE_MAIN,
		Dst:      &net.IPNet{IP: address.Next().AsSlice(), Mask: mask},
		Protocol: unix.RTPROT_STATIC, Scope: route.SCOPE_LINK,
	}
	if err := h.RouteAdd(&peer); err != nil {
		return fmt.Errorf("add Zapret TUN TCP peer route: %w", err)
	}
	paths, err := h.RouteGetWithOptions(peer.Dst.IP, &route.RouteGetOptions{SrcAddr: local.IP})
	if err != nil || len(paths) != 1 || paths[0].LinkIndex != t.forward.DeviceIfIndex || len(paths[0].Gw) != 0 {
		return errors.Join(errors.New("Zapret TUN TCP peer does not route through the prepared link"), err)
	}
	return nil
}

const zapretTUNAliasPrefix = "solovey-zapret:"

// A retained reservation is considered only in preflight. Acquisition still
// requires the old device to be gone and creates a new exclusive descriptor.
func zapretTUNReservationIndex(link route.Link, activeID string, canVerifyRetained bool) int {
	tun, ok := link.(*route.Tuntap)
	if !ok || tun == nil || tun.Name != planner.ZapretTUNName || tun.Index <= 0 ||
		tun.Mode != route.TUNTAP_MODE_TUN || !tun.NonPersist {
		return 0
	}
	revision, ok := strings.CutPrefix(tun.Alias, zapretTUNAliasPrefix)
	if !ok || !digestPattern.MatchString(revision) ||
		(activeID == "" && !canVerifyRetained) || (activeID != "" && revision != activeID) {
		return 0
	}
	return tun.Index
}

func exactZapretTUNHostPrefix(network *net.IPNet, address netip.Addr) bool {
	bits, width := network.Mask.Size()
	return bits == address.BitLen() && width == bits && network.IP.Equal(address.AsSlice())
}

func exactZapretTUNPeerRoute(candidate route.Route, peer netip.Addr, ifindex int) bool {
	// The kernel reports IPv6 device routes with universe scope.
	return ifindex > 0 && candidate.LinkIndex == ifindex && candidate.ILinkIndex == 0 &&
		candidate.Table == unix.RT_TABLE_MAIN && candidate.Protocol == unix.RTPROT_STATIC && candidate.Type == unix.RTN_UNICAST &&
		(candidate.Scope == route.SCOPE_LINK || (peer.Is6() && candidate.Scope == route.SCOPE_UNIVERSE)) &&
		candidate.Dst != nil && exactZapretTUNHostPrefix(candidate.Dst, peer) && candidate.Src == nil &&
		len(candidate.Gw) == 0 && len(candidate.MultiPath) == 0 && candidate.Via == nil && candidate.NewDst == nil && candidate.Encap == nil
}

// Validate both parts of the listener reservation before making any exception
// for a preflight while the previous Core still holds its TUN descriptor.
func checkZapretTUNAddresses(ctx context.Context, scope *planner.ZapretTUNScope, activeID string,
	verifyRetained func(context.Context, *planner.ZapretTUNScope) error,
) error {
	address, peer := scope.LocalTCP, scope.LocalTCP.Next()
	h, err := zapretTUNRouteHandle()
	if err != nil {
		return err
	}
	defer h.Close()
	var activeIndex int
	if link, err := h.LinkByName(planner.ZapretTUNName); err == nil {
		activeIndex = zapretTUNReservationIndex(link, activeID, verifyRetained != nil)
	}
	family := route.FAMILY_V4
	if address.Is6() {
		family = route.FAMILY_V6
	}
	addresses, err := h.AddrList(nil, family)
	if err != nil {
		return fmt.Errorf("inspect local address ownership: %w", err)
	}
	var localReserved bool
	for _, candidate := range addresses {
		if candidate.IPNet == nil || !(candidate.Contains(address.AsSlice()) || candidate.Contains(peer.AsSlice())) {
			continue
		}
		if localReserved || activeIndex == 0 || candidate.LinkIndex != activeIndex || !exactZapretTUNHostPrefix(candidate.IPNet, address) {
			return errors.New("the reserved TCP addresses intersect a Host interface subnet")
		}
		localReserved = true
	}
	table := route.Route{Table: unix.RT_TABLE_MAIN}
	paths, err := h.RouteListFiltered(family, &table, route.RT_FILTER_TABLE)
	if err != nil {
		return fmt.Errorf("inspect TCP peer route ownership: %w", err)
	}
	var peerReserved bool
	for _, candidate := range paths {
		if candidate.Dst == nil {
			continue
		}
		bits, _ := candidate.Dst.Mask.Size()
		if bits <= 0 || !(candidate.Dst.Contains(address.AsSlice()) || candidate.Dst.Contains(peer.AsSlice())) {
			continue
		}
		if peerReserved || !exactZapretTUNPeerRoute(candidate, peer, activeIndex) {
			return errors.New("the reserved TCP addresses intersect an existing Host route")
		}
		peerReserved = true
	}
	if localReserved != peerReserved {
		return errors.New("the installed TUN TCP reservation is incomplete")
	}
	if localReserved && activeID == "" {
		return verifyRetained(ctx, scope)
	}
	return ctx.Err()
}

// Validate the current scope against the deny owner confirmed in the systemd
// file descriptor store. This opens only an observer and cannot adopt the TUN.
func (z *installedZapret) verifyRetainedTUN(ctx context.Context, scope *planner.ZapretTUNScope, replies bool) error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	namespace, err := socketNetNSCookie(fd)
	if err != nil {
		return err
	}
	deny, err := nftables.ObserveZapretDenyTableForIngress(ctx, namespace, z.server.BootID, z.deny.port, z.deny.inode, scope, replies)
	if err != nil {
		return fmt.Errorf("previous TUN scope has no verified retained deny: %w", err)
	}
	return deny.Close()
}

// Revoke the link, not merely the broker's copy of the FD. The retained
// guard is required when broker death prevents this method from running.
func (t *preparedZapretTUN) close() error {
	h, err := zapretTUNRouteHandle()
	if err != nil {
		return errors.Join(err, t.file.Close())
	}
	defer h.Close()
	live, err := h.LinkByIndex(t.forward.DeviceIfIndex)
	var missing route.LinkNotFoundError
	if err == nil && (live.Attrs().Name != planner.ZapretTUNName || live.Attrs().Alias != t.alias) {
		err = errors.New("refusing to retire a replaced Zapret TUN link")
	} else if err == nil {
		err = h.LinkDel(live)
	} else if errors.As(err, &missing) {
		err = nil
	}
	return errors.Join(err, t.file.Close())
}
