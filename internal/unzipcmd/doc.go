// Package unzipcmd is the unzip command: Info-ZIP's grammar and behavior
// for the subset of its options the rig's scripts use, on every platform,
// in pure Go. Options are read up to the archive's name, as Info-ZIP reads
// them: a word after it is a member's name, or an exclude after -x,
// whatever it begins with, but for the directory -d gives when none was
// given yet. A name that follows that directory still belongs to the list
// it stands in, where Info-ZIP drops it without a word. The archive is
// looked for as Info-ZIP looks: under its name, then with ".zip" added,
// then with ".ZIP", a directory passed over, and a file that holds no
// archive once that is said of it.
//
// The archive's name is a pattern, as it is to Info-ZIP, when a "*", a "?" or
// a "[" stands in it with no backslash before: its last element then stands
// for the files of its directory that it matches as a member's pattern would,
// one whose name begins with "." only when the pattern does. The run works on
// each as on one named alone, in the order the directory gives them, an empty
// line after each that another name follows unless -q, and ends with the
// highest of their statuses, 9 for a file that holds no archive, and on
// standard error Info-ZIP's count of how they ended, but under -p or three -q;
// under -t with two the count has no empty line before it. A pattern nothing
// matches, and one a single name matches that is no archive, is looked for as
// a name is; under three -q the line that closes a lookup which found no file
// is not written. Where the backslash separates the elements of a path it
// stands before nothing, the pattern's directory ends at the last separator or
// ":", letters match in either case, a name without a "." is matched as if it
// ended with one, and no name is hidden: the rules of Info-ZIP's build for
// Windows. That build has its own words and status 0 for a pattern that finds
// no archive: this command looks for it and ends there as it does everywhere.
//
// A comment can hold the signature of an end record. Of the signatures in
// the end of a file, the archive's end record is at the last one that
// begins where the directory it describes ends and whose comment ends where
// the file ends, as in a sound archive; without one, at the last whose
// comment ends where the file ends; without one, at the last. Info-ZIP
// reads the record at the last of all, out of the comment of an archive
// that has one there, which is then empty to it, or another archive.
//
// The comment of an archive is displayed after the line that names the
// archive, as Info-ZIP displays it, when the archive is listed, tested or
// extracted, and before anything is said of the archive: up to its first
// NUL byte, without its carriage returns, an escape character as "^[",
// every other byte as it is, and a line feed after it when it does not end
// with one. Nothing of it is written under -q or -p. The comment is the end
// record's, displayed too when the zip64 end record its locator leads to
// is not found. At the byte 0x13 Info-ZIP pauses, when it extracts: it
// writes "--- Press `Q' to quit, or any other key to continue ---" on
// standard error, waits for a key, covers the prompt, and ends there with
// status 0 when the key is Q. This command writes the prompt and what
// covers it, and reads no key: it goes on, as Info-ZIP does when nothing
// is there to read.
//
// The comment of a member is displayed the same way under -l, after the
// member's line, unless -q; a listing never pauses. Info-ZIP reads the
// bytes of a comment of a member made on FAT, HPFS, or NTFS at version
// 5.0 as an OEM code page, and displays them converted: this command
// displays them as written.
//
// An archive is read too when its file ends before the comment its end
// record says it has, which archive/zip refuses. What the file has of the
// comment is displayed, with no line feed added, then Info-ZIP's words on
// standard error, after an empty line: "caution:  zipfile comment
// truncated"; and the status is 1 when nothing worse happens. Under -q or
// -p, where no comment is displayed, nothing is said and the status is not
// raised: Info-ZIP finds the comment short as it displays it.
//
// An archive whose end record is not where the central directory it
// describes ends is read all the same, after Info-ZIP's words for the
// difference: a warning, and status 1, for bytes before the archive that
// it does not account for; an error, and status 2, for bytes that are
// missing, for a directory given no offset, and for one found at its
// offset as written when bytes are unaccounted for. The run ends with that
// status when nothing higher happens. A zip64 end record that is not where
// its locator says is looked for right before the locator, where it stands
// in an archive that follows other bytes, and read from there after
// Info-ZIP's line for it; a locator that leads to no record at either
// place, or past itself, makes the file no archive, in Info-ZIP's words.
// A zip64 end record that differs from the end record, in a field that one
// gives whole, is not the archive's: the end record is read as written.
// An end record of another disk than the first, by its own number, is
// Info-ZIP's warning that the file claims to be the last disk of several,
// said before the rest, and status 1; all ones there are the disk a zip64
// locator puts its record on, when that record is the archive's. A zip64
// locator is followed as Info-ZIP follows it, and not as archive/zip does,
// which takes one of a single disk alone: from an end record of the last
// of the disks the locator counts, or of a disk of all ones, to a record
// on the disk the locator names. From another end record, or to a record
// on another disk, it is not followed.
//
// An archive whose central directory does not read to the end its end
// record counts is worked on as far as its headers read, as Info-ZIP works
// on it. A directory that is at neither place, the offset moved or as
// written, is said not to be found: the run on that archive ends there,
// with status 3, or 51 when the offset as written is in a block of 8192
// bytes that begins at or after the end of the file, where Info-ZIP has
// nothing to read; no other name is tried. A header whose signature is not
// there, before the count is reached or once it is passed, is said by its
// number in the directory, before the members ahead of it are worked on,
// and the status is 3; a listing stops there without its totals. The count
// is the end record's sixteen bits, or all of a zip64 end record's.
// Info-ZIP, testing or extracting, numbers it among the members it works
// on. A header the file ends in is status 51 and no word, where Info-ZIP,
// unless it lists, names the member before as the one with a bad name.
// A header the file ends in the comment of is read, as Info-ZIP reads it:
// its member is worked on as those before it are, a listing displays what
// the file has of the comment with no line feed added, and the status is
// 51 after it. A header the file ends in the extra field of has a name
// and no member: Info-ZIP's "NAME:  bad extra field length (central)" is
// said, unless the archive is listed, and the status is 2, or 51 when the
// file has nothing of the field. Where the header has no name the line
// has none; Info-ZIP's has the name of the header before.
// An archive whose end record counts no header, in a directory of no
// length, is empty wherever the record puts that directory; Info-ZIP takes
// it for empty at offset 0 alone, and elsewhere does not find it.
// A directory that reads to its count, and that no end record follows, the
// plain one or the zip64 one the archive has, is noted in Info-ZIP's words
// after all else, and the status is 1 when nothing else happened; no end
// record is looked for there when the plain one leaves a field to the
// zip64 one.
//
// unzip [-options] archive[.zip] [member ...] [-x member ...] [-d dir]:
// extracts the archive, or the members named, under dir or the current
// directory, through an os.Root so that no entry, however named or linked,
// lands outside it. Options: -q, -o, -n, -d, -l, -t, -p, -j, -x, -^, -V,
// -h. Member patterns take "*", "?", a bracket list ("[a-f]", "[!abc]") and
// a backslash that makes the next character itself, "*" matching across
// "/", as Info-ZIP's do.
// Anything else is a usage error, and so is a -d without its directory:
// the last word, or before the archive's name a -d whose next word begins
// with "-", or a -d whose directory is the empty word. So is a second -d
// before the archive's name. Without -o or -n,
// a file that exists is
// left alone and reported, where Info-ZIP would ask; with both, -n is the
// one and -o is ignored, with Info-ZIP's caution, as is a -d given with -l,
// -t or -p, which extract nothing. An entry that cannot be
// read at all, its data encrypted (there is no password to ask for), its
// method one there is no decompressor for or its version of the format a
// later one than is read, is skipped before anything in its place is
// touched.
//
// A member whose central header says it needs a later version of the
// format to extract than 4.5 is skipped as Info-ZIP skips it, "need PK
// compat. v6.3 (can do v4.5)", and counted with those skipped for their
// method, status 81. So is one that needs VMS, in the second byte of that
// version, and a later version than 4.2: "need VMS compat. v4.3 (can do
// v4.2)". The version is looked at before the method, and the local
// header's is not looked at. Before it extracts a member that needs VMS and
// no later version, or writes it under -p, Info-ZIP asks, "stored in VMS
// format.  Extract anyway? (y/n)", unless it is told to replace files, by
// -o without -n. This command writes the question, however quiet, and
// takes no answer: the member is set aside, as Info-ZIP sets it aside when
// nothing answers, and counted with those skipped, status 81.
//
// The methods read are those of a member that is stored, shrunk, imploded,
// deflated, or written by Deflate64: 0, 1, 6, 8 and 9. A member skipped for
// its version or its method is set aside where Info-ZIP sets it aside, as it
// reads the headers of the central directory and before it works on a
// member: its line comes before those of the other members, wherever it
// stands among them. It is skipped by its header alone, whatever it is: a
// directory is not made, nothing is said of its name, and one that is
// encrypted too is set aside. Info-ZIP reads headers until it has 16384
// members to work on, works on those, and goes on: in a larger archive the
// lines come before the members of each such block. The line names the
// method as Info-ZIP names those it knows, "`bzip2' method not supported",
// and gives the number of any other, "unsupported compression method 99".
//
// A member's name ends at its first NUL byte, as it does to Info-ZIP, in
// what is listed, tested, matched and created alike. An entry is a
// directory when its name ends with a slash, and a file otherwise, whatever
// its mode says: Info-ZIP goes by the name. A directory entry that carries
// data is made a directory all the same, and its data is tested by -t and
// written by -p like a file's, as Info-ZIP does.
//
// A member whose local header gives it another name than the central
// directory does is worked on under the directory's, after Info-ZIP's two
// lines for it and with status 1, whenever its data is read: tested,
// written by -p or extracted, quiet or not. The two are compared up to
// their first NUL byte. Nothing is said of a local header that has no
// name, or of a member set aside, whose local header Info-ZIP does not
// read.
//
// A member whose local header does not read is not worked on, after
// Info-ZIP's line for it, the only one for the member. Where the header is
// not found the line is "file #N:  bad zipfile offset", with the member's
// number among those worked on: "(local header sig)" and the place where no
// signature is, status 2; "(EOF)" and a place past the end of the file, or
// "(lseek)" and the block of 8192 bytes that place is in when the file ends
// before the block, status 3. Where the file ends in the header it is
// "file #N:  bad local header", "bad filename length (local)" or "bad extra
// field length (local)" after a name, status 51, or 2 for an extra field
// that is there in part. The run ends with the highest of those, where
// Info-ZIP ends with that of the last such member. Where the file ends in
// what it reads of a header, Info-ZIP goes on with the bytes it read
// before, of another header and another name; here fewer than four bytes
// are no signature, a header in part is a bad one, a name in part has a bad
// length, and the name in a line is the member's own.
//
// Where the end record does not put the directory where it is, every
// offset is moved by the difference, as Info-ZIP moves it, and a local
// header that is not where that sends is looked for a second time, after
// "  (attempting to re-compensate)": at the offset as it is written when
// the member is the first one worked on, and the members after it are then
// looked for at theirs as written; at the offset moved again when a later
// member is not there, and the members after that one are looked for at
// theirs moved. No other member is looked for twice. A member found the
// second time is read, status 2; one that is at neither place is status 3,
// after the first line said once more. A place before the first byte of
// the file is "error [archive]:  attempt to seek before beginning of
// zipfile", status 3, and is looked for again as written when the member
// is the first. An offset of sixty-four bits whose highest bit is set is
// such a place, as it is to Info-ZIP, which reads the offset as a signed
// number.
//
// A member's data is read as its local header says, as Info-ZIP reads it:
// by that header's method, over as many bytes as its compressed size
// counts, and against its CRC, whatever the central directory says of the
// three. The CRC and the size are the central directory's when the local
// header's flags leave them to what follows the data. What a header says
// the data inflates to is not looked at. A method the local header alone
// names, with no decompressor for it, is Info-ZIP's "unknown compression
// method" and status 1; extracting, the member's file is left empty, with
// the mode the system gives a new file and not the member's, as Info-ZIP
// leaves it.
//
// A size the local header leaves to its zip64 field, in a field that ends
// before it, stays the header's thirty-two ones, after Info-ZIP's warning
// that the field is corrupt, the first line said of the member, and the
// status is 1 when nothing higher happens. The field is its own bytes:
// Info-ZIP reads a size its field has no room for out of the extra field
// that follows, and has no warning then.
//
// A header of the central directory is read the same way: a number it
// leaves to its zip64 field, in a field that ends before it, stays what
// the header has, as it does where there is no such field, and the archive
// is read all the same. The numbers are the member's length, that of its
// data, the offset of its local header and the disk it begins on, in that
// order, and those the field has room for are read. The warning is said
// once for each such header where Info-ZIP reads it, whether its member
// was asked for or not: with the headers of its block of 16384 members,
// before any of them is worked on, and listing, before its member's line.
// The status is 1 when nothing higher happens; a member whose offset
// stayed the ones is not found, which is status 3.
//
// A member its local header gives as stored, and of another length than
// its data has, is read at the data's length after Info-ZIP's two lines
// for it, and the status is 1, whenever its data is read. The lengths are
// the ones the member is read by. An encrypted member's data is twelve
// bytes shorter than what holds it, and the lines come before the one
// that skips it.
//
// Deflated data that does not inflate, of either kind, is Info-ZIP's
// "invalid compressed data to inflate" and status 2: a line of its own after
// the member's under -t and when extracting, one line that ends with the
// member's name where no line named it. A block whose literal and length
// codes are less than a whole code gets Info-ZIP's note first, "(incomplete
// l-tree)", at the end of the member's line. Of data that inflates for a
// while, what -p writes and what the member's file holds is the windows of
// 65536 bytes that were filled before it stopped, as with Info-ZIP; the file
// is left, with its mode and its time. Nothing is said of its CRC then, and
// the status is 2 whatever that CRC is: the build of Info-ZIP that macOS
// ships compares the two after the error, and ends with 0 where they agree.
// Some damaged streams are refused that Info-ZIP inflates to their end and
// reports for their CRC, a match that reaches back before the first byte for
// one. The status is 2 from both, and the line is another. A block whose
// code lengths come in a bit that is no code gets no note: where their
// alphabet is one code of one bit Info-ZIP reads the other bit as that
// code, and so comes to the note of the lengths it then has.
//
// Of either kind, blocks that are more than the format are read as
// Info-ZIP reads them: one that declares 287 or 288 literal and length
// codes, or as many distance codes as Deflate64 has where the data is
// Deflate, when no data is written in the codes the format has not; one
// whose distance codes are less than a whole code; and one whose code
// lengths begin with a run of the length before, which is then no length,
// where other readers of the format refuse the block.
//
// Shrunk data has no end of its own, and is read to the last of its bytes
// whatever length the member's headers give it: what is wrong with it shows
// in the CRC, as it does to Info-ZIP. It is refused, in Info-ZIP's "invalid
// compressed data to unshrink" where deflated data has the words above,
// when its codes widen past 13 bits, give a string of more than 8192 bytes,
// or make more strings than there are codes. A member that is extracted is
// named on a line that begins "unshrinking:".
//
// Imploded data has no end of its own either, and is read until it gave as
// many bytes as the member's local header says the member is long, and the
// rest of a match those end in: when the data ends first, the bits after it
// are ones. It begins with the lengths of its codes, and is refused, in
// Info-ZIP's "invalid compressed data to explode", when those are not the
// lengths of whole codes. Data that needed fewer bytes than the member
// holds is a warning, in Info-ZIP's two lines for it, and status 1: what is
// said of the CRC follows it. Data that needed more is an error in the same
// lines and status 2, and nothing is said of the CRC. All that was read is
// written in both cases. A member that is extracted is named on a line that
// begins "exploding:", which is not ended when the warning follows it. The
// build of Info-ZIP that macOS ships ends that line, and ends with 0 after
// the warning or the error where the CRC agrees, when it extracts to a
// file.
//
// An entry is created under its name without the bytes Info-ZIP leaves out
// of one: those under a space, 127 and 255, which are out before the name's
// parts are looked at. -^ keeps them. A file's name that ends with nothing
// once they are out is not extracted, which is Info-ZIP's error for it and
// status 2, after its directories are made. So is a member whose name is
// nothing, as written or once its leading slashes are out; where a named
// member comes before one, Info-ZIP works on it under that member's name,
// which it still holds. A part of a name that is empty or "." before a
// slash is no directory: the entry is created, and named on its line,
// without it. So is it without a ".." before a slash, which Info-ZIP's
// warning says on standard output, before the entry's line, and status 1;
// under -q the warning is neither written nor counted, as in Info-ZIP. A
// file whose name, or the last part of it, is "." or ".." is created as "_"
// or "__", as Info-ZIP creates it where the slash separates the elements of
// a path; here it is so on every system, where Info-ZIP's build for Windows
// has no such rule. A semicolon that digits alone follow, or nothing, at
// the end of a file's name is a VMS version number, which Info-ZIP cuts
// before it looks for those two names: "f;1" is created as "f", and ";1" is
// a name that ends with nothing. -V keeps it, and one in a directory's name
// stays. Where the backslash separates the elements of a path the rule for
// the bytes is that of Info-ZIP's build for Windows: 127 and 255 stay, and
// -^ is no option.
//
// A symbolic link is made once every entry is in place, as Info-ZIP makes
// it; until then a file holds its target, so nothing is extracted through
// a link the archive brought: an entry named through one is an error. The
// target is as many bytes of the link's data as its local header gives it,
// as it is to Info-ZIP, and all that a stored link holds; a link of no
// length is extracted as a file. The target ends at its first NUL byte, as
// a string does to Info-ZIP, and the link is to what comes before it, which
// may be nothing. Where the data is longer than that length, the
// link's line shows that much of it, and no link is made: the file is left
// as it is, with Info-ZIP's "warning:  deferred symlink (name) failed:
// invalid placeholder file" at the end. Where the data is shorter, as when
// it stops inflating, the warning is "warning:  symbolic link (name)
// failed" at once, the member's line is not ended, and the file is left
// with what was written. A link that is not made is an error: the status
// is 2 after "deferred symlink (name) failed", which is also what is said
// of a link whose file a later entry of its name replaced, and 1 after
// "symbolic link (name) failed", as in the build of Info-ZIP that macOS
// ships. Info-ZIP's own source leaves the status as it was after either,
// by functions that return nothing where one is noted as having to, and
// is not followed in that. A link whose target has another CRC than its
// header's is made all the same, and the CRC is said as a file's is,
// status 2.
//
// What the system refuses to create is said in Info-ZIP's words, the
// system's reason under them, and ends with Info-ZIP's status for it: 50
// for an entry's own file, or the old one that -o cannot delete, 2 for a
// directory. What stands at an entry's name is deleted as a file is: a
// directory there, empty or not, is an old one that cannot be, and stays.
//
// Exit status is Info-ZIP's: 0, 1 after a warning (an entry skipped, an
// archive without a member, which is that warning and nothing more), 2 when
// an entry is damaged or the last name tried holds no archive, 3 when the
// central directory is not found or a header of it is not where one is
// counted, 5 when an entry is encrypted, 9 when the archive cannot be found
// or read otherwise,
// 10 for a usage error, 11 when a member pattern matched nothing or the
// patterns and excludes left no member to work on, 51 when the file ends
// in a header of the central directory, 81 when an entry's method is not
// supported. An exclude that took no member is cautioned of, as a member
// pattern that matched nothing is, and changes no status; a listing says
// nothing of either. Diagnostics go to standard error, but the warning for a
// ".." that is skipped, and but under -t: what is wrong with the command
// line or the archive, and what the test finds, its cautions included, goes
// to standard output with the rest of its lines, as Info-ZIP's does.
//
// Times are Info-ZIP's too: an entry that carries a universal time is
// listed, and dated when extracted, at that instant in the local zone; one
// with the DOS fields alone has only a wall clock, read as local time.
//
// -q is counted, as Info-ZIP counts it. Once, it leaves out the archive's
// name and a line for each entry that is sound. More than once, a test
// writes no summary and a listing no heading and no totals; what is wrong
// is still said, and the status is the same, but for a ".." that is
// skipped.
package unzipcmd
