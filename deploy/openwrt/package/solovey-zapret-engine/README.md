# Optional OpenWrt Zapret engine package

This recipe builds `nfqws2` and its pinned upstream Lua libraries for the
OpenWrt SDK's target architecture. It is separate from the `solovey-ui` APK
and installs only files under `/usr/lib/solovey-zapret-engine`, besides the
SDK's normal package file list. It creates no service, loads no kernel
modules, changes no firewall rules, and does not authorize Zapret activation.

Use the SDK for the target profile and the component source selected by the
Product source lock. Set the following make variables from the verified input:

| Variable | Value |
| --- | --- |
| `SOLOVEY_ZAPRET_INPUT` | Absolute directory of the verified Zapret component source. |
| `SOLOVEY_ZAPRET_TAG` | `tag` from that source's `upstream/zapret2.json`. |
| `SOLOVEY_ZAPRET_COMMIT` | `commit` from the same manifest. |
| `SOLOVEY_ZAPRET_ARCHIVE_SHA256` | `archiveSHA256` from the same manifest. |

Enable `CONFIG_PACKAGE_solovey-zapret-engine=m` and build with
`CONFIG_NO_STRIP=y`. Verify the resulting ELF contains the Solovey lifetime
note and the packaged source and Lua match the pinned inputs. The installed
broker also requires a live acknowledgement from that engine before use.

Install only through a feed whose signing key the operator trusts. Kernel
modules must come from the target's exact kernel ABI feed. The engine package
does not qualify stock firewall4 or a vendor firmware's lifecycle. The
separate procd profile and host admission requirements are documented in
[Installed Zapret](../../../../docs/zapret-installed.md).
