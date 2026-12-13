// Package zipcmd is the zip command: Info-ZIP's grammar and behavior for the
// subset of its options the rig's scripts and curl-for-win use, on every
// platform, in pure Go.
//
// zip [-options] archive [input ...]: each input is stored under its path
// with the leading "./" and "/" removed, a directory as its own entry and,
// with -r, everything under it. A ".." in a path is stored as it is given,
// as Info-ZIP stores it: where it leads is the system's to say. After a
// symbolic link that is the parent of what the link leads to, and on
// Windows, which takes a ".." out of a path before it reads a link, the
// directory the link is in. An input named more than once is stored
// once; two paths that map to one name are a usage error. An archive that
// exists is updated: an input replaces the entry of its name, or leaves it
// as it is when the input cannot be read; the rest are kept, and so are the
// archive's permissions, where a new archive is created through the umask.
// The archive is never one of its own inputs. Options: -r, -q, -0 through
// -9, -X, -@, -o, -j, -D, -h, -v. An archive named "-" is written to
// standard output, and the entry lines then go to standard error. Symbolic
// links are followed, as Info-ZIP does without -y, and -r walks into a link
// to a directory, but for one that leads back to a directory it is under,
// which is stored as an entry and reported, where Info-ZIP walks it for as
// deep as the system resolves the path. A FIFO or a device is never opened:
// it is skipped with a warning. Under -r a directory that cannot be read is
// stored as its entry and reported, and the status is 18, where Info-ZIP
// says nothing of it and ends 0. A file that deflate does not shrink is
// deflated all the same, where Info-ZIP would store it. Anything else is a
// usage error.
//
// -o dates the archive at the latest of its entries, each read as Info-ZIP
// reads it: at the universal time it carries, or, with the DOS fields alone,
// at that wall clock in the local zone.
//
// Exit status is Info-ZIP's: 0, 3 for an archive that is not a zip file, 10
// when an update cannot create the file it is written to, 12 when there is
// nothing to do, 15 when the archive cannot be opened or written, 16 for a
// usage error, 18 when an input could not be read. Diagnostics go to
// standard error in Info-ZIP's words.
package zipcmd
