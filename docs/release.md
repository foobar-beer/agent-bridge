# Releasing

A release is made on your own machine from a clean and current `main`. `git status --short` must print nothing,
because the build takes the files as they are in your directory:

```
git switch main
git pull
git status --short
```

Run the tests on this commit, on Linux and on a Mac:

```
go test -count=1 ./...
```

Then tag the commit and build the files:

```
git tag v1.2.3
rm -rf dist
go run ./release -tag v1.2.3
```

When the build is fine, publish the tag and the files:

```
git push origin v1.2.3
gh release create v1.2.3 --verify-tag --title v1.2.3 --generate-notes \
  dist/agent-bridge-v1.2.3-*.tar.gz dist/checksums.txt dist/agentbridge.rb
```

`go run ./release` writes these files to `dist`:

- `agent-bridge-v1.2.3-<system>-<processor>.tar.gz` for `darwin` and `linux` on `amd64` and `arm64`, each
  with the program, `LICENSE`, `LICENSE-THIRD-PARTY.txt` and `README.md`
- `checksums.txt` with their SHA-256 checksums
- `agentbridge.rb`, the Homebrew formula with the same checksums

`LICENSE-THIRD-PARTY.txt` has the licenses of Go and of all modules that are part of the program for that platform.
The build takes them from the module cache and stops when a module has none. The license of the Unicode data in some of
them is in `release/UNICODE-LICENSE.txt`.

For a tag with a suffix such as `v1.2.3-rc.1` add `--prerelease` to the last command. The installer takes a
pre-release only when its version is given.

The release is built by a small Go program in this repository and not by GoReleaser, because one pure Go
binary for four platforms needs little more than `go build`. The same commit and Go version produce the same
bytes, so anybody can build an archive again and compare the checksum.

## Homebrew

The formula is called `agentbridge` and installs the command `agent-bridge`. It is in the repository
[homebrew-tap](https://github.com/foobar-beer/homebrew-tap). After every release copy `dist/agentbridge.rb` to
`Formula/agentbridge.rb` there. Leave out pre-releases, because `brew upgrade` would give them to everybody.
