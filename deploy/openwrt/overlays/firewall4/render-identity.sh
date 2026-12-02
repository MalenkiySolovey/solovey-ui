#!/bin/sh
# Must match the byte order of privilegedbroker.verifyZapretFW4.
set -eu
root=${1:?pass the examined filesystem root}
root=${root%/}
export LC_ALL=C
template=/usr/share/firewall4/templates
set -- /etc/init.d/firewall /sbin/fw4 /usr/share/firewall4/main.uc /usr/share/ucode/fw4.uc "$root$template/"*
for file do
  case $file in "$root"*) file=${file#"$root"} ;; esac
  test -f "$root$file"
  test ! -L "$root$file"
done
{
  for file do
    case $file in "$root"*) file=${file#"$root"} ;; esac
    printf '%s\0' "$file"
    openssl dgst -sha256 -binary "$root$file"
  done
} | sha256sum | cut -d ' ' -f1
