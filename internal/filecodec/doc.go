// Package filecodec is the engine behind the xz, gzip and zstd commands:
// the file-by-file behavior they share, as the tools of those names behave.
//
// With no file, or "-", the command filters standard input to standard
// output. With files, each is compressed to its name plus the format's
// suffix, or decompressed to its name without it, the result taking the
// original's mode and modification time (under gzip's --name a decompressed
// file takes the name and time its stream records), and the original is
// removed unless --keep or --stdout (zstd keeps it unless --rm). An
// existing result is not overwritten without --force; compressed data is
// not written to a terminal without --force. Nor, without --force, is an
// input taken that is a symbolic link or, for xz and gzip, a file with
// other names: gzip skips it where the result is a file, xz only where it
// would then be removed, zstd skips the symbolic link wherever the result
// goes. A run that a signal ends while it writes a result removes what it
// wrote of it and leaves the original. A decompressed result is made when
// its stream gives its first bytes: an input that is no stream leaves what
// holds the result's name, under --force too.
//
// Exit status is the tools': 0, 1 after an error, and after a warning alone
// (a file skipped for its suffix or for being a link, an existing result
// left alone, input that goes on after the end of a gzip stream) the tool's
// own: 2 for xz and gzip, 1 for zstd. For xz an existing result is an
// error. For gzip, as for GNU gzip, a symbolic link is one too, a file
// that already has the suffix is said and leaves the status alone, and
// zeros from a stream's end to the input's are padding, not said at all. Diagnostics go to
// standard error prefixed with the tool's name.
package filecodec
