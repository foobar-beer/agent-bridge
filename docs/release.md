# Releasing

A release is made on your own machine. Run the tests on Linux and on a Mac first:

```
go test -count=1 ./...
```

Then tag the commit, build the files and publish them:

```
git tag v1.2.3
git push origin v1.2.3
go run ./release -tag v1.2.3
gh release create v1.2.3 --verify-tag --title v1.2.3 --generate-notes \
  dist/agent-bridge-v1.2.3-*.tar.gz dist/checksums.txt dist/agentbridge.rb
```

`go run ./release` writes these files to `dist`:

- `agent-bridge-v1.2.3-<system>-<processor>.tar.gz` for `darwin` and `linux` on `amd64` and `arm64`, each
  with the program, `LICENSE` and `README.md`
- `checksums.txt` with their SHA-256 checksums
- `agentbridge.rb`, the Homebrew formula with the same checksums

For a tag with a suffix such as `v1.2.3-rc.1` add `--prerelease` to the last command. The installer takes a
pre-release only when its version is given.

The release is built by a small Go program in this repository and not by GoReleaser, because one pure Go
binary for four platforms needs little more than `go build`. The same commit and Go version produce the same
bytes, so anybody can build an archive again and compare the checksum.

## Homebrew

The formula is called `agentbridge` and installs the command `agent-bridge`. Homebrew downloads without a
login, so it works only when this repository is public. It also needs a tap, which is a repository named
`homebrew-<something>` with the formula in `Formula/agentbridge.rb`. After every release the file
`agentbridge.rb` of the release goes there.
