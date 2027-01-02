package unzipcmd

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const helpText = `Usage: unzip [-opts[modifiers]] file[.zip] [list] [-x xlist] [-d exdir]
  Default action is to extract files in list, except those in xlist, to exdir;
  file[.zip] may be a wildcard.
  -l  list files (short format)      -p  extract files to pipe, no messages
  -t  test compressed archive data   -x  exclude files that follow (in xlist)
  -d  extract files into exdir       -h  show this help
modifiers:
  -n  never overwrite existing files -q  quiet mode (-qq => quieter)
  -o  overwrite files WITHOUT prompting -j  junk paths (do not make directories)
  -V  retain VMS version numbers
`

var errUsage = errors.New("invalid option")

// exdirError is one of Info-ZIP's refusals of a -d: of one with no
// directory, and of a second one among the options. It ends the reading
// where it stands, and is said alone, without the usage.
type exdirError string

func (e exdirError) Error() string { return string(e) }

const (
	errNoExdir   exdirError = "must specify directory to which to extract with -d option"
	errTwoExdirs exdirError = "-d option used more than once (only one exdir allowed)"
)

type options struct {
	quiet     bool
	quieter   bool // -q more than once
	quietest  bool // -q more than twice
	overwrite bool
	never     bool
	list      bool
	test      bool
	pipe      bool
	junk      bool
	control   bool // -^
	versions  bool // -V
	help      bool
	exdir     string
	archive   string
	members   []string
	excludes  []string
}

// parse reads the command line as Info-ZIP does: options up to the first
// word that is not one, which is the archive, and after it member names,
// "-x" and "-d" alone. An option letter after the archive's name is a
// member's name: "unzip a.zip -o" extracts the member "-o".
func parse(args []string) (*options, error) {
	opts := &options{}

	var refused error

	rest := args

	for len(rest) > 0 && opts.archive == "" {
		arg := rest[0]
		rest = rest[1:]

		switch {
		case arg == "--help":
			opts.help = true
		case strings.HasPrefix(arg, "--"):
			refused = first(refused, fmt.Errorf("%w -- '%s'", errUsage, arg))
		case len(arg) > 1 && arg[0] == '-':
			consumed, err := opts.cluster(arg[1:], rest)
			if _, final := errors.AsType[exdirError](err); final {
				return opts, err
			}

			refused = first(refused, err)

			rest = rest[consumed:]
		default:
			opts.archive = arg
		}
	}

	return opts, first(refused, opts.operands(rest))
}

// operands reads the words after the archive's name: members, and after
// "-x" excludes. A word that begins with "-d" is the directory to extract
// into, its rest or the next word, when none was given yet; once one was,
// such a word is a name like any other, and so is a second "-x".
func (o *options) operands(words []string) error {
	excluding, into := false, o.exdir != ""

	for index := 0; index < len(words); index++ {
		word := words[index]

		switch {
		case !into && strings.HasPrefix(word, "-d"):
			into = true

			if o.exdir = word[len("-d"):]; o.exdir != "" {
				continue
			}

			index++
			if index == len(words) || words[index] == "" {
				return errNoExdir
			}

			o.exdir = words[index]
		case excluding:
			o.excludes = append(o.excludes, word)
		case word == "-x":
			excluding = true
		default:
			o.members = append(o.members, word)
		}
	}

	return nil
}

// first is the refusal to report: the earlier one.
func first(earlier, later error) error {
	if earlier != nil {
		return earlier
	}

	return later
}

// cluster applies a run of short options; -d takes the rest of the cluster
// or the next word as the directory, and the result is how many following
// words were consumed, with the first letter refused. Before the archive's
// name the next word is no directory when it begins with "-": it is taken
// for the option it looks like, and the -d for one left without its
// directory. Nor is an empty word one, there or after the archive's name:
// taken, it would extract into the current directory, which is what was
// not asked.
func (o *options) cluster(letters string, following []string) (int, error) {
	var refused error

	for i, letter := range letters {
		switch letter {
		case 'q':
			o.quietest = o.quieter
			o.quieter = o.quiet
			o.quiet = true
		case 'o':
			o.overwrite = true
		case 'n':
			o.never = true
		case 'l':
			o.list = true
		case 't':
			o.test = true
		case 'p':
			o.pipe = true
		case 'j':
			o.junk = true
		case 'h':
			o.help = true
		case 'V':
			o.versions = true
		case 'x':
			// Extraction, which is what is done unasked: the list of
			// excludes begins at an "-x" after the archive's name.
		case 'd':
			if o.exdir != "" {
				return 0, errTwoExdirs
			}

			if rest := letters[i+1:]; rest != "" {
				o.exdir = rest

				return 0, refused
			}

			if len(following) == 0 || following[0] == "" || strings.HasPrefix(following[0], "-") {
				return 0, errNoExdir
			}

			o.exdir = following[0]

			return 1, refused
		case caret():
			o.control = true
		default:
			refused = first(refused, fmt.Errorf("%w -- '%c'", errUsage, letter))
		}
	}

	return 0, refused
}

// caret is the letter of the option that keeps every byte of a name, or no
// letter at all where the backslash separates the elements of a path:
// Info-ZIP's build for Windows has no such option.
func caret() rune {
	if filepath.Separator == '/' {
		return '^'
	}

	return -1
}

// match is Info-ZIP's wildcard match: "*" is any run of characters, "/"
// included, "?" any one character, "[...]" one of a list, and a backslash
// makes the next character itself. A pattern with a bracket that nothing
// closes, or that ends on a backslash, matches no name. Every element but
// "*" takes one character, so what follows the last "*" is compared with
// the end of the name and nowhere else: sliding it along the name costs
// the name's length times its own, on a name the archive chooses.
func match(pattern, name string) bool {
	lastStar, after := -1, 0

	for index := 0; index < len(pattern); {
		next, wellFormed := element(pattern, index)
		if !wellFormed {
			return false
		}

		if pattern[index] == '*' {
			lastStar, after = index, 0
		} else {
			after++
		}

		index = next
	}

	if lastStar < 0 {
		return len(name) == after && fits(pattern, name)
	}

	if len(name) < after {
		return false
	}

	end := len(name) - after

	return fits(pattern[lastStar+1:], name[end:]) && leads(pattern[:lastStar], name[:end])
}

// fits reports whether a pattern with no "*", of as many elements as the
// name has characters, takes each of them.
func fits(pattern, name string) bool {
	index := 0

	for i := range len(name) {
		next, _ := element(pattern, index)
		if !takes(pattern[index:next], name[i]) {
			return false
		}

		index = next
	}

	return true
}

// leads reports whether the pattern matches a start of the name, whatever
// follows. No "*" is ever taken back: each run between two of them is put
// at the first place it fits, since an earlier "*" then holds the shortest
// run that lets the pattern get this far, and a longer one opens nothing a
// later one cannot reach. Trying every "*" again costs the name's length
// to the power of their number.
func leads(pattern, name string) bool {
	inPattern, inName := 0, 0
	star, resume := -1, 0

	for inPattern < len(pattern) {
		if pattern[inPattern] == '*' {
			star, resume = inPattern, inName
			inPattern++

			continue
		}

		if inName == len(name) {
			return false
		}

		if next, _ := element(pattern, inPattern); takes(pattern[inPattern:next], name[inName]) {
			inPattern = next
			inName++

			continue
		}

		if star < 0 {
			return false
		}

		resume++
		inPattern, inName = star+1, resume
	}

	return true
}

// element is where the pattern's element at a given place ends: one
// character, a backslash and the character it makes literal, or a bracket
// list to its closing bracket, which a backslash before it does not close.
// It is not one when the backslash is the pattern's last character, or when
// nothing closes the list.
func element(pattern string, index int) (next int, wellFormed bool) {
	switch pattern[index] {
	case '\\':
		return index + 2, index+1 < len(pattern)
	case '[':
		escaped := false

		for end := index + 1; end < len(pattern); end++ {
			switch {
			case escaped:
				escaped = false
			case pattern[end] == '\\':
				escaped = true
			case pattern[end] == ']':
				return end + 1, true
			}
		}

		return len(pattern), false
	default:
		return index + 1, true
	}
}

// takes reports whether an element other than "*" takes the character.
func takes(element string, char byte) bool {
	switch element[0] {
	case '?':
		return true
	case '\\':
		return element[1] == char
	case '[':
		list := element[1 : len(element)-1]
		if list != "" && (list[0] == '!' || list[0] == '^') {
			return !listed(list[1:], char)
		}

		return listed(list, char)
	default:
		return element[0] == char
	}
}

// listed reports whether a bracket list names the character, as Info-ZIP
// reads one: a character, or two with a dash between them for every one
// from the first to the second, a backslash making the next a character
// and no more. A dash is one where it is first. A character before a dash
// is the start of a range and nothing by itself: a dash that ends the list
// leaves it, and the dash, naming nothing.
func listed(list string, char byte) bool {
	var from byte

	literal := list != "" && list[0] == '-'

	for i := range len(list) {
		switch {
		case !literal && list[i] == '\\':
			literal = true
		case !literal && list[i] == '-':
			from = list[i-1]
		default:
			if (i+1 == len(list) || list[i+1] != '-') && within(from, list[i], char) {
				return true
			}

			from, literal = 0, false
		}
	}

	return false
}

// within reports whether the character is one of a range, or the one
// character that stands alone when the range has no start.
func within(from, to, char byte) bool {
	if from == 0 {
		from = to
	}

	return from <= char && char <= to
}
