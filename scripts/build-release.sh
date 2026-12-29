#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
out=${1:-dist}
version=${2:-${VERSION:-$(git describe --tags --exact-match --match 'v*' 2>/dev/null || echo dev)}}
version=${version#v}
if [[ $version != dev && ! $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    printf 'Expected vX.Y.Z, X.Y.Z or dev, got %q\n' "$version" >&2
    exit 1
fi

epoch=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || echo 315532800)}
export CGO_ENABLED=0 TZ=UTC
host=$(go env GOHOSTOS)/$(go env GOHOSTARCH)
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
mkdir "$stage/files" "$stage/release"
docs=(README.md TESTING.txt LICENSE docs/syncpod.png docs/syncpod-dark.png)
docs+=(docs/fat32.md docs/voiceover.md)
for doc in "${docs[@]}"; do
    install -D -m 644 "$doc" "$stage/files/$doc"
done

binaries=()
archives=()
host_binary=
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64; do
    os=${target%/*}
    arch=${target#*/}
    name=syncpod_${version}_${os}_${arch}
    bin=syncpod
    if [[ $os == windows ]]; then
        bin=syncpod.exe
    fi
    binary=syncpod-$os-$arch${bin#syncpod}
    GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false \
        -ldflags="-s -w -X main.version=$version" -o "$stage/$binary" .
    if [[ $target == "$host" ]]; then
        [[ $("$stage/$binary" --version) == "syncpod $version" ]]
        "$stage/$binary" --help > /dev/null
        host_binary=$binary
        host_name=$bin
    fi
    install -m 755 "$stage/$binary" "$stage/files/$bin"
    binaries+=("$binary")
    if [[ $os == windows ]]; then
        archive=$name.zip
        (
            cd "$stage/files"
            touch -d "@$epoch" "$bin" "${docs[@]}"
            zip -q -X -9 "../release/$archive" "$bin" "${docs[@]}"
            unzip -tq "../release/$archive"
        )
    else
        archive=$name.tar.gz
        tar --owner=0 --group=0 --numeric-owner --mtime="@$epoch" \
            -C "$stage/files" -cf - "$bin" "${docs[@]}" |
            gzip -n -9 > "$stage/release/$archive"
        tar -tzf "$stage/release/$archive" > /dev/null
    fi
    archives+=("$archive")
done

(cd "$stage" && sha256sum "${binaries[@]}" > SHA256SUMS)
(cd "$stage/release" && sha256sum "${archives[@]}" > SHA256SUMS)
mkdir -p "$out/release/$version"
for file in "${binaries[@]}"; do
    install -m 755 "$stage/$file" "$out/$file"
done
if [[ -n $host_binary ]]; then
    install -m 755 "$stage/$host_binary" "$out/$host_name"
fi
install -m 644 "$stage/SHA256SUMS" "$out/SHA256SUMS"
for file in "${archives[@]}" SHA256SUMS; do
    install -m 644 "$stage/release/$file" "$out/release/$version/$file"
done
(cd "$out/release/$version" && sha256sum --strict -c SHA256SUMS)
if [[ -n ${GITHUB_OUTPUT:-} ]]; then
    printf 'version=%s\n' "$version" >> "$GITHUB_OUTPUT"
fi
