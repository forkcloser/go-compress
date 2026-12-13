// Package tarcmd is the tar command: GNU tar's grammar and behavior for the
// subset of its options the rig's scripts, curl-for-win and actions/cache
// use, on every platform, in pure Go.
//
// Modes: --create (-c), --extract (-x, --get) and --list (-t). Options: -f,
// -C, -v, -z (--gzip, --gunzip, --ungzip), -J, -j, --zstd, --lz4, -a, -p,
// -m, -T, --strip-components, --no-same-owner, --no-same-permissions,
// --format, --owner, --group, --numeric-owner, --mtime, --sort,
// --no-recursion, --recursion, --exclude, -P (--absolute-names), -I
// (--use-compress-program), --posix, --delay-directory-restore,
// --no-delay-directory-restore and --force-local (accepted: directory
// metadata is always restored last, with either, and there are no remote
// archives), --help, --version. The
// first argument may be an old-style option bundle (xf, cvzf); short options
// cluster (-xzf); long options take their argument after '=' or as the next
// word and may be given as any prefix of their name GNU tar takes: one that
// begins no other of all the options GNU tar has. -T - reads the names from
// standard input, once, and not in a run that reads the archive from there.
// Anything else is a usage error. Members named for --extract or
// --list, on the command line or in -T files, select the entries taken: a
// name as the archive carries it, or a directory with everything under it;
// one no entry carries is reported and the status is 2. A sparse member is
// extracted with its holes left as holes. A symbolic link is extracted
// with the time its entry states, but on Windows, where it keeps the time
// it was made at. An entry is extracted as the
// user who runs the command, whoever owns it in the archive and whoever
// that user is: --no-same-owner is accepted as what is done, and
// --same-owner, which GNU tar takes and which is its default for the
// superuser, is a usage error.
//
// A file that comes under a second name, a hard link or a name given
// twice, is archived once: the second entry is a hard link to the first,
// as GNU tar's is. What the link's target loses of that first name is said
// when the link is archived, where GNU tar says it of every file it notes
// as one that may come again, whether or not it does.
//
// A member the format cannot carry is reported and left out, and the run
// goes on: under --format=ustar, a name that is not ASCII or is too long to
// split, and an owner or a group too large for its field.
//
// Exit status is GNU's: 0, 1 when a file or a directory changed while it
// was archived (it is reported, and the archive is whole), 2 after any
// error (a fatal one stops the run, a per-member one is reported and the
// run goes on); and 64 for a usage error.
// Diagnostics go to standard error prefixed "tar: ".
//
// A member's name is printed, by --list and by -v, as GNU tar quotes it by
// default: a backslash doubled, a control character as C writes it (\n,
// \t) or in octal (\033), and in octal every byte that is no character
// that prints in the environment's encoding. That encoding is UTF-8 when
// the first that is set of LC_ALL, LC_CTYPE and LANG names it, after its
// "." or alone, and ASCII otherwise, where GNU tar reads any encoding the
// C library knows; with none of the three set it is ASCII, as in the C
// locale, and UTF-8 on Windows.
//
// A name tar is given, on the command line or in a -T file, is unquoted, as
// GNU tar does by default: after a backslash, one of a, b, f, n, r, t and v,
// a "?" (DEL) or one to three octal digits are the character they write, a
// second backslash is one, and before anything else the backslash stays. So
// what a listing prints for a member names it. A \0 makes a name no member
// and no file has, where GNU tar ends the name at it. On Windows the name of
// a file --create is given is not unquoted: a backslash there separates the
// elements of a path.
//
// An archive is written plain, or in gzip, xz, zstd or lz4. bzip2 is read
// and not written: on --create, -j, and under -a a name with a suffix GNU
// tar gives to bzip2, compress, lzip, lzma or lzop, are usage errors,
// raised before the archive is opened. So are two compression options that
// name different programs, as for GNU tar: -z with -J, or -z with -I xz.
package tarcmd
