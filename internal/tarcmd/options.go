package tarcmd

import (
	"archive/tar"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/forkcloser/go-compress/internal/longopt"
)

// mode is what the invocation does with the archive.
type mode int

const (
	modeNone mode = iota
	modeCreate
	modeExtract
	modeList
)

// compression names the stream wrapped around the archive. compressAuto is
// "by the archive's name" on create and "by its magic" on read.
type compression int

const (
	compressAuto compression = iota
	compressNone
	compressGzip
	compressXz
	compressBzip2
	compressZstd
	compressLz4
	// compressProgram is an --use-compress-program the command does not
	// know: the archive is filtered through it, as GNU tar does.
	compressProgram
)

// member is a name given on the command line or read from a -T list, with
// the -C directory in effect where it appeared.
type member struct {
	dir  string
	name string
	// list is the -T file the names come from, "-" for standard input; name
	// is empty then.
	list string
}

// ownerSpec is --owner or --group: a name, an id, or both.
type ownerSpec struct {
	name string
	id   int // ownID for a name the system has no id for
}

// ownID is the id an entry keeps: its file's own.
const ownID = -1

// force gives an entry the owner or the group asked for, when one is: the
// name, and the id unless the entry keeps its own.
func (o *ownerSpec) force(number *int, name *string) {
	if o == nil {
		return
	}

	*name = o.name

	if o.id != ownID {
		*number = o.id
	}
}

// options is a parsed invocation.
type options struct {
	mode            mode
	archive         string // "" when not given, "-" for standard input or output
	verbosity       int    // how many -v: names at one, the long form of -tv from two
	compression     compression
	chosen          string // the program GNU tar knows the compression option by, "" before any
	autoCompress    bool
	stripComponents int
	samePermissions bool
	touch           bool // -m: do not restore modification times
	format          tar.Format
	owner           *ownerSpec
	group           *ownerSpec
	numericOwner    bool
	wide            bool // names print as UTF-8: the environment's encoding, read by Run
	mtime           *time.Time
	sortNames       bool
	noRecursion     bool
	absoluteNames   bool        // -P: names keep their leading slash and their ".."
	excludes        []exclusion // --exclude patterns
	program         string      // --use-compress-program, when not a known compressor
	zstdWindow      uint64      // the window a zstd frame may declare under --long, 0 without it
	dir             string      // the last -C, for extract and list
	members         []member    // in order: what create archives, what extract and list take
	help            bool
	version         bool
}

// usageError is a command line tar cannot act on; the exit status is 64.
type usageError struct {
	msg string
}

func (e *usageError) Error() string {
	return e.msg
}

func usage(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// takesArgument are the short options that consume a value.
const takesArgument = "fCTI"

// parse reads args (without the command name) into options. Besides a
// usageError, it returns no error.
func parse(args []string) (*options, error) {
	opts := &options{dir: "."}

	args = expandOldStyle(args)

	for i := 0; i < len(args); i++ {
		arg := args[i]

		switch {
		case arg == "--":
			for _, name := range args[i+1:] {
				opts.addMember(name)
			}

			return opts.finish()
		case strings.HasPrefix(arg, "--"):
			consumed, err := opts.long(arg[2:], args[i+1:])
			if err != nil {
				return nil, err
			}

			i += consumed
		case len(arg) > 1 && arg[0] == '-':
			consumed, err := opts.cluster(arg[1:], args[i+1:])
			if err != nil {
				return nil, err
			}

			i += consumed
		default:
			opts.addMember(arg)
		}
	}

	return opts.finish()
}

// expandOldStyle rewrites a first argument that is an option bundle without a
// dash (xf, cvzf) into short options, each letter that takes a value taking
// the next positional argument, in the bundle's order.
func expandOldStyle(args []string) []string {
	if len(args) == 0 || args[0] == "" || args[0][0] == '-' {
		return args
	}

	bundle, rest := args[0], args[1:]
	out := make([]string, 0, len(args)+len(bundle))

	for _, letter := range bundle {
		out = append(out, "-"+string(letter))

		if strings.ContainsRune(takesArgument, letter) && len(rest) > 0 {
			out = append(out, rest[0])
			rest = rest[1:]
		}
	}

	return append(out, rest...)
}

// cluster applies a run of short options (the letters after one dash); an
// option that takes a value takes the rest of the cluster or the next word.
// It returns how many following words it consumed.
func (o *options) cluster(letters string, following []string) (int, error) {
	for i, letter := range letters {
		if !strings.ContainsRune(takesArgument, letter) {
			if err := o.short(letter); err != nil {
				return 0, err
			}

			continue
		}

		value := letters[i+1:]
		if value != "" {
			return 0, o.shortWithValue(letter, value)
		}

		if len(following) == 0 {
			return 0, usage("option requires an argument -- '%c'", letter)
		}

		return 1, o.shortWithValue(letter, following[0])
	}

	return 0, nil
}

func (o *options) short(letter rune) error {
	switch letter {
	case 'c':
		return o.setMode(modeCreate)
	case 'x':
		return o.setMode(modeExtract)
	case 't':
		return o.setMode(modeList)
	case 'v':
		o.verbosity++
	case 'z':
		return o.choose("gzip", compressGzip)
	case 'J':
		return o.choose("xz", compressXz)
	case 'j':
		return o.choose("bzip2", compressBzip2)
	case 'a':
		o.autoCompress = true
	case 'p':
		o.samePermissions = true
	case 'm':
		o.touch = true
	case 'P':
		o.absoluteNames = true
	case 'h':
		return usage("option -h (--dereference) is not supported")
	case 'O':
		return usage("option -O (--to-stdout) is not supported")
	default:
		return usage("invalid option -- '%c'", letter)
	}

	return nil
}

func (o *options) shortWithValue(letter rune, value string) error {
	switch letter {
	case 'f':
		o.archive = value
	case 'C':
		return o.changeDir(value)
	case 'T':
		o.members = append(o.members, member{dir: o.dir, list: value})
	case 'I':
		return o.setCompressProgram(value)
	default:
		return usage("invalid option -- '%c'", letter)
	}

	return nil
}

// long applies one long option, given without its dashes, with its value
// after '=' or in the next word; the name may be any prefix of an option's
// that getopt_long takes for GNU tar. It returns how many following words
// it consumed.
func (o *options) long(spec string, following []string) (int, error) {
	given, value, hasValue := strings.Cut(spec, "=")
	if given == "" {
		return 0, usage("unrecognized option '--%s'", spec)
	}

	name, err := resolveLong(given)
	if err != nil {
		return 0, err
	}

	flag, isFlag := longFlags()[name]
	if isFlag {
		if hasValue {
			return 0, usage("option '--%s' doesn't allow an argument", name)
		}

		return 0, flag(o)
	}

	withValue := longWithValue()[name]

	if hasValue {
		return 0, withValue(o, value)
	}

	if len(following) == 0 {
		return 0, usage("option '--%s' requires an argument", name)
	}

	return 1, withValue(o, following[0])
}

// resolveLong is the long option of this command the given text names: a
// whole name, or the one it is a prefix of among all the options GNU tar
// has, as getopt_long takes it there. A prefix GNU tar finds ambiguous is
// ambiguous here though one option of this command begins with it, and an
// option of GNU tar's this command does not take is refused under its name,
// as one it does not support: unrecognized is a name GNU tar has not.
func resolveLong(given string) (string, error) {
	flags, withValue := longFlags(), longWithValue()
	names := gnuLong()

	for name := range flags {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	for name := range withValue {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	name, diag := longopt.Resolve(given, names)
	if diag != "" {
		return "", usage("%s", diag)
	}

	_, isFlag := flags[name]
	if _, takesValue := withValue[name]; !isFlag && !takesValue {
		return "", usage("option --%s is not supported", name)
	}

	return name, nil
}

// setFlag is a long option without a value: it sets one field.
func setFlag(set func(*options)) func(*options) error {
	return func(opts *options) error {
		set(opts)

		return nil
	}
}

func longFlags() map[string]func(*options) error {
	return map[string]func(*options) error{
		"create":               func(opts *options) error { return opts.setMode(modeCreate) },
		"extract":              func(opts *options) error { return opts.setMode(modeExtract) },
		"get":                  func(opts *options) error { return opts.setMode(modeExtract) },
		"list":                 func(opts *options) error { return opts.setMode(modeList) },
		"verbose":              setFlag(func(opts *options) { opts.verbosity++ }),
		"gzip":                 func(opts *options) error { return opts.choose("gzip", compressGzip) },
		"gunzip":               func(opts *options) error { return opts.choose("gzip", compressGzip) },
		"ungzip":               func(opts *options) error { return opts.choose("gzip", compressGzip) },
		"xz":                   func(opts *options) error { return opts.choose("xz", compressXz) },
		"bzip2":                func(opts *options) error { return opts.choose("bzip2", compressBzip2) },
		"zstd":                 func(opts *options) error { return opts.choose("zstd", compressZstd) },
		"lz4":                  func(opts *options) error { return opts.choose("lz4", compressLz4) },
		"auto-compress":        setFlag(func(opts *options) { opts.autoCompress = true }),
		"same-permissions":     setFlag(func(opts *options) { opts.samePermissions = true }),
		"preserve-permissions": setFlag(func(opts *options) { opts.samePermissions = true }),
		"no-same-permissions":  setFlag(func(opts *options) { opts.samePermissions = false }),
		// Extraction never changes an owner: --no-same-owner asks for what
		// is done, --same-owner for what is not.
		"same-owner": func(*options) error {
			return usage("option --same-owner is not supported: owners are not restored")
		},
		"no-same-owner":  setFlag(func(*options) {}),
		"touch":          setFlag(func(opts *options) { opts.touch = true }),
		"numeric-owner":  setFlag(func(opts *options) { opts.numericOwner = true }),
		"no-recursion":   setFlag(func(opts *options) { opts.noRecursion = true }),
		"recursion":      setFlag(func(opts *options) { opts.noRecursion = false }),
		"absolute-names": setFlag(func(opts *options) { opts.absoluteNames = true }),
		"posix":          setFlag(func(opts *options) { opts.format = tar.FormatPAX }),
		// Directory modes and times are always applied last, so the delay
		// is what extraction already does; there are no remote archives,
		// so a colon in a name is always local.
		"delay-directory-restore":    setFlag(func(*options) {}),
		"no-delay-directory-restore": setFlag(func(*options) {}),
		"force-local":                setFlag(func(*options) {}),
		"help":                       setFlag(func(opts *options) { opts.help = true }),
		"version":                    setFlag(func(opts *options) { opts.version = true }),
	}
}

func longWithValue() map[string]func(*options, string) error {
	return map[string]func(*options, string) error{
		"file":                 func(opts *options, value string) error { opts.archive = value; return nil },
		"directory":            (*options).changeDir,
		"files-from":           (*options).addList,
		"strip-components":     (*options).setStripComponents,
		"format":               (*options).setFormat,
		"owner":                (*options).setOwner,
		"group":                (*options).setGroup,
		"mtime":                (*options).setMtime,
		"sort":                 (*options).setSort,
		"exclude":              (*options).addExclude,
		"use-compress-program": (*options).setCompressProgram,
	}
}

func (o *options) addList(file string) error {
	o.members = append(o.members, member{dir: o.dir, list: file})

	return nil
}

// addExclude records an --exclude with the recursion in force where it
// stands on the command line, as GNU tar does: after --no-recursion a
// pattern that names a directory no longer covers what is under it.
func (o *options) addExclude(pattern string) error {
	o.excludes = append(o.excludes, exclusion{pattern: pattern, under: !o.noRecursion})

	return nil
}

// zstd's --long takes a window of 2^10 to 2^31 bytes, 2^27 when it names none.
const (
	minWindowLog     = 10
	maxWindowLog     = 31
	defaultWindowLog = 27
)

// setZstdWindow reads --long among a zstd program's arguments: the window a
// frame may declare is then two to that power, above the default or below
// it, and of several --long the first is the one, both as for zstd itself.
func (o *options) setZstdWindow(arguments []string) error {
	for _, argument := range arguments {
		value, isLong := strings.CutPrefix(argument, "--long")
		if !isLong {
			continue
		}

		log := defaultWindowLog

		if value != "" {
			digits, isValue := strings.CutPrefix(value, "=")

			parsed, err := strconv.Atoi(digits)
			if !isValue || err != nil || parsed < minWindowLog || parsed > maxWindowLog {
				return usage("%s: the window is two to a power of %d to %d", argument, minWindowLog, maxWindowLog)
			}

			log = parsed
		}

		if o.zstdWindow == 0 {
			o.zstdWindow = 1 << log
		}
	}

	return nil
}

// setCompressProgram is --use-compress-program: a compressor the command
// knows by name (zstd, zstdmt, unzstd, gzip, xz, …) is its own codec, and
// any other program is run as a filter. A known compressor's arguments are
// tuning that changes nothing in what the codec reads or writes, but for
// zstd's --long, which is what lets a frame with a window over the default
// be read.
func (o *options) setCompressProgram(program string) error {
	fields := strings.Fields(program)
	if len(fields) == 0 {
		return usage("option '--use-compress-program' requires a program")
	}

	known, ok := knownProgram(fields[0])
	if !ok {
		o.program = program

		return o.choose(program, compressProgram)
	}

	if err := o.choose(program, known); err != nil {
		return err
	}

	if known == compressZstd {
		return o.setZstdWindow(fields[1:])
	}

	return nil
}

// choose takes a compression option, which GNU tar knows by the program
// it names: two that name different programs are refused, as it refuses
// them, and the same one twice is one.
func (o *options) choose(program string, kind compression) error {
	if o.chosen != "" && o.chosen != program {
		return usage("Conflicting compression options")
	}

	o.chosen, o.compression = program, kind

	return nil
}

func (o *options) setStripComponents(value string) error {
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return usage("Invalid number of components to strip: '%s'", value)
	}

	o.stripComponents = n

	return nil
}

func (o *options) setFormat(value string) error {
	switch value {
	case "ustar":
		o.format = tar.FormatUSTAR
	case "posix", "pax":
		o.format = tar.FormatPAX
	case "gnu", "oldgnu":
		o.format = tar.FormatGNU
	default:
		return usage("unknown archive format '%s'", value)
	}

	return nil
}

func (o *options) setOwner(value string) error {
	spec, err := parseOwner(value, ids{lookupUser, userName})
	if err != nil {
		return err
	}

	o.owner = spec

	return nil
}

func (o *options) setGroup(value string) error {
	spec, err := parseOwner(value, ids{lookupGroup, groupName})
	if err != nil {
		return err
	}

	o.group = spec

	return nil
}

func (o *options) setMtime(value string) error {
	when, err := parseDate(value)
	if err != nil {
		return usage("Invalid mtime: '%s'", value)
	}

	o.mtime = &when

	return nil
}

func (o *options) setSort(value string) error {
	switch value {
	case "none":
		o.sortNames = false
	case "name":
		o.sortNames = true
	default:
		return usage("unknown sort order '%s'", value)
	}

	return nil
}

func (o *options) setMode(m mode) error {
	if o.mode != modeNone && o.mode != m {
		return usage("You may not specify more than one '-Acdtrux', '--delete' or '--test-label' option")
	}

	o.mode = m

	return nil
}

// changeDir applies a -C: relative to the previous one, as a chdir would be.
// An empty name is no directory: taken for the one before it, an unset
// variable would extract where the command was run.
func (o *options) changeDir(dir string) error {
	switch {
	case dir == "":
		return usage("option -C requires a directory: its argument is empty")
	case o.dir == "." || filepath.IsAbs(dir):
		o.dir = dir
	default:
		o.dir = under(o.dir, dir)
	}

	return nil
}

// under is name under dir, as the system finds it from there. Not
// filepath.Join: it shortens "link/.." away, and the parent of a symbolic
// link's target is not the directory the link is in.
func under(dir, name string) string {
	if dir == "" || os.IsPathSeparator(dir[len(dir)-1]) {
		return dir + name
	}

	// A drive alone names its current directory: "C:name", not "C:\name".
	if strings.HasSuffix(dir, ":") && filepath.VolumeName(dir) == dir {
		return dir + name
	}

	return dir + string(filepath.Separator) + name
}

func (o *options) addMember(name string) {
	o.members = append(o.members, member{dir: o.dir, name: name})
}

// written refuses an archive in a compression tar reads or knows the name
// of and does not write: before the archive's file is opened, which empties
// it.
func (o *options) written() error {
	if createWrap(o) == compressBzip2 {
		return usage("bzip2 compression is not supported")
	}

	if o.compression != compressAuto || !o.autoCompress {
		return nil
	}

	if kind := notWritten(o.archive); kind != "" {
		return usage("%s: %s compression is not supported", o.archive, kind)
	}

	return nil
}

// finish checks what the options together must satisfy.
func (o *options) finish() (*options, error) {
	if o.help || o.version {
		return o, nil
	}

	if o.mode == modeNone {
		return nil, usage("You must specify one of the '-Acdtrux', '--delete' or '--test-label' options")
	}

	if o.mode == modeCreate {
		if err := o.written(); err != nil {
			return nil, err
		}
	}

	if o.mode == modeCreate && len(o.members) == 0 {
		return nil, usage("Cowardly refusing to create an empty archive")
	}

	if err := o.oneReaderOfStdin(); err != nil {
		return nil, err
	}

	return o, nil
}

// oneReaderOfStdin refuses a run in which two options read standard input,
// as GNU tar does: two -T -, or one with an archive that is read from there.
func (o *options) oneReaderOfStdin() error {
	lists := 0

	for _, entry := range o.members {
		if entry.list == stdio {
			lists++
		}
	}

	switch {
	case lists > 1:
		return usage("Options '-T' and '-T' both want standard input")
	case lists == 1 && o.mode != modeCreate && (o.archive == "" || o.archive == stdio):
		return usage("Options '-f' and '-T' both want standard input")
	default:
		return nil
	}
}

// ids resolves a name to its id, and an id to the name the system has for
// it, which is none when it has none.
type ids struct {
	lookup func(name string) (int, error)
	named  func(id int) string
}

// parseOwner reads NAME, NAME:ID, :ID or a bare ID. A name without an id is
// resolved through the system, and stands with no id when the system does
// not know it; an id without a name gets the name the system has for it,
// as the owner of a file does. What begins with a digit is an id, and
// anything else a name.
func parseOwner(spec string, system ids) (*ownerSpec, error) {
	name, id, hasID := strings.Cut(spec, ":")

	if hasID {
		n, err := strconv.Atoi(id)
		if err != nil || n < 0 {
			return nil, usage("Invalid owner or group ID: '%s'", spec)
		}

		if name == "" {
			name = system.named(n)
		}

		return &ownerSpec{name: name, id: n}, nil
	}

	if name != "" && name[0] >= '0' && name[0] <= '9' {
		n, err := strconv.Atoi(name)
		if err == nil {
			return &ownerSpec{name: system.named(n), id: n}, nil
		}

		if errors.Is(err, strconv.ErrRange) {
			return nil, usage("Invalid owner or group ID: '%s'", spec)
		}
	}

	n, err := system.lookup(name)
	if err != nil {
		n = ownID
	}

	return &ownerSpec{name: name, id: n}, nil
}

func lookupUser(name string) (int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, fmt.Errorf("user %s: %w", name, err)
	}

	return strconv.Atoi(u.Uid) //nolint:wrapcheck // a non-numeric uid is not a unix user
}

// userName is the name the system has for a user's id, or none.
func userName(id int) string {
	u, err := user.LookupId(strconv.Itoa(id))
	if err != nil {
		return ""
	}

	return u.Username
}

// groupName is the name the system has for a group's id, or none.
func groupName(id int) string {
	g, err := user.LookupGroupId(strconv.Itoa(id))
	if err != nil {
		return ""
	}

	return g.Name
}

func lookupGroup(name string) (int, error) {
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0, fmt.Errorf("group %s: %w", name, err)
	}

	return strconv.Atoi(g.Gid) //nolint:wrapcheck // a non-numeric gid is not a unix group
}

var errBadDate = errors.New("unrecognized date")

// parseDate reads the forms --mtime takes: a date with an optional time, in
// the local time zone as GNU tar reads it, @ followed by seconds since the
// epoch, or RFC 3339.
func parseDate(text string) (time.Time, error) {
	if seconds, ok := strings.CutPrefix(text, "@"); ok {
		n, err := strconv.ParseInt(seconds, 10, 64)
		if err != nil {
			return time.Time{}, errBadDate
		}

		return time.Unix(n, 0), nil
	}

	local := time.Local //nolint:gosmopolitan // --mtime is a local date, as for GNU tar

	for _, layout := range []string{
		time.DateTime,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04",
		time.DateOnly,
	} {
		if when, err := time.ParseInLocation(layout, text, local); err == nil {
			return when, nil
		}
	}

	if when, err := time.Parse(time.RFC3339, text); err == nil {
		return when, nil
	}

	return time.Time{}, errBadDate
}
