#!/bin/sh
# Installs agent-bridge from a GitHub release. Run it with --help for the options.
set -eu

name=agent-bridge
repo=foobar-beer/agent-bridge
releases=https://github.com/$repo/releases

usage() {
	cat <<EOF
Usage: install.sh [--version VERSION] [--dir DIRECTORY]

Installs $name from $releases.

  --version VERSION  a release such as v1.2.3 (default: the newest one)
  --dir DIRECTORY    where the program goes (default: ~/.local/bin)

A public repository needs no login. For a private one the script uses the login of gh, the GitHub
command line, or a token in GH_TOKEN or GITHUB_TOKEN.
EOF
}

die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

cleanup() {
	[ -z "$staged" ] || rm -f "$staged"
	[ -z "$tmp" ] || rm -rf "$tmp"
}

# platform prints the system the way the archives name it, for example linux-amd64.
platform() {
	os=$(uname -s)
	arch=$(uname -m)
	case $os in
	Linux) os=linux ;;
	Darwin)
		os=darwin
		# A shell under Rosetta reports x86_64 on a Mac with Apple silicon.
		[ "$(sysctl -n sysctl.proc_translated 2>/dev/null)" != 1 ] || arch=arm64
		;;
	*) die "there is no build for $os, only for Linux and macOS" ;;
	esac
	case $arch in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "there is no build for $arch, only for amd64 and arm64" ;;
	esac
	echo "$os-$arch"
}

# https is curl for every request of this script.
https() {
	curl -sSL --proto '=https' --connect-timeout 20 --retry 2 "$@"
}

missing() {
	if [ -n "$tag" ]; then
		echo "there is no release $tag with a checksums.txt"
	else
		echo "there is no release yet or only a pre-release, which needs --version"
	fi
}

# from_public downloads without a login. It returns 1 when GitHub answers "not found", which is also
# the answer for a private repository.
from_public() {
	command -v curl >/dev/null || return 1
	if [ -z "$tag" ]; then
		answer=$(https -I -o /dev/null -w '%{http_code} %{url_effective}' "$releases/latest") ||
			die "cannot reach github.com"
		case $answer in
		"200 "*/releases/tag/*) tag=${answer##*/} ;;
		"200 "*) die "$(missing), see $releases" ;;
		"404 "*) return 1 ;;
		*) die "github.com answered with status ${answer%% *}, try again later" ;;
		esac
	fi
	archive=$name-$tag-$target.tar.gz
	for file in checksums.txt "$archive"; do
		answer=$(https -o "$tmp/answer" -w '%{http_code}' "$releases/download/$tag/$file") ||
			die "the download of $file failed"
		case $answer in
		200) mv "$tmp/answer" "$tmp/$file" ;;
		404)
			# Without checksums the release is unknown or private. With them it only lacks the archive.
			[ "$file" = "$archive" ] || return 1
			;;
		*) die "github.com answered with status $answer, try again later" ;;
		esac
	done
}

# from_gh uses the login of the GitHub command line.
from_gh() {
	command -v gh >/dev/null || return 1
	newest=$tag
	[ -n "$newest" ] ||
		newest=$(gh api --hostname github.com "repos/$repo/releases/latest" --jq .tag_name </dev/null 2>>"$tmp/log") ||
		return 1
	archive=$name-$newest-$target.tar.gz
	gh release download "$newest" --repo "github.com/$repo" --dir "$tmp" \
		--pattern checksums.txt --pattern "$archive" </dev/null 2>>"$tmp/log" || return 1
	tag=$newest
}

# https_token adds the token. It goes through standard input, because everybody on the machine can
# read a command line. A here-document also keeps it out of the trace of sh -x.
https_token() {
	https -f --config - "$@" 2>>"$tmp/log" <<EOF
header = "Authorization: Bearer ${GH_TOKEN:-${GITHUB_TOKEN:-}}"
EOF
}

# from_token uses the API, because the download links of a private release accept no token.
from_token() {
	command -v curl >/dev/null || return 1
	[ -n "${GH_TOKEN:+set}${GITHUB_TOKEN:+set}" ] || return 1
	if [ -n "$tag" ]; then release=tags/$tag; else release=latest; fi
	https_token -o "$tmp/release.json" "https://api.github.com/repos/$repo/releases/$release" || return 1
	# One line per value. In the list of files the address of a file comes before its name.
	# shellcheck disable=SC2020
	tr '{},' '\n\n\n' <"$tmp/release.json" >"$tmp/release.txt"
	tag=$(awk -F '"' '$2 == "tag_name" { print $4; exit }' "$tmp/release.txt")
	archive=$name-$tag-$target.tar.gz
	for file in checksums.txt "$archive"; do
		url=$(awk -F '"' -v file="$file" '
			$2 == "url" { url = $4 }
			$2 == "name" && $4 == file { print url; exit }' "$tmp/release.txt")
		[ -n "$url" ] || continue
		https_token -H 'Accept: application/octet-stream' -o "$tmp/$file" "$url" ||
			die "the download of $file failed: $(cat "$tmp/log")"
	done
}

sha256() {
	if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi <"$1" | cut -d ' ' -f 1
}

main() {
	tag='' dir='' tmp='' staged=''
	while [ $# -gt 0 ]; do
		case $1 in
		--version | --dir)
			[ -n "${2:-}" ] || die "$1 needs a value"
			if [ "$1" = --dir ]; then dir=$2; else tag=$2; fi
			shift 2
			;;
		-h | --help)
			usage
			exit 0
			;;
		*) die "unknown argument $1, see --help" ;;
		esac
	done
	[ -n "$dir" ] || dir=${HOME:?}/.local/bin
	case $tag in
	*[!0-9A-Za-z.-]*) die "$tag is not a version such as v1.2.3" ;;
	[0-9]*) tag=v$tag ;;
	esac
	command -v curl >/dev/null || command -v gh >/dev/null || die "curl or gh is needed for the download"
	target=$(platform) || exit 1

	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM
	tmp=$(mktemp -d) || die "cannot create a temporary directory"
	: >"$tmp/log"
	from_public || from_gh || from_token || {
		cat "$tmp/log" >&2
		# GitHub answers "not found" in both cases.
		die "found nothing to install on $releases. Either $(missing)." \
			"Or the repository is private and needs a login that can read it:" \
			"run 'gh auth login' or set GH_TOKEN."
	}
	[ -f "$tmp/checksums.txt" ] || die "release $tag has no checksums.txt"
	[ -f "$tmp/$archive" ] || die "release $tag has no $archive"

	want=$(awk -v file="$archive" '$2 == file { print $1 }' "$tmp/checksums.txt")
	[ -n "$want" ] || die "checksums.txt of release $tag does not list $archive"
	got=$(sha256 "$tmp/$archive")
	[ "$got" = "$want" ] || die "$archive has the checksum '$got' instead of '$want'"
	tar -xzf "$tmp/$archive" -C "$tmp" || die "cannot unpack $archive"

	mkdir -p "$dir" || die "cannot create $dir"
	dir=$(CDPATH='' cd "$dir" && pwd) || die "cannot open $dir"
	[ ! -d "$dir/$name" ] || die "$dir/$name is a directory"
	# The program is complete and proven to run before one rename puts it in place.
	staged=$(mktemp "$dir/.$name.XXXXXX") || die "cannot write to $dir"
	cat "$tmp/${archive%.tar.gz}/$name" >"$staged" || die "cannot write to $dir"
	chmod 755 "$staged"
	version=$("$staged" version) || die "the downloaded program does not run on this system"
	mv -f "$staged" "$dir/$name" || die "cannot replace $dir/$name"
	staged=''

	echo "Installed $version as $dir/$name."
	case :$PATH: in
	*:"$dir":*) ;;
	*)
		echo "$dir is not on your PATH. Add this line to the startup file of your shell:"
		echo "  export PATH=\"$dir:\$PATH\""
		;;
	esac
}

# A download that breaks off runs nothing: before this line there are only definitions and the braces
# make half of the line a syntax error.
{ main "$@"; }
