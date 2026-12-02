# SPDX-License-Identifier: GPL-3.0-only

include $(TOPDIR)/rules.mk

PKG_NAME:=solovey-zapret-engine
PKG_VERSION:=$(patsubst v%,%,$(SOLOVEY_ZAPRET_TAG))
PKG_RELEASE:=2
PKG_SOURCE:=zapret2-$(SOLOVEY_ZAPRET_COMMIT).tar.gz
PKG_SOURCE_URL:=https://codeload.github.com/bol-van/zapret2/tar.gz
PKG_SOURCE_URL_FILE:=$(SOLOVEY_ZAPRET_COMMIT)
PKG_HASH:=$(SOLOVEY_ZAPRET_ARCHIVE_SHA256)
PKG_BUILD_DIR:=$(BUILD_DIR)/zapret2-$(SOLOVEY_ZAPRET_COMMIT)
PKG_BUILD_DEPENDS:=libcap
PKG_LICENSE:=MIT
PKG_LICENSE_FILES:=docs/LICENSE.txt
PKG_URL:=https://github.com/bol-van/zapret2

include $(INCLUDE_DIR)/package.mk

define Package/solovey-zapret-engine
  SECTION:=net
  CATEGORY:=Network
  TITLE:=Optional nfqws2 engine assets for Solovey UI
  DEPENDS:=+libnetfilter-queue +libnfnetlink +libmnl +liblua5.4 +zlib
endef

define Package/solovey-zapret-engine/description
  Pinned nfqws2 and upstream Lua assets. This package installs no service or
  network configuration. Queue modules and activation are provisioned separately
  for the operator-approved platform and exact kernel ABI.
endef

define Build/Compile
	$(TARGET_CC) $(TARGET_CPPFLAGS) $(TARGET_CFLAGS) -std=c99 -Wall -Wextra -Werror -fPIC -pthread \
		-c $(SOLOVEY_ZAPRET_INPUT)/packaging/nfqueue-policy.c \
		-o $(PKG_BUILD_DIR)/nfq2/solovey-nfqueue-policy.o
	$(MAKE) -C $(PKG_BUILD_DIR)/nfq2 $(TARGET_CONFIGURE_OPTS) \
		LUA_JIT=0 LUA_VER=5.4 LUA_CFLAGS="-I$(STAGING_DIR)/usr/include/lua5.4" LUA_LIB=-llua5.4 \
		CFLAGS="$(TARGET_CPPFLAGS) $(TARGET_CFLAGS) -std=gnu99 -ffunction-sections -fdata-sections" \
		LDFLAGS="$(TARGET_LDFLAGS) -Wl,--gc-sections -pie -Wl,--wrap=nfq_set_queue_flags" \
		LIBS="solovey-nfqueue-policy.o -pthread" STRIPP=
endef

ENGINE_ROOT:=/usr/lib/solovey-zapret-engine

define Package/solovey-zapret-engine/install
	$(INSTALL_DIR) $(1)$(ENGINE_ROOT)/lua
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/nfq2/nfqws2 $(1)$(ENGINE_ROOT)/nfqws2
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/docs/LICENSE.txt $(1)$(ENGINE_ROOT)/LICENSE.upstream
	$(INSTALL_DATA) $(SOLOVEY_ZAPRET_INPUT)/upstream/zapret2.json $(1)$(ENGINE_ROOT)/source.json
	$(INSTALL_DATA) $(SOLOVEY_ZAPRET_INPUT)/packaging/nfqueue-policy.c $(1)$(ENGINE_ROOT)/nfqueue-policy.c
	$(INSTALL_DATA) $(addprefix $(PKG_BUILD_DIR)/lua/,zapret-lib.lua zapret-antidpi.lua zapret-auto.lua) $(1)$(ENGINE_ROOT)/lua/
endef

$(eval $(call BuildPackage,solovey-zapret-engine))
