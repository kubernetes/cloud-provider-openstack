#!/bin/sh -x

# Copyright 2022 The Kubernetes Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -o errexit
set -o nounset

#
# We will copy all dependencies for CSI Node driver to /dest directory
# all utils are using by cinder-csi-plugin
# to format/mount/unmount/resize the volumes.
#
# It is very important to have slim image,
# because it runs as root (privileged mode) on the nodes
#

DEST=/dest

# The target image uses the merged-/usr layout, where /bin, /sbin, /lib and
# /lib64 are symlinks into /usr. Copying a real directory over one of those
# symlinks fails, so every file is placed under its canonical /usr path in
# ${DEST}. The original paths keep working in the target image via the
# symlinks.
canon() {
    case "$1" in
        /bin|/bin/*|/sbin|/sbin/*|/lib|/lib/*|/lib64|/lib64/*)
            echo "/usr$1"
            ;;
        *)
            echo "$1"
            ;;
    esac
}

# Copy files matching a glob into the canonical form of their directory
# usage: copy_glob <dir> <pattern>
copy_glob() {
    mkdir -p "${DEST}$(canon "$1")"
    cp -Lv "$1"/$2 "${DEST}$(canon "$1")/"
}

copy_deps() {
    PROG="$1"
    TARGET="${DEST}$(canon "$PROG")"

    mkdir -p "$(dirname "$TARGET")"

    if [ -d "${PROG}" ]; then
        rsync -av "${PROG}/" "${TARGET}/"
    else
        cp -Lv "$PROG" "${TARGET}"
    fi

    if [ -x ${PROG} -o $(/usr/bin/ldd "$PROG" >/dev/null) ]; then
        DEPS="$(/usr/bin/ldd "$PROG" | /bin/grep '=>' | /usr/bin/awk '{ print $3 }')"

        for d in $DEPS; do
            mkdir -p "${DEST}$(canon "$(dirname "$d")")"
            cp -Lv "$d" "${DEST}$(canon "$d")"
        done
    fi
}

# Common lib /lib64/ld-linux-*.so.2
# needs for all utils
ARCH=$(uname -m)
if [ $ARCH = "aarch64" ] || [ $ARCH = "armv7l" ]; then
  copy_glob /lib "ld-linux-*.so.*"
elif [ $ARCH = "s390x" ]; then
  copy_glob /lib "ld64.so.*"
elif [ $ARCH = "ppc64le" ]; then
  copy_glob /lib64 "ld64.so.*"
else
  copy_glob /lib64 "ld-linux-*.so.*"
fi

# Copy POSIX shell
copy_deps /bin/dash
copy_deps /bin/sh

# To collect dmesg logs
copy_deps /usr/bin/dmesg || true
copy_deps /bin/dmesg || true

# This utils are using by
# go mod k8s.io/mount-utils
copy_deps /etc/mke2fs.conf
copy_deps /bin/mount
copy_deps /bin/umount
copy_deps /sbin/blkid
copy_deps /sbin/blockdev
copy_deps /sbin/dumpe2fs
copy_deps /sbin/fsck
copy_deps /sbin/fsck.xfs
copy_glob /sbin "fsck*"
copy_deps /sbin/e2fsck
# from pkg e2fsprogs - e2image, e2label, e2scrub and etc.
copy_glob /sbin "e2*"
copy_deps /sbin/mke2fs
copy_deps /sbin/resize2fs
copy_glob /sbin "mkfs*"
copy_deps /sbin/mkfs.xfs
copy_deps /sbin/xfs_repair
copy_deps /usr/sbin/xfs_growfs
copy_deps /usr/sbin/xfs_io
copy_glob /usr/sbin "xfs*"
copy_deps /bin/btrfs
copy_glob /bin "btrfs*"

# This utils are using by
# go mod k8s.io/cloud-provider-openstack/pkg/util/mount
copy_deps /bin/udevadm
copy_deps /lib/udev/rules.d
copy_deps /bin/findmnt
