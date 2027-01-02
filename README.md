# compress

Compression and archiving for the toolchain, in pure Go: a library for
streaming zstd, gzip, xz, lz4 and bzip2, and the `tar`, `xz`, `gzip`, `zstd`,
`zip` and `unzip` commands built on it, released for every platform the rig
runs on and pinned through aqua like every other tool. Exists because the
rig's builds took `tar`, `xz`, `gzip` and `unzip` from whatever the host had:
GNU tar on Linux, bsdtar on macOS, Homebrew's on a runner, none of it pinned.
One module, one set of behaviors, verified releases.

## The library

The library is primordium's `compress` package, moved here so it can ship
binaries. zstd decompression is built in; the other formats register
themselves on import, and each format package is a codec of its own, a
`NewReader` and a `NewWriter` (bzip2 a `NewReader` only: Go has no encoder),
for a consumer that names its format, as one building an archive does:

```go
import (
    "github.com/forkcloser/go-compress"
    "github.com/forkcloser/go-compress/gzip"
    _ "github.com/forkcloser/go-compress/xz"
)

reader, err := compress.Decompress(stream) // the format from its magic bytes
writer, err := gzip.NewWriter(file)        // tar.NewWriter(writer) builds a .tar.gz
```

`Compress` is the zstd encoder, `Decompress` picks the decoder by magic (an
`*os.File` or `*bytes.Reader` of xz is decoded in parallel from its block
index, its offset left where it was),
`ReadAhead` runs a serial decoder a few blocks ahead of a slow consumer,
`Tar` archives an `fs.FS` as `archive/tar` writes a tree, and `Untar`
extracts into an `*os.Root`, which holds every entry inside its directory at
the OS level, and reads its reader to the end, where a compressed stream
keeps its check; the library opens no path of its own. Every error wraps
one of five classes, for `errors.Is`: `ErrUnknownFormat` (no registered
format's magic), `ErrCorrupt` (a stream its decoder refuses, or cut short),
`ErrSource` (the reader underneath failed, its error in the chain),
`ErrDestination` (the writer underneath failed, likewise) and `ErrClosed` (a
Read or Write after Close). The cause stays in the chain.

## The commands

Each command keeps the grammar, output and exit statuses of the tool it
stands in for, for the subset of options the rig's scripts, curl-for-win and
actions/cache use, and refuses anything else as a usage error rather than
guessing.

- **tar**: `-c`, `-x`, `-t`; `-f`, `-C`, `-v`, `-T`, `-p`, `-m`, `-P`; `-z`,
  `-J`, `-j` (reading only), `--zstd`, `--lz4`, `-a` (a name whose suffix
  asks for bzip2, compress, lzip, lzma or lzop is refused: none is written
  here), `-I`
  (`--use-compress-program`); `--strip-components`, `--no-same-owner`,
  `--no-same-permissions`, `--format`, `--posix`, `--owner`, `--group`,
  `--numeric-owner`, `--mtime`, `--sort`, `--no-recursion`, `--recursion`,
  `--exclude`, `--delay-directory-restore`, `--no-delay-directory-restore`,
  `--force-local`, and `--gunzip` and `--ungzip` for `-z`. The old-style first argument
  (`xf`, `cvzf`) and clustered short options work as in GNU tar, and a long
  option may be given as any prefix of its name GNU tar takes, which is one
  that begins no other option of GNU tar's (`--strip 1`, and not `--li`); a read
  without a compression flag picks the decoder by magic, and a known
  compressor given to `-I` (`zstd`, `zstdmt`, `unzstd`, `gzip`, `xz`, …) is
  the built-in codec, any other a filter run with `-d` to read. A zstd
  frame may declare a window of 128 MiB at most, or of two to the power N
  under `-I 'unzstd --long=N'`, both as for zstd itself: that is how an
  archive written with `zstd --long=30` is read. Extraction
  goes through `os.Root`, so no entry, however named or linked, lands outside
  the destination; `-P` is GNU's `--absolute-names`, the exception it names:
  names keep their leading slash and `..`, and land where the system finds
  them, any symbolic link on the way followed, which is
  what actions/cache archives with (its manifest names a cache outside the
  workspace as `../…`). Exit 0, 1 when a file changed while it was
  archived, 2 after any error, 64 for a usage error.
- **xz**, **gzip** and **zstd**: files compressed beside themselves,
  decompressed back by suffix, standard streams when no file is named;
  `-c`, `-d`, `-f`, `-k`, `-q`, `-t`, the levels (`-1`…`-9`, zstd's up to
  `-19`), gzip's `-n`/`-N`, zstd's `--rm` and `--long[=N]`. xz and gzip remove their input
  unless `-k`; zstd keeps it unless `--rm`, as the tools do. `unxz`, `xzcat`,
  `gunzip`, `zcat`, `unzstd` and `zstdcat` are the same binaries invoked by
  those names. xz and gzip take a long option as any unambiguous prefix of
  its name, as getopt_long does; zstd takes whole names, as its own parser
  does. zstd reads a frame whose window is 128 MiB at most, or two to the
  power N under `--long=N`, as zstd itself does. Exit 0, 1 after an error, 2
  after a warning alone (zstd has no warning status: 1).
- **zip**: `zip [-options] archive [input ...]` with `-r`, `-q`, `-0`…`-9`,
  `-X`, `-@`, `-o`, `-j`, `-D`; an existing archive is updated, `-` writes
  to standard output, names come from standard input under `-@`, and `-X`
  leaves only the DOS time fields, which is how curl-for-win packs. Exit
  statuses are Info-ZIP's: 12 for nothing to do, 16 for a usage error, 18
  for an input that could not be read.
- **unzip**: `unzip [-options] archive[.zip] [member ...] [-x member ...]
  [-d dir]` with `-q`, `-o`, `-n`, `-l`, `-t`, `-p`, `-j`; patterns take `*`,
  `?`, a bracket list such as `[a-f]` or `[!abc]`, and a backslash that makes
  the next character itself. Extraction goes through `os.Root` like tar's.
  Exit statuses are Info-ZIP's: 1 after a warning, 9 for a missing archive,
  10 for a usage error, 11 when no member matched; an encrypted member is
  skipped (5), as is one of a compression method or a version of the format
  it cannot read (81).

xz's compression ratio is forkcloser/go-xz's, below the C tool's at the same
preset; decoding is at parity.

## Releasing

Tag `vX.Y.Z`; the release workflow builds every binary for
darwin/arm64, linux/amd64, linux/arm64, windows/amd64 and windows/arm64, one
`tar.gz` archive per platform carrying them all, with a `checksums.txt`
signed keyless by the workflow. This is the reference entry for a consumer's
local aqua registry; `gtar` is the same `tar` under the name curl-for-win
calls on macOS:

```yaml
- type: github_release
  repo_owner: forkcloser
  repo_name: go-compress
  description: tar, xz, gzip, zstd, zip and unzip in pure Go (forkcloser/go-compress)
  asset: compress_{{trimV .Version}}_{{.OS}}_{{.Arch}}.tar.gz
  format: tar.gz
  files:
    - name: tar
    - name: gtar
      src: tar
    - name: xz
    - name: gzip
    - name: zstd
    - name: zip
    - name: unzip
  checksum:
    type: github_release
    asset: checksums.txt
    algorithm: sha256
    cosign:
      bundle:
        type: github_release
        asset: checksums.txt.sigstore.json
      opts:
        - --certificate-identity
        - https://github.com/forkcloser/go-compress/.github/workflows/release.yaml@refs/tags/{{.Version}}
        - --certificate-oidc-issuer
        - https://token.actions.githubusercontent.com
  supported_envs:
    - darwin/arm64
    - linux/amd64
    - linux/arm64
    - windows/amd64
    - windows/arm64
```

Releases through v0.3.0 were made as forkcloser/compress, the repository's
name until then: their module path is `github.com/forkcloser/compress`, and
the certificate identity that signed their `checksums.txt` reads
`forkcloser/compress` where the entry above reads `forkcloser/go-compress`.
