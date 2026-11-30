#!/usr/bin/env bash
# Build the static Nginx used as the Reality SNI guard core: unmodified upstream
# Nginx and OpenSSL, musl, linux amd64 and arm64, stream modules only.
#
# Nginx's configure runs its feature tests, so the arm64 build needs the host to
# execute aarch64 binaries (qemu-user registered with binfmt_misc). The test
# programs are linked statically, so qemu needs no aarch64 sysroot.
set -euo pipefail
version=1.30.8
nginx_sha256=f867314ada32e717b949930859656c48a72dc6657aec598db58af2f98a40e1c1
openssl_version=3.5.9
openssl_sha256=603f5602e2eef00d77fbd429d34dcd5822bb301757a1bc9cdb24c670f1eb859a
zig_version=0.17.1
zig_sha256=3581863e3cbcfd0fce0efc682ce7e9e93da96668a977791d356a26d2a7e9b17a
revision=1
# Fixed timestamp for OpenSSL's build info and the archive entries.
epoch=1764374400
for tool in curl tar xz gzip sha256sum readelf make perl; do
  command -v "$tool" >/dev/null || { printf 'Required build tool unavailable: %s\n' "$tool" >&2; exit 1; }
done
[[ $(uname -s) == Linux && $(uname -m) == x86_64 ]] || { echo 'build-nginx.sh runs on linux x86_64.' >&2; exit 1; }
[[ -e /proc/sys/fs/binfmt_misc/qemu-aarch64 ]] || { echo 'The arm64 build needs qemu-aarch64 registered with binfmt_misc.' >&2; exit 1; }
output=${OUTPUT_DIRECTORY:?Set OUTPUT_DIRECTORY to an absolute output directory}
[[ $output == /* ]] || { echo 'OUTPUT_DIRECTORY must be absolute.' >&2; exit 1; }
mkdir -p -- "$output"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
jobs=$(nproc)

fetch() { # url digest file
  curl --fail --silent --show-error --location --max-redirs 3 --proto '=https' --tlsv1.2 -o "$work/$3" "$1"
  printf '%s  %s\n' "$2" "$work/$3" | sha256sum --check --strict --quiet
}
fetch "https://nginx.org/download/nginx-$version.tar.gz" "$nginx_sha256" nginx.tar.gz
fetch "https://github.com/openssl/openssl/releases/download/openssl-$openssl_version/openssl-$openssl_version.tar.gz" "$openssl_sha256" openssl.tar.gz
fetch "https://ziglang.org/download/$zig_version/zig-x86_64-linux-$zig_version.tar.xz" "$zig_sha256" zig.tar.xz
mkdir -p "$work/zig"
tar -xJf "$work/zig.tar.xz" -C "$work/zig" --strip-components=1
export ZIG_GLOBAL_CACHE_DIR=$work/zig-cache ZIG_LOCAL_CACHE_DIR=$work/zig-cache SOURCE_DATE_EPOCH=$epoch LC_ALL=C TZ=UTC

for arch in amd64 arm64; do
  case $arch in
    amd64) target=x86_64-linux-musl openssl_target=linux-x86_64 ;;
    arm64) target=aarch64-linux-musl openssl_target=linux-aarch64 ;;
  esac
  name=nginx-$version-qui.$revision-linux-$arch
  build=$work/build-$arch
  mkdir -p "$build/bin" "$work/$name"
  # Wrappers keep CC a single word for both configure scripts.
  printf '#!/bin/sh\nexec %q cc -target %s "$@"\n' "$work/zig/zig" "$target" > "$build/bin/cc"
  printf '#!/bin/sh\nexec %q ar "$@"\n' "$work/zig/zig" > "$build/bin/ar"
  printf '#!/bin/sh\nexec %q ranlib "$@"\n' "$work/zig/zig" > "$build/bin/ranlib"
  chmod 0755 "$build/bin/cc" "$build/bin/ar" "$build/bin/ranlib"
  tar -xzf "$work/openssl.tar.gz" -C "$build"
  tar -xzf "$work/nginx.tar.gz" -C "$build"
  (
    cd "$build/openssl-$openssl_version"
    CC=$build/bin/cc AR=$build/bin/ar RANLIB=$build/bin/ranlib ./Configure "$openssl_target" \
      no-shared no-tests no-docs no-apps no-module no-engine no-legacy no-dso no-async no-comp \
      --prefix=/qui-openssl --libdir=lib
    make -j"$jobs" build_libs >/dev/null
    make install_dev DESTDIR="$build/sysroot" >/dev/null
  )
  (
    cd "$build/nginx-$version"
    # Relative include and library paths keep work-directory names out of the
    # configure arguments that `nginx -V` prints; the Agent always passes -p
    # and -c, so the compiled prefix is never used. musl's CMSG_NXTHDR trips
    # clang's -Wsign-compare, which Nginx compiles with -Werror.
    CC=$build/bin/cc ./configure --crossbuild=Linux::"${target%%-*}" \
      --prefix=/var/empty/qui-nginx --conf-path=nginx.conf --error-log-path=stderr --pid-path=nginx.pid \
      --without-http --without-pcre --without-poll_module --without-select_module \
      --with-stream --with-stream_ssl_module --with-stream_ssl_preread_module \
      --without-stream_limit_conn_module --without-stream_access_module --without-stream_geo_module \
      --without-stream_split_clients_module --without-stream_return_module --without-stream_set_module \
      --without-stream_upstream_hash_module --without-stream_upstream_least_conn_module \
      --without-stream_upstream_random_module --without-stream_upstream_zone_module --without-stream_pass_module \
      --with-cc-opt="-O2 -Wno-sign-compare -I../sysroot/qui-openssl/include" \
      --with-ld-opt="-static -s -L../sysroot/qui-openssl/lib" >/dev/null
    make -j"$jobs" >/dev/null
  )
  binary=$work/$name/nginx
  cp "$build/nginx-$version/objs/nginx" "$binary"
  chmod 0755 "$binary"
  readelf -l "$binary" > "$work/program-headers"
  readelf -d "$binary" > "$work/dynamic-section"
  if grep -q INTERP "$work/program-headers" || grep -q NEEDED "$work/dynamic-section"; then
    echo 'Expected a static ELF without PT_INTERP or DT_NEEDED.' >&2
    exit 1
  fi
  # The guard needs these modules; a configure change that drops one must fail
  # here, not on a node.
  "$binary" -V 2>"$work/nginx-V"
  for module in --with-stream --with-stream_ssl_module --with-stream_ssl_preread_module; do
    grep -q -- "$module" "$work/nginx-V" || { printf 'Built nginx lacks %s\n' "$module" >&2; exit 1; }
  done
  grep -q "nginx/$version" "$work/nginx-V"
  cp "$build/nginx-$version/LICENSE" "$work/$name/LICENSE"
  cp "$build/openssl-$openssl_version/LICENSE.txt" "$work/$name/LICENSE.openssl"
  digest=$(sha256sum "$binary"); digest=${digest%% *}
  printf 'nginx=%s\nnginx_sha256=%s\nopenssl=%s\nopenssl_sha256=%s\nzig=%s\nzig_sha256=%s\ntarget=%s\nbinary_sha256=%s\n' \
    "$version" "$nginx_sha256" "$openssl_version" "$openssl_sha256" "$zig_version" "$zig_sha256" "$target" "$digest" > "$output/$name.provenance.txt"
  tar -c -C "$work" --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner "$name" | gzip -n > "$output/$name.tar.gz"
done
