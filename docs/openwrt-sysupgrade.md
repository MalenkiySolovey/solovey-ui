# OpenWrt firmware replacement and recovery

Firmware replacement and Solovey APK upgrades are separate operations. A
successful APK build or a bootable firmware image does not qualify the installed
firewall, kernel modules, or storage lifecycle for that combination.

## R76S with OpenWrt on microSD

On the previously tested OpenWrt 25.12.5 R76S microSD layout, native Rockchip
sysupgrade booted but retained the old overlay. A successful boot is not evidence
of a fresh root on that layout. The verified recovery workflow used an external
whole-microSD rewrite and backup restore. This does not establish the same
behavior on eMMC, other boot layouts, or FriendlyWrt.

1. Get independent console and recovery access before any change. Verify the
   running board, boot medium and storage. Quiesce configuration changes, use the
   normal Server Protection rollback if active, and turn Zapret OFF if present.
   Verify management access and a healthy platform firewall.
2. Verify a native OpenWrt configuration backup and a protected Solovey logical
   backup off-device. Save the exact compatible recovery image, Product APK and
   its dependencies. Identify packages by source, target and digest, not just
   the displayed version. The package's [preservation list][keep] names the
   saved installation ID, logical database snapshot and metadata, not the live
   SQLite database, WAL or runtime authority files.
3. Use the board's documented external recovery procedure on the confirmed
   removable medium. Before restoring, verify the image, fresh root/overlay,
   independent management access and absence of Solovey. Do not force image
   compatibility or assume an in-place update leaves a clean overlay.
4. Restore the verified native archive on the fresh root while Solovey is
   absent. Reboot as required by the restored network configuration, then verify
   access and the preserved files before installing the exact APK. Let the
   package-owned lifecycle restore the logical snapshot; check installation
   identity, database health and management access before enabling components.

Do not restore a native archive over a running Solovey installation. Use the
Panel's existing logical backup and restore workflow instead. For FriendlyWrt's
selected external `/opt` deployment, follow the [storage contract][friendlywrt];
native firmware backup/restore is not supported for that deployment.

Keep Zapret OFF unless the [installed platform requirements][zapret] are met.
This firmware recovery workflow does not authorize stock firewall4 hooks or
qualify retained denial under procd.

[keep]: ../deploy/openwrt/solovey-ui.keep
[friendlywrt]: ../deploy/friendlywrt/README.md
[zapret]: zapret-installed.md
