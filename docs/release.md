# Releasing

A tag that starts with `v` makes a release:

```
git tag v1.2.3
git push origin v1.2.3
```

The [release workflow](../.github/workflows/release.yml) first runs the tests on Linux and macOS. Then it
publishes the files that `go run ./release -tag v1.2.3` writes to `dist`:

- `agent-bridge-v1.2.3-<system>-<processor>.tar.gz` for `darwin` and `linux` on `amd64` and `arm64`, each
  with the program, `LICENSE` and `README.md`
- `checksums.txt` with their SHA-256 checksums
- `agentbridge.rb`, the Homebrew formula with the same checksums

A tag with a suffix such as `v1.2.3-rc.1` becomes a pre-release. The installer takes one only when its
version is given.

The release is built by a small Go program in this repository and not by GoReleaser, because one pure Go
binary for four platforms needs little more than `go build` and every pull request can run the same code
without another tool. The same commit and Go version produce the same bytes, so anybody can build an archive
again and compare the checksum.

## Homebrew

The formula is called `agentbridge` and installs the command `agent-bridge`. Homebrew downloads without a
login, so it works only when this repository is public. It also needs a tap, which is a repository named
`homebrew-<something>` with the formula in `Formula/agentbridge.rb`. After every release the file
`agentbridge.rb` of the release goes there.

## Tests on GitHub

Every pull request and every push to `main` is tested on Linux. The macOS tests run before a release and when
somebody starts the CI workflow by hand, because macOS minutes are expensive in a private repository. The
tests of sandboxes skip themselves on a machine that allows no PID namespaces.
