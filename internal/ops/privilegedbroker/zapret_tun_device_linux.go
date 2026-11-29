//go:build linux && !minimal

package privilegedbroker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"time"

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
	alias := "solovey-zapret:" + generation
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

// A live revision may reuse its own reservation at preflight. Neither
// preparation nor validation can take a foreign address or a specific route.
func checkZapretTUNAddresses(address netip.Addr, activeID string) error {
	h, err := zapretTUNRouteHandle()
	if err != nil {
		return err
	}
	defer h.Close()
	var activeIndex int
	if digestPattern.MatchString(activeID) {
		link, err := h.LinkByName(planner.ZapretTUNName)
		if err == nil && link.Attrs().Alias == "solovey-zapret:"+activeID {
			activeIndex = link.Attrs().Index
		}
	}
	family := route.FAMILY_V4
	if address.Is6() {
		family = route.FAMILY_V6
	}
	local, peer := address.AsSlice(), address.Next().AsSlice()
	addresses, err := h.AddrList(nil, family)
	if err != nil {
		return fmt.Errorf("inspect local address ownership: %w", err)
	}
	for _, candidate := range addresses {
		if candidate.LinkIndex != activeIndex && candidate.IPNet != nil && (candidate.Contains(local) || candidate.Contains(peer)) {
			return errors.New("the reserved TCP addresses intersect a Host interface subnet")
		}
	}
	table := route.Route{Table: unix.RT_TABLE_MAIN}
	paths, err := h.RouteListFiltered(family, &table, route.RT_FILTER_TABLE)
	if err != nil {
		return fmt.Errorf("inspect TCP peer route ownership: %w", err)
	}
	for _, candidate := range paths {
		if candidate.LinkIndex == activeIndex && activeIndex != 0 || candidate.Dst == nil {
			continue
		}
		if bits, _ := candidate.Dst.Mask.Size(); bits > 0 && (candidate.Dst.Contains(local) || candidate.Dst.Contains(peer)) {
			return errors.New("the reserved TCP addresses intersect an existing Host route")
		}
	}
	return nil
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
